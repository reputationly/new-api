package controller

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	bossdashboard "github.com/QuantumNous/new-api/service/bossdashboard"
	"github.com/gin-gonic/gin"
)

type bossVolcanoAccountView struct {
	Id                int    `json:"id"`
	Name              string `json:"name"`
	AccountId         string `json:"account_id"`
	Enabled           bool   `json:"enabled"`
	AccessKeyIdMasked string `json:"access_key_id_masked"`
	HasSecret         bool   `json:"has_secret"`
	UsageSyncedAt     int64  `json:"usage_synced_at"`
	BillSyncedAt      int64  `json:"bill_synced_at"`
	LastSyncError     string `json:"last_sync_error"`
}

func maskBossSecret(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "****" + s[len(s)-4:]
}

func bossVolcanoAccountToView(account *model.BossVolcanoAccount) bossVolcanoAccountView {
	return bossVolcanoAccountView{
		Id:                account.Id,
		Name:              account.Name,
		AccountId:         account.AccountId,
		Enabled:           account.Enabled,
		AccessKeyIdMasked: maskBossSecret(account.AccessKeyId),
		HasSecret:         account.SecretAccessKey != "",
		UsageSyncedAt:     account.UsageSyncedAt,
		BillSyncedAt:      account.BillSyncedAt,
		LastSyncError:     account.LastSyncError,
	}
}

func ListBossVolcanoAccounts(c *gin.Context) {
	accounts, err := model.ListBossVolcanoAccounts()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	views := make([]bossVolcanoAccountView, 0, len(accounts))
	for i := range accounts {
		views = append(views, bossVolcanoAccountToView(&accounts[i]))
	}
	common.ApiSuccess(c, gin.H{"accounts": views})
}

type bossVolcanoAccountCreateRequest struct {
	Name            string `json:"name"`
	AccountId       string `json:"account_id"`
	AccessKeyId     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
	Enabled         *bool  `json:"enabled"`
}

func CreateBossVolcanoAccount(c *gin.Context) {
	var req bossVolcanoAccountCreateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.AccountId = strings.TrimSpace(req.AccountId)
	req.AccessKeyId = strings.TrimSpace(req.AccessKeyId)
	req.SecretAccessKey = strings.TrimSpace(req.SecretAccessKey)
	if req.Name == "" {
		common.ApiErrorMsg(c, "账户名称不能为空")
		return
	}
	if req.AccessKeyId == "" || req.SecretAccessKey == "" {
		common.ApiErrorMsg(c, "AccessKey ID 和 Secret Access Key 都不能为空")
		return
	}
	encrypted, err := common.EncryptBossVolcanoSecret(req.SecretAccessKey)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	account := &model.BossVolcanoAccount{
		Name:            req.Name,
		AccountId:       req.AccountId,
		AccessKeyId:     req.AccessKeyId,
		SecretAccessKey: encrypted,
		Enabled:         enabled,
	}
	if err := model.CreateBossVolcanoAccount(account); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("新增火山账户 %s（账号 ID：%s）", account.Name, account.AccountId))
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

type bossVolcanoAccountUpdateRequest struct {
	Name            *string `json:"name"`
	AccountId       *string `json:"account_id"`
	AccessKeyId     *string `json:"access_key_id"`
	SecretAccessKey *string `json:"secret_access_key"`
	Enabled         *bool   `json:"enabled"`
}

func parseBossVolcanoAccountId(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		common.ApiErrorMsg(c, "火山账户 id 非法")
		return 0, false
	}
	return id, true
}

func UpdateBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	var req bossVolcanoAccountUpdateRequest
	if err := common.DecodeJson(c.Request.Body, &req); err != nil {
		common.ApiErrorMsg(c, "请求体不是合法的 JSON")
		return
	}
	updates := make(map[string]any)
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			common.ApiErrorMsg(c, "账户名称不能为空")
			return
		}
		updates["name"] = name
	}
	if req.AccountId != nil {
		updates["account_id"] = strings.TrimSpace(*req.AccountId)
	}
	if req.AccessKeyId != nil {
		ak := strings.TrimSpace(*req.AccessKeyId)
		if ak != "" {
			updates["access_key_id"] = ak
		}
	}
	if req.SecretAccessKey != nil {
		sk := strings.TrimSpace(*req.SecretAccessKey)
		if sk != "" {
			encrypted, err := common.EncryptBossVolcanoSecret(sk)
			if err != nil {
				common.ApiError(c, err)
				return
			}
			updates["secret_access_key"] = encrypted
		}
	}
	if req.Enabled != nil {
		updates["enabled"] = *req.Enabled
	}
	if len(updates) > 0 {
		if err := model.UpdateBossVolcanoAccount(id, updates); err != nil {
			common.ApiError(c, err)
			return
		}
	}
	if updated, err := model.GetBossVolcanoAccount(id); err == nil {
		account = updated
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("更新火山账户 %s（id=%d）", account.Name, id))
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

func DeleteBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	if err := model.DeleteBossVolcanoAccount(id); err != nil {
		common.ApiError(c, err)
		return
	}
	model.RecordLog(c.GetInt("id"), model.LogTypeManage, fmt.Sprintf("删除火山账户 %s（id=%d）", account.Name, id))
	common.ApiSuccess(c, gin.H{"id": id})
}

