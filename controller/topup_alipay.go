package controller

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/smartwalle/alipay/v3"
)

func init() {
	model.AlipayClientResetHook = ResetAlipayClient
}

// LogAlipaySandboxStatus emits a startup notice when the Alipay sandbox toggle
// is enabled. Sandbox in a release-mode build is legitimate (initial deployment
// verification before real merchant credentials arrive), so this is just an
// informational reminder rather than an error — easy to grep for in logs and
// reminds the operator to switch off before going live. Must be called from
// main() after model.InitOptionMap() so setting.AlipaySandbox reflects DB state.
func LogAlipaySandboxStatus() {
	if !setting.AlipaySandbox {
		return
	}
	common.SysLog("[ALIPAY-SANDBOX] AlipaySandbox=true. " +
		"All Alipay API calls hit the sandbox endpoint and real users cannot pay through this gateway. " +
		"Toggle off in 系统设置→支付设置→支付宝直连→沙箱模式 when switching to production credentials.")
}

// ---- singleton ----

type alipayClientConfig struct {
	appId      string
	privateKey string
	publicKey  string
	sandbox    bool
}

var (
	alipayMu           sync.Mutex
	alipayCachedConfig *alipayClientConfig
	alipayInst         *alipay.Client
	alipayErr          error
)

var alipayClientBuilder = func(cfg alipayClientConfig) (*alipay.Client, error) {
	// 第三个参数为 isProduction：true 走生产网关，false 走沙箱网关。
	// 由 setting.AlipaySandbox 反向控制。
	client, err := alipay.New(cfg.appId, cfg.privateKey, !cfg.sandbox)
	if err != nil {
		return nil, fmt.Errorf("alipay init: %w", err)
	}
	if err := client.LoadAliPayPublicKey(cfg.publicKey); err != nil {
		return nil, fmt.Errorf("alipay pubkey: %w", err)
	}
	return client, nil
}

func currentAlipayClientConfig() alipayClientConfig {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return alipayClientConfig{
		appId:      setting.AlipayAppId,
		privateKey: setting.AlipayPrivateKey,
		publicKey:  setting.AlipayPublicKey,
		sandbox:    setting.AlipaySandbox,
	}
}

func getAlipayClient() (*alipay.Client, error) {
	cfg := currentAlipayClientConfig()
	alipayMu.Lock()
	defer alipayMu.Unlock()
	if alipayCachedConfig != nil && *alipayCachedConfig == cfg {
		return alipayInst, alipayErr
	}
	client, err := alipayClientBuilder(cfg)
	configCopy := cfg
	alipayCachedConfig = &configCopy
	alipayInst, alipayErr = client, err
	return alipayInst, alipayErr
}

// ResetAlipayClient is called when admin saves new Alipay config.
func ResetAlipayClient() {
	alipayMu.Lock()
	defer alipayMu.Unlock()
	alipayCachedConfig = nil
	alipayInst = nil
	alipayErr = nil
}

// ---- request/response types ----

type AlipayPayRequest struct {
	Amount int64 `json:"amount"` // display units (same as epay)
	// PackageId >0 表示购买充值套餐：金额由套餐决定，忽略 Amount，
	// 且不走散充的金额折扣与分组汇率（见 resolveTopupPackage）
	PackageId int `json:"package_id"`
}

type AlipayPayResponse struct {
	QRCode  string `json:"qr_code,omitempty"`
	PayURL  string `json:"pay_url,omitempty"`
	TradeNo string `json:"trade_no"`
	// Money 本单应付金额。套餐下单时前端拿不到售价（金额由后端按套餐算），
	// 二维码弹窗要显示它
	Money float64 `json:"money"`
}

// ---- handlers ----

