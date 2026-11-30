package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func setupCreditControllerDB(t *testing.T) *gorm.DB {
	t.Helper()
	// CREDIT_TEST_CONTROLLER_DSN must target a disposable database.
	dsn := os.Getenv("CREDIT_TEST_CONTROLLER_DSN")
	if dsn == "" {
		return setupPointsAdminControllerDB(t)
	}
	isPostgres := strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://")
	dialector := mysql.Open(dsn)
	if isPostgres {
		dialector = postgres.Open(dsn)
	}
	db, err := gorm.Open(dialector, &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, sqlDB.Close()) })

	oldDB, oldLog := model.DB, model.LOG_DB
	oldPG, oldMySQL, oldSQLite := common.UsingPostgreSQL, common.UsingMySQL, common.UsingSQLite
	oldRedis := common.RedisEnabled
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLog
		common.UsingPostgreSQL, common.UsingMySQL, common.UsingSQLite = oldPG, oldMySQL, oldSQLite
		common.RedisEnabled = oldRedis
	})
	model.DB, model.LOG_DB = db, db
	common.UsingPostgreSQL, common.UsingMySQL, common.UsingSQLite = isPostgres, !isPostgres, false
	common.RedisEnabled = false

	tables := []interface{}{&model.User{}, &model.PointsLot{}, &model.FundEntry{}, &model.Log{}, &model.TopUp{}, &model.Midjourney{}}
	require.NoError(t, db.AutoMigrate(tables...))
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(tables...)) })
	return db
}

func TestHandleFundOperation_PrepayAppliesCreditAndRoundsCashSplit(t *testing.T) {
	db := setupCreditControllerDB(t)
	const uid, adminID = 7, 9999
	const yuan = common.QuotaPerYuan
	seedManagedUser(t, uid, 0)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"credit_limit": 5 * yuan, "credit_used": 3 * yuan}).Error)

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Set("id", adminID)
	c.Set("username", "admin")
	handleFundOperation(c, &model.User{Id: uid}, ManageRequest{
		Action: "fund_op", Op: FundOpPrepay, Value: 10 * yuan, CashFen: 505,
		Ref: "PAY-123", Remark: "优惠预存",
	})
	require.Contains(t, w.Body.String(), `"success":true`)

	var user model.User
	require.NoError(t, db.First(&user, uid).Error)
	require.Equal(t, 7*yuan, user.Quota)
	require.Zero(t, user.CreditUsed)
	require.EqualValues(t, 3*yuan, user.CreditSettled)

	var entries []model.FundEntry
	require.NoError(t, db.Order("id").Find(&entries).Error)
	require.Len(t, entries, 2)
	require.Equal(t, model.FundKindPrepay, entries[0].Kind)
	require.Equal(t, model.FundKindARSettle, entries[1].Kind)
	require.Equal(t, entries[0].RefId+":ar", entries[1].RefId)
	require.EqualValues(t, 353, entries[0].CashFen)
	require.EqualValues(t, 152, entries[1].CashFen)
	require.EqualValues(t, 7*yuan, entries[0].QuotaDelta)
	require.EqualValues(t, -3*yuan, entries[1].QuotaDelta)
	for _, entry := range entries {
		require.Equal(t, model.FundRefAdminOp, entry.RefType)
		require.Equal(t, model.FundSourceAdminCash, entry.Source)
		require.Equal(t, adminID, entry.OperatorId)
		require.Equal(t, "PAY-123 | 优惠预存", entry.Remark)
	}
	var log model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", uid, model.LogTypeManage).First(&log).Error)
	require.Contains(t, log.Content, "抵扣授信欠款")
}

func TestHandleFundOperation_CreditGrantRejectsInFlightOverdraft(t *testing.T) {
	db := setupCreditControllerDB(t)
	const uid = 7
	const yuan = common.QuotaPerYuan
	seedManagedUser(t, uid, 0)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"quota": -2 * yuan, "credit_limit": 8 * yuan, "credit_used": 3 * yuan}).Error)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	handleFundOperation(c, &model.User{Id: uid}, ManageRequest{
		Action: "fund_op", Op: FundOpCreditGrant, Value: 4 * yuan, Ref: "AGREEMENT-1",
	})
	require.Contains(t, w.Body.String(), `"success":false`)
	require.Contains(t, w.Body.String(), "已用未结")
	require.Contains(t, w.Body.String(), "在途透支")
	var entries int64
	require.NoError(t, db.Model(&model.FundEntry{}).Count(&entries).Error)
	require.Zero(t, entries)
}