func bossVolcanoSyncRange() (startDate, endDate string) {
	now := time.Now().In(time.FixedZone("Asia/Shanghai", 8*3600))
	endDate = now.Format("2006-01-02")
	startDate = now.AddDate(0, 0, -(model.BossDashboardMaxRangeDays - 1)).Format("2006-01-02")
	return
}

// 测试里替换成指向模拟服务的 client；生产始终走火山官方地址。
var newBossVolcanoClient = func(accessKeyId, secretAccessKey string) *bossdashboard.VolcClient {
	return bossdashboard.NewVolcClient(accessKeyId, secretAccessKey)
}

func trimBossVolcanoSyncError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 1000 {
		msg = msg[:1000] + "…"
	}
	return msg
}

// syncBossVolcanoAccount 拉取一个火山账户最近 92 天的方舟用量和方舟账单。
// 两边独立成功/失败：用量成功就落用量，金额失败只写错误信息，不能用空数据
// 覆盖之前已拿到的金额。
func syncBossVolcanoAccount(ctx context.Context, account *model.BossVolcanoAccount) error {
	startDate, endDate := bossVolcanoSyncRange()
	secret, err := common.DecryptBossVolcanoSecret(account.SecretAccessKey)
	if err != nil {
		msg := "无法解密该账户的 Secret Access Key，请检查 BOSS_DASHBOARD_ENCRYPT_KEY 或重新填写 SK"
		_ = model.SetBossVolcanoSyncError(account.Id, msg)
		return errors.New(msg)
	}
	client := newBossVolcanoClient(account.AccessKeyId, secret)
	var errs []error

	usageDays, accountId, usageErr := client.GetInferenceUsage(ctx, startDate, endDate)
	if usageErr != nil {
		errs = append(errs, fmt.Errorf("Token 用量：%w", usageErr))
	} else {
		rows := make([]model.BossVolcanoUsageDaily, 0, len(usageDays))
		for i := range usageDays {
			d := usageDays[i]
			rows = append(rows, model.BossVolcanoUsageDaily{
				StatDate:     d.StatDate,
				InputTokens:  d.InputTokens,
				OutputTokens: d.OutputTokens,
				TotalTokens:  d.TotalTokens,
				RequestCount: d.RequestCount,
			})
		}
		if err := model.ReplaceBossVolcanoUsage(account.Id, startDate, endDate, rows); err != nil {
			errs = append(errs, fmt.Errorf("保存 Token 用量：%w", err))
		} else if err := model.SetBossVolcanoUsageSynced(account.Id, common.GetTimestamp()); err != nil {
			errs = append(errs, fmt.Errorf("更新 Token 同步状态：%w", err))
		}
		if account.AccountId == "" && accountId != "" {
			_ = model.UpdateBossVolcanoAccount(account.Id, map[string]any{"account_id": accountId})
			account.AccountId = accountId
		}
	}

	billDays, billErr := client.GetArkBillDetail(ctx, startDate, endDate)
	if billErr != nil {
		errs = append(errs, fmt.Errorf("方舟金额：%w", billErr))
	} else {
		rows := make([]model.BossVolcanoBillDaily, 0, len(billDays))
		for i := range billDays {
			d := billDays[i]
			rows = append(rows, model.BossVolcanoBillDaily{StatDate: d.StatDate, AmountMicros: d.AmountMicros})
		}
		if err := model.ReplaceBossVolcanoBill(account.Id, startDate, endDate, rows); err != nil {
			errs = append(errs, fmt.Errorf("保存方舟金额：%w", err))
		} else if err := model.SetBossVolcanoBillSynced(account.Id, common.GetTimestamp()); err != nil {
			errs = append(errs, fmt.Errorf("更新金额同步状态：%w", err))
		}
	}

	if len(errs) > 0 {
		joined := errors.Join(errs...)
		_ = model.SetBossVolcanoSyncError(account.Id, trimBossVolcanoSyncError(joined))
		return joined
	}
	_ = model.SetBossVolcanoSyncError(account.Id, "")
	return nil
}

func SyncBossVolcanoAccount(c *gin.Context) {
	id, ok := parseBossVolcanoAccountId(c)
	if !ok {
		return
	}
	account, err := model.GetBossVolcanoAccount(id)
	if err != nil {
		common.ApiErrorMsg(c, "火山账户不存在")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Minute)
	defer cancel()
	if err := syncBossVolcanoAccount(ctx, account); err != nil {
		common.ApiErrorMsg(c, err.Error())
		return
	}
	if updated, err := model.GetBossVolcanoAccount(id); err == nil {
		account = updated
	}
	common.ApiSuccess(c, bossVolcanoAccountToView(account))
}

func SyncBossVolcanoAccounts(c *gin.Context) {
	accounts, err := model.ListBossVolcanoAccounts()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 10*time.Minute)
	defer cancel()
	failures := make([]string, 0)
	successes := 0
	for i := range accounts {
		if !accounts[i].Enabled {
			continue
		}
		if err := syncBossVolcanoAccount(ctx, &accounts[i]); err != nil {
			failures = append(failures, accounts[i].Name+"："+err.Error())
			continue
		}
		successes++
	}
	if len(failures) > 0 {
		common.ApiErrorMsg(c, strings.Join(failures, "\n"))
		return
	}
	common.ApiSuccess(c, gin.H{"successes": successes})
}