// RequestAlipay POST /api/user/self/alipay/pay
func RequestAlipay(c *gin.Context) {
	if !isAlipayEnabled() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "支付宝直连未配置"})
		return
	}
	var req AlipayPayRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "参数错误"})
		return
	}
	userId := c.GetInt("id")

	// 套餐路径：金额与到账额度都由套餐定，最小充值额与分组汇率都不适用
	var pkg *model.TopupPackage
	var pkgPayMoney float64
	var pkgQuota int64
	if req.PackageId > 0 {
		// 限购的「检查-写入」必须串行，且这把锁与支付渠道无关（见 LockPackagePurchase）
		LockPackagePurchase(userId, req.PackageId)
		defer UnlockPackagePurchase(userId, req.PackageId)

		p, money, quota, perr := resolveTopupPackage(userId, req.PackageId)
		if perr != nil {
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": perr.Error()})
			return
		}
		pkg, pkgPayMoney, pkgQuota = p, money, quota
	} else if req.Amount < int64(setting.AlipayMinTopUp) {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", setting.AlipayMinTopUp)})
		return
	}

	group, err := model.GetUserGroup(userId, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "获取用户分组失败"})
		return
	}

	// Pattern C: at most one pending alipay order per user. Acquire a per-user
	// lock to defeat ms-level double-clicks, then close any prior pending
	// orders for this user before creating a new one.
	LockUserPayCreation(userId, "alipay")
	defer UnlockUserPayCreation(userId, "alipay")
	closePendingAlipayForUser(userId)

	// 两条路径彻底分开算，**不是**先按散充算完再覆盖：套餐请求的 req.Amount 为 0，
	// getDirectPayMoney 会返回 0 并被 `payMoney < 0.01` 守卫直接拦下，覆盖那行永远
	// 执行不到——套餐一单也下不出来。原实现就踩了这个，且守卫在两行之间，只看自己
	// 插入的两处发现不了。
	var payMoney float64
	var internalQuota int64
	if pkg != nil {
		// 套餐：金额与到账额度都由套餐定，不走散充的金额折扣、分组汇率与展示单位换算
		payMoney = pkgPayMoney
		internalQuota = pkgQuota
	} else {
		// Calculate CNY to charge (direct pay: skip Price for CNY display mode)
		if operation_setting.GetQuotaDisplayType() == operation_setting.QuotaDisplayTypeTokens && !requireTopupFX(c) {
			return
		}
		payMoney = getDirectPayMoney(req.Amount, group)
		if payMoney < 0.01 {
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值金额过低"})
			return
		}

		var ok bool
		internalQuota, ok = directTopupQuota(req.Amount)
		if !ok {
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值额度无效"})
			return
		}
	}

	client, err := getAlipayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), "alipay client init: "+err.Error())
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "支付宝服务初始化失败"})
		return
	}

	tradeNo := fmt.Sprintf("ALI%dNO%s%d", userId, common.GetRandomString(6), time.Now().Unix())
	notifyURL := service.GetCallbackAddress() + "/api/alipay/notify"
	returnURL := service.GetCallbackAddress() + "/console/log"
	moneyStr := fmt.Sprintf("%.2f", payMoney)
	orderSubject := "充值"
	if pkg != nil {
		orderSubject = packageOrderSubject(pkg)
	}

	var qrCode, payURL string
	preParam := alipay.TradePreCreate{}
	preParam.OutTradeNo = tradeNo
	preParam.TotalAmount = moneyStr
	preParam.Subject = orderSubject
	preParam.ProductCode = "FACE_TO_FACE_PAYMENT"
	preParam.NotifyURL = notifyURL
	preRsp, preErr := client.TradePreCreate(c.Request.Context(), preParam)
	if preErr == nil && !preRsp.IsFailure() && strings.TrimSpace(preRsp.QRCode) != "" {
		qrCode = preRsp.QRCode
	} else {
		pageParam := alipay.TradePagePay{}
		pageParam.OutTradeNo = tradeNo
		pageParam.TotalAmount = moneyStr
		pageParam.Subject = orderSubject
		pageParam.ProductCode = "FAST_INSTANT_TRADE_PAY"
		pageParam.NotifyURL = notifyURL
		pageParam.ReturnURL = returnURL
		pageURL, pageErr := client.TradePagePay(pageParam)
		if pageErr != nil {
			logger.LogError(c.Request.Context(), fmt.Sprintf("alipay create order failed user=%d trade=%s err=%v", userId, tradeNo, pageErr))
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": "拉起支付宝失败"})
			return
		}
		payURL = pageURL.String()
	}

	topUp := &model.TopUp{
		UserId:          userId,
		Amount:          internalQuota,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodAlipay,
		PaymentProvider: model.PaymentProviderAlipayDirect,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
		PackageId:       req.PackageId,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("alipay insert topup failed user=%d trade=%s err=%v", userId, tradeNo, err))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": AlipayPayResponse{
			QRCode:  qrCode,
			PayURL:  payURL,
			TradeNo: tradeNo,
			Money:   payMoney,
		},
	})
}