func TestRefundMidjourneyQuota_SplitsCreditAndCash(t *testing.T) {
	db := setupCreditControllerDB(t)
	require.NoError(t, db.AutoMigrate(&model.Midjourney{}))
	const uid = 7
	const yuan = common.QuotaPerYuan
	seedManagedUser(t, uid, 0)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"credit_limit": 5 * yuan, "credit_used": yuan}).Error)
	task := &model.Midjourney{
		UserId: uid, MjId: "mj-1", Quota: 4 * yuan, CreditConsumed: 3 * yuan,
	}
	require.NoError(t, task.Insert())
	var persisted model.Midjourney
	require.NoError(t, db.First(&persisted, task.Id).Error)
	refundMidjourneyQuota(context.Background(), &persisted)
	var user model.User
	require.NoError(t, db.First(&user, uid).Error)
	require.Equal(t, 3*yuan, user.Quota)
	require.Zero(t, user.CreditUsed)
	var log model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", uid, model.LogTypeRefund).Take(&log).Error)
	require.Equal(t, 4*yuan, log.Quota)
	require.Equal(t, yuan, log.CreditConsumed)
}

func TestEpayNotify_CreditRepaymentIsIdempotent(t *testing.T) {
	db := setupCreditControllerDB(t)
	require.NoError(t, db.AutoMigrate(&model.TopUp{}))
	const uid = 7
	const yuan = common.QuotaPerYuan
	const tradeNo = "epay-test-123"
	seedManagedUser(t, uid, 0)
	require.NoError(t, db.Model(&model.User{}).Where("id = ?", uid).
		Updates(map[string]interface{}{"credit_limit": 5 * yuan, "credit_used": 3 * yuan}).Error)
	require.NoError(t, db.Create(&model.TopUp{
		UserId: uid, Amount: 10, Money: 10, TradeNo: tradeNo, PaymentMethod: "wxpay",
		PaymentProvider: model.PaymentProviderEpay, Status: common.TopUpStatusPending,
	}).Error)

	address, id, key, methods := operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.PayMethods
	rate := billing_setting.ModelSourceRate2JSONString()
	t.Cleanup(func() {
		operation_setting.PayAddress, operation_setting.EpayId, operation_setting.EpayKey, operation_setting.PayMethods = address, id, key, methods
		require.NoError(t, billing_setting.UpdateModelSourceRateByJSONString(rate))
	})
	operation_setting.PayAddress = "https://epay.example"
	operation_setting.EpayId = "test-merchant"
	operation_setting.EpayKey = "test-key"
	operation_setting.PayMethods = []map[string]string{{"type": "alipay"}}
	require.NoError(t, billing_setting.UpdateModelSourceRateByJSONString("1"))
	query := url.Values{}
	for k, v := range epay.GenerateParams(map[string]string{
		"out_trade_no": tradeNo, "type": "alipay", "money": "10.00", "trade_status": epay.StatusTradeSuccess,
	}, operation_setting.EpayKey) {
		query.Set(k, v)
	}
	for range 2 {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodGet, "/notify?"+query.Encode(), nil)
		EpayNotify(c)
		require.Equal(t, "success", w.Body.String())
	}

	var user model.User
	require.NoError(t, db.First(&user, uid).Error)
	require.Equal(t, 7*yuan, user.Quota)
	require.Zero(t, user.CreditUsed)
	require.EqualValues(t, 3*yuan, user.CreditSettled)
	var entries []model.FundEntry
	require.NoError(t, db.Order("id").Find(&entries).Error)
	require.Len(t, entries, 2)
	require.Equal(t, "alipay", entries[0].Remark)
	require.EqualValues(t, 700, entries[0].CashFen)
	require.EqualValues(t, 300, entries[1].CashFen)
	var logs []model.Log
	require.NoError(t, db.Where("user_id = ? AND type = ?", uid, model.LogTypeTopup).Find(&logs).Error)
	require.Len(t, logs, 1)
	require.Contains(t, logs[0].Content, "抵扣授信欠款")
}
