package model

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestRechargeAlipay_ApplyCashToCredit(t *testing.T) {
	const uid = 981
	const yuan = common.QuotaPerYuan
	for _, tc := range []struct {
		name               string
		debt, paid, wallet int64
		settled            int64
		longRef            bool
	}{
		{name: "overpayment", debt: 3, paid: 10, wallet: 7, settled: 3},
		{name: "partial repayment", debt: 3, paid: 2, settled: 2},
		{name: "no debt", paid: 10, wallet: 10},
		{name: "long trade number", debt: 3, paid: 3, settled: 3, longRef: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			truncateTables(t)
			seedCreditUser(t, uid, 5*yuan, tc.debt*yuan, 0)
			_, err := InitFundBaseline(1)
			require.NoError(t, err)
			tradeNo := "cash-inflow"
			if tc.longRef {
				tradeNo = strings.Repeat("a", 64)
			}
			topUp := &TopUp{
				UserId: uid, Amount: tc.paid * yuan, Money: float64(tc.paid), TradeNo: tradeNo,
				PaymentMethod: PaymentMethodAlipay, PaymentProvider: PaymentProviderAlipayDirect,
				Status: common.TopUpStatusPending,
			}
			require.NoError(t, topUp.Insert())
			require.NoError(t, RechargeAlipay(tradeNo, "127.0.0.1"))
			require.NoError(t, RechargeAlipay(tradeNo, "127.0.0.1"))

			var user User
			require.NoError(t, DB.First(&user, uid).Error)
			require.EqualValues(t, tc.wallet*yuan, user.Quota)
			require.Equal(t, (tc.debt-tc.settled)*yuan, user.CreditUsed)
			require.Equal(t, tc.settled*yuan, user.CreditSettled)
			require.True(t, FundEntryExists(FundRefTopUp, tradeNo))

			var entries []FundEntry
			require.NoError(t, DB.Where("ref_type = ?", FundRefTopUp).Order("id").Find(&entries).Error)
			if tc.settled > 0 {
				require.Len(t, entries, 2)
				ar := entries[1]
				if tc.longRef {
					require.LessOrEqual(t, len(ar.RefId), 64)
					require.True(t, strings.HasSuffix(ar.RefId, ":ar"))
				} else {
					require.Equal(t, tradeNo+":ar", ar.RefId)
				}
				require.Equal(t, FundAccountCredit, ar.Account)
				require.Equal(t, FundKindARSettle, ar.Kind)
				require.Equal(t, -tc.settled*yuan, ar.QuotaDelta)
				require.Equal(t, tc.settled*100, ar.CashFen)
			} else {
				require.Len(t, entries, 1)
			}
			require.Equal(t, tradeNo, entries[0].RefId)
			require.Equal(t, FundAccountCash, entries[0].Account)
			require.Equal(t, FundKindPrepay, entries[0].Kind)
			require.Equal(t, tc.wallet*yuan, entries[0].QuotaDelta)
			require.Equal(t, (tc.paid-tc.settled)*100, entries[0].CashFen)

			report, err := CheckFundConsistency()
			require.NoError(t, err)
			require.True(t, report.HasBaseline)
			require.True(t, report.AllOK, "%+v", report.Items)
			summary, err := GetFundSummary(0, common.GetTimestamp())
			require.NoError(t, err)
			require.Equal(t, tc.paid*100, summary.Revenue.CashFenTotal)

			var logs []Log
			require.NoError(t, LOG_DB.Where("user_id = ? AND type = ?", uid, LogTypeTopup).Find(&logs).Error)
			require.Len(t, logs, 1)
			require.Equal(t, tc.settled > 0, strings.Contains(logs[0].Content, "抵扣授信欠款"))
		})
	}
}

func TestRechargeAlipay_RollsBackWhenCreditEntryConflicts(t *testing.T) {
	truncateTables(t)
	const uid = 982
	const yuan = common.QuotaPerYuan
	const tradeNo = "cash-conflict"
	seedCreditUser(t, uid, 5*yuan, 3*yuan, 0)
	topUp := &TopUp{
		UserId: uid, Amount: 10 * yuan, Money: 10, TradeNo: tradeNo,
		PaymentMethod: PaymentMethodAlipay, PaymentProvider: PaymentProviderAlipayDirect,
		Status: common.TopUpStatusPending,
	}
	require.NoError(t, topUp.Insert())
	_, err := InsertFundEntry(&FundEntry{RefType: FundRefTopUp, RefId: tradeNo + ":ar"})
	require.NoError(t, err)

	require.Error(t, RechargeAlipay(tradeNo, "127.0.0.1"))
	require.False(t, FundEntryExists(FundRefTopUp, tradeNo))
	require.Equal(t, common.TopUpStatusPending, GetTopUpByTradeNo(tradeNo).Status)
	var user User
	require.NoError(t, DB.First(&user, uid).Error)
	require.Zero(t, user.Quota)
	require.EqualValues(t, 3*yuan, user.CreditUsed)
	require.Zero(t, user.CreditSettled)
}

func TestApproveBankTransferOrder_AppliesConfirmedCashToCredit(t *testing.T) {
	truncateTables(t)
	const uid = 983
	const yuan = common.QuotaPerYuan
	seedCreditUser(t, uid, 5*yuan, 3*yuan, 0)
	order, err := CreateBankTransferOrderWithReceipt(uid, 900, "测试转账", "enc")
	require.NoError(t, err)
	require.NoError(t, ApproveBankTransferOrder(order.Id, 9001, 1000, "已确认", "127.0.0.1"))
	require.ErrorIs(t, ApproveBankTransferOrder(order.Id, 9001, 1000, "已确认", "127.0.0.1"), ErrBankTransferNotPending)

	var user User
	require.NoError(t, DB.First(&user, uid).Error)
	require.Equal(t, 7*yuan, user.Quota)
	require.Zero(t, user.CreditUsed)
	require.EqualValues(t, 3*yuan, user.CreditSettled)
	var entries []FundEntry
	require.NoError(t, DB.Where("ref_type = ?", FundRefBankTransfer).Order("id").Find(&entries).Error)
	require.Len(t, entries, 2)
	require.EqualValues(t, 700, entries[0].CashFen)
	require.EqualValues(t, 300, entries[1].CashFen)
	require.Equal(t, order.TradeNo+":ar", entries[1].RefId)
	require.Equal(t, FundSourceBankTransfer, entries[1].Source)
	require.Equal(t, 9001, entries[1].OperatorId)
	require.Equal(t, "已确认", entries[1].Remark)
}