// AlipayNotify POST /api/alipay/notify
func AlipayNotify(c *gin.Context) {
	client, err := getAlipayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), "alipay notify: client not ready: "+err.Error())
		c.String(http.StatusOK, "fail")
		return
	}

	if err := c.Request.ParseForm(); err != nil {
		c.String(http.StatusOK, "fail")
		return
	}

	notification, err := client.DecodeNotification(c.Request.Context(), c.Request.Form)
	if err != nil {
		logger.LogError(c.Request.Context(), "alipay notify decode: "+err.Error())
		c.String(http.StatusOK, "fail")
		return
	}

	if notification.TradeStatus != alipay.TradeStatusSuccess && notification.TradeStatus != alipay.TradeStatusFinished {
		c.String(http.StatusOK, "success") // non-success event, ack to prevent retry
		return
	}

	tradeNo := notification.OutTradeNo
	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	callerIp := c.ClientIP()
	if err := model.RechargeAlipay(tradeNo, callerIp); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("alipay recharge failed trade=%s err=%v", tradeNo, err))
		c.String(http.StatusOK, "fail")
		return
	}
	c.String(http.StatusOK, "success")
}

// QueryAlipayOrder GET /api/user/self/alipay/query?trade_no=xxx
func QueryAlipayOrder(c *gin.Context) {
	tradeNo := strings.TrimSpace(c.Query("trade_no"))
	if tradeNo == "" {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "缺少 trade_no"})
		return
	}

	topUp := model.GetTopUpByTradeNo(tradeNo)
	if topUp == nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "订单不存在"})
		return
	}
	if topUp.UserId != c.GetInt("id") {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "无权访问"})
		return
	}

	// Already in terminal state — return immediately
	if topUp.Status == common.TopUpStatusSuccess || topUp.Status == common.TopUpStatusFailed || topUp.Status == common.TopUpStatusExpired {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": topUp.Status})
		return
	}

	client, err := getAlipayClient()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": topUp.Status})
		return
	}

	queryParam := alipay.TradeQuery{}
	queryParam.OutTradeNo = tradeNo
	result, err := client.TradeQuery(c.Request.Context(), queryParam)
	if err != nil || result.IsFailure() {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": topUp.Status})
		return
	}

	if result.TradeStatus == alipay.TradeStatusSuccess || result.TradeStatus == alipay.TradeStatusFinished {
		LockOrder(tradeNo)
		_ = model.RechargeAlipay(tradeNo, c.ClientIP())
		UnlockOrder(tradeNo)
		topUp = model.GetTopUpByTradeNo(tradeNo)
	}

	status := common.TopUpStatusPending
	if topUp != nil {
		status = topUp.Status
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": status})
}

