package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/stretchr/testify/require"
)

// 对公转账入账流水必须记管理员确认的**实际到账金额**。
//
// 这里踩过一次：ApproveBankTransferOrder 里的 order 是 tx.First 取的审批前快照
// （该处注释已写明「仅读取不可变字段」），而 credited_fen 由条件 Updates(map) 写库、
// GORM 不回填结构体。若流水读 order.CreditedFen，拿到的是 pending 订单的 0，
// 对公转账营收会被整体清零——而且报表上看不出来，只会显示「这个月没有对公收入」。
func TestApproveBankTransferOrder_FundEntryUsesCreditedFen(t *testing.T) {
	truncateTables(t)
	require.NoError(t, DB.Create(&User{Id: 801, Username: "bt_801", Role: 1, Status: 1}).Error)

	const declaredFen = int64(500000) // 用户申报 ¥5000
	const creditedFen = int64(498800) // 实际到账 ¥4988（扣了手续费）
	order, err := CreateBankTransferOrderWithReceipt(801, declaredFen, "测试转账", "enc")
	require.NoError(t, err)

	require.NoError(t, ApproveBankTransferOrder(order.Id, 9001, creditedFen, "BD 确认", "127.0.0.1"))

	var entry FundEntry
	require.NoError(t, DB.Where("ref_type = ? AND ref_id = ?",
		FundRefBankTransfer, order.TradeNo).First(&entry).Error)

	require.Equal(t, creditedFen, entry.CashFen,
		"必须记实际到账金额；记成 0 会让对公转账营收整体消失")
	require.NotEqual(t, int64(0), entry.CashFen, "CashFen>0 才计入营收")
	require.Equal(t, "BD 确认", entry.Remark, "审批备注同样不能读审批前快照")
	require.Equal(t, 9001, entry.OperatorId)
	require.Equal(t, FundKindPrepay, entry.Kind)
	require.Equal(t, FundAccountCash, entry.Account)
}

// 注册赠分的核心不变量：**流水之和必须等于账户余额的实际变化**。
// 这里直接走 Insert 端到端断言，避免发放与记账再次分叉。
func TestInsert_RegisterGrantLedgerMatchesBalance(t *testing.T) {
	truncateTables(t)

	ps := operation_setting.GetPointsSetting()
	origEnabled, origNew := ps.Enabled, ps.NewUserPoints
	ps.Enabled, ps.NewUserPoints = true, 10 // 注册再送 10 积分
	t.Cleanup(func() { ps.Enabled, ps.NewUserPoints = origEnabled, origNew })

	u := &User{Username: "reg_ledger_1", Password: "pass12345", DisplayName: "t"}
	require.NoError(t, u.Insert(0))

	var persisted User
	require.NoError(t, DB.Where("id = ?", u.Id).First(&persisted).Error)
	require.Equal(t, 0, persisted.Quota, "注册赠分不得进现金池")
	require.Equal(t, common.PointsToQuota(10), persisted.PointsBalance)

	var ledgerSum int64
	require.NoError(t, DB.Model(&FundEntry{}).
		Where("user_id = ? AND account = ?", u.Id, FundAccountPoints).
		Select("COALESCE(SUM(quota_delta), 0)").Scan(&ledgerSum).Error)

	require.Equal(t, int64(persisted.PointsBalance), ledgerSum,
		"流水合计必须等于余额实际变化，否则每笔新注册都会让每日自洽校验不平")

	// 只应有一条注册赠分流水，金额与规则一致；旧的 register-quota 已彻底移除。
	var pointsEntry FundEntry
	require.NoError(t, DB.Where("ref_type = ? AND ref_id = ?",
		FundRefUser, "register-points:"+itoa(u.Id)).First(&pointsEntry).Error)
	require.Equal(t, int64(common.PointsToQuota(10)), pointsEntry.QuotaDelta)
	var legacyCount int64
	require.NoError(t, DB.Model(&FundEntry{}).
		Where("user_id = ? AND ref_id LIKE ?", u.Id, "register-quota:%").
		Count(&legacyCount).Error)
	require.Zero(t, legacyCount)
}