// closePendingAlipayForUser implements Pattern C's "at most 1 pending per user"
// rule with a fully-async cleanup design for low hot-path latency:
//
//   - SYNC (in hot path): one cheap DB query that captures the list of the
//     user's prior pending alipay trade_nos. Returns in <10ms.
//   - ASYNC (goroutine, fire-and-forget): mark each captured trade_no expired
//     locally, then call alipay.trade.close on each upstream. The goroutine
//     uses context.Background() because it outlives the gin request.
//
// Important: the sync DB query happens BEFORE the new order is inserted by
// the caller, so the captured list will never include the just-to-be-created
// new trade_no — the goroutine cannot accidentally close the user's fresh QR.
//
// Pattern C's "at most 1 pending" invariant becomes eventually-consistent:
// for a brief window after the hot path returns, the old orders are still
// pending in DB while the goroutine catches up. The window is microseconds-
// to-milliseconds in steady state and bounded by per-user lock + frontend
// button gating, so it never causes user-visible duplicate-pending issues.
//
// Race with concurrent webhook is safe — model.UpdatePendingTopUpStatus only
// flips status when the row is still pending, so a webhook that already wrote
// status=success will not be overwritten.
func closePendingAlipayForUser(userId int) {
	var oldTradeNos []string
	model.DB.Model(&model.TopUp{}).
		Where("user_id = ? AND payment_provider = ? AND status = ?",
			userId, model.PaymentProviderAlipayDirect, common.TopUpStatusPending).
		Pluck("trade_no", &oldTradeNos)
	if len(oldTradeNos) == 0 {
		return
	}

	go func() {
		for _, tn := range oldTradeNos {
			_ = model.UpdatePendingTopUpStatus(tn, model.PaymentProviderAlipayDirect, common.TopUpStatusExpired)
		}
		client, err := getAlipayClient()
		if err != nil {
			common.SysLog(fmt.Sprintf("alipay async close: client not ready: %v", err))
			return
		}
		for _, tn := range oldTradeNos {
			closeParam := alipay.TradeClose{}
			closeParam.OutTradeNo = tn
			if _, err := client.TradeClose(context.Background(), closeParam); err != nil &&
				!strings.Contains(err.Error(), "ACQ.TRADE_NOT_EXIST") &&
				!strings.Contains(err.Error(), "ACQ.TRADE_HAS_CLOSE") {
				common.SysLog(fmt.Sprintf("alipay async close %s: %v", tn, err))
			}
		}
	}()
}

// CloseExpiredAlipayOrders should be called by a cron task to close stale pending orders.
func CloseExpiredAlipayOrders() {
	if !isAlipayEnabled() {
		return
	}
	client, err := getAlipayClient()
	if err != nil {
		common.SysError("alipay close expired: client not ready: " + err.Error())
		return
	}

	// Find pending orders older than 15 minutes
	cutoff := time.Now().Add(-15 * time.Minute).Unix()
	var orders []model.TopUp
	model.DB.Where("payment_provider = ? AND status = ? AND create_time < ?",
		model.PaymentProviderAlipayDirect, common.TopUpStatusPending, cutoff).Find(&orders)

	closed := 0
	for _, order := range orders {
		closeParam := alipay.TradeClose{}
		closeParam.OutTradeNo = order.TradeNo
		// Use context.Background() — passing nil makes smartwalle/alipay/v3 fail
		// with "net/http: nil Context", short-circuiting the local status update.
		_, err := client.TradeClose(context.Background(), closeParam)
		// Both ACQ.TRADE_NOT_EXIST (alipay never knew about it) and
		// ACQ.TRADE_HAS_CLOSE (already closed upstream) are benign — fall through
		// to local status update. Anything else is logged and skipped so we don't
		// mark a still-payable order as expired.
		if err != nil &&
			!strings.Contains(err.Error(), "ACQ.TRADE_NOT_EXIST") &&
			!strings.Contains(err.Error(), "ACQ.TRADE_HAS_CLOSE") {
			common.SysError(fmt.Sprintf("alipay close order %s: %v", order.TradeNo, err))
			continue
		}
		_ = model.UpdatePendingTopUpStatus(order.TradeNo, model.PaymentProviderAlipayDirect, common.TopUpStatusExpired)
		closed++
	}
	if len(orders) > 0 {
		common.SysLog(fmt.Sprintf("alipay close expired: scanned=%d, closed=%d", len(orders), closed))
	}
}
