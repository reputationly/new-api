package controller

import (
	"bytes"
	"context"
	"fmt"
	"io"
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
	"github.com/wechatpay-apiv3/wechatpay-go/core"
	"github.com/wechatpay-apiv3/wechatpay-go/core/auth/verifiers"
	"github.com/wechatpay-apiv3/wechatpay-go/core/notify"
	"github.com/wechatpay-apiv3/wechatpay-go/core/option"
	"github.com/wechatpay-apiv3/wechatpay-go/services/payments"
	"github.com/wechatpay-apiv3/wechatpay-go/services/payments/native"
	"github.com/wechatpay-apiv3/wechatpay-go/utils"
)

func init() {
	model.WxpayClientResetHook = ResetWxpayClient
}

// ---- singleton ----

type wxpayClientConfig struct {
	appId       string
	mchId       string
	privateKey  string
	certSerial  string
	publicKey   string
	publicKeyId string
	apiV3Key    string
}

var (
	wxpayMu            sync.Mutex
	wxpayCachedConfig  *wxpayClientConfig
	wxpayCachedClients *wxpayClients
	wxpayErr           error
)

type wxpayClients struct {
	client  *core.Client
	handler *notify.Handler
}

var wxpayClientBuilder = func(cfg wxpayClientConfig) (*wxpayClients, error) {
	privKey, err := utils.LoadPrivateKey(formatWxpayPEM(cfg.privateKey, "PRIVATE KEY"))
	if err != nil {
		return nil, fmt.Errorf("wxpay load private key: %w", err)
	}
	pubKey, err := utils.LoadPublicKey(formatWxpayPEM(cfg.publicKey, "PUBLIC KEY"))
	if err != nil {
		return nil, fmt.Errorf("wxpay load public key: %w", err)
	}
	verifier := verifiers.NewSHA256WithRSAPubkeyVerifier(cfg.publicKeyId, *pubKey)
	client, err := core.NewClient(context.Background(),
		option.WithMerchantCredential(cfg.mchId, cfg.certSerial, privKey),
		option.WithVerifier(verifier),
	)
	if err != nil {
		return nil, fmt.Errorf("wxpay init client: %w", err)
	}
	handler, err := notify.NewRSANotifyHandler(cfg.apiV3Key, verifier)
	if err != nil {
		return nil, fmt.Errorf("wxpay init notify handler: %w", err)
	}
	return &wxpayClients{client: client, handler: handler}, nil
}

func currentWxpayClientConfig() wxpayClientConfig {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return wxpayClientConfig{
		appId:       setting.WxpayAppId,
		mchId:       setting.WxpayMchId,
		privateKey:  setting.WxpayPrivateKey,
		certSerial:  setting.WxpayCertSerial,
		publicKey:   setting.WxpayPublicKey,
		publicKeyId: setting.WxpayPublicKeyId,
		apiV3Key:    setting.WxpayApiV3Key,
	}
}

func getWxpayClient() (*wxpayClients, error) {
	cfg := currentWxpayClientConfig()
	wxpayMu.Lock()
	defer wxpayMu.Unlock()
	if wxpayCachedConfig != nil && *wxpayCachedConfig == cfg {
		return wxpayCachedClients, wxpayErr
	}
	clients, err := wxpayClientBuilder(cfg)
	configCopy := cfg
	wxpayCachedConfig = &configCopy
	wxpayCachedClients, wxpayErr = clients, err
	return wxpayCachedClients, wxpayErr
}

// ResetWxpayClient is called when admin saves new WeChat Pay config.
func ResetWxpayClient() {
	wxpayMu.Lock()
	defer wxpayMu.Unlock()
	wxpayCachedConfig = nil
	wxpayCachedClients = nil
	wxpayErr = nil
}

func formatWxpayPEM(key, keyType string) string {
	key = strings.TrimSpace(key)
	if strings.HasPrefix(key, "-----BEGIN") {
		return key
	}
	return fmt.Sprintf("-----BEGIN %s-----\n%s\n-----END %s-----", keyType, key, keyType)
}

// ---- request/response types ----

type WxpayPayRequest struct {
	Amount int64 `json:"amount"` // display units (same as epay)
	// PackageId >0 表示购买充值套餐：金额由套餐决定，忽略 Amount，
	// 且不走散充的金额折扣与分组汇率（见 resolveTopupPackage）
	PackageId int `json:"package_id"`
}

type WxpayPayResponse struct {
	QRCode  string `json:"qr_code"`
	TradeNo string `json:"trade_no"`
	// Money 本单应付金额。套餐下单时前端拿不到售价（金额由后端按套餐算），
	// 二维码弹窗要显示它
	Money float64 `json:"money"`
}

// ---- handlers ----

// RequestWxpay POST /api/user/self/wxpay/pay
func RequestWxpay(c *gin.Context) {
	if !isWxpayEnabled() {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "微信支付未配置"})
		return
	}
	var req WxpayPayRequest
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
	} else if req.Amount < int64(setting.WxpayMinTopUp) {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": fmt.Sprintf("充值数量不能小于 %d", setting.WxpayMinTopUp)})
		return
	}

	group, err := model.GetUserGroup(userId, true)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "获取用户分组失败"})
		return
	}

	// Pattern C: at most one pending wxpay order per user. Acquire per-user
	// lock + close any prior pending orders before creating a new one.
	LockUserPayCreation(userId, "wxpay")
	defer UnlockUserPayCreation(userId, "wxpay")
	closePendingWxpayForUser(userId)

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
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": "支付金额无效"})
			return
		}

		var ok bool
		internalQuota, ok = directTopupQuota(req.Amount)
		if !ok {
			c.JSON(http.StatusOK, gin.H{"message": "error", "data": "充值额度无效"})
			return
		}
	}

	clients, err := getWxpayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), "wxpay client init: "+err.Error())
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "微信支付服务初始化失败"})
		return
	}

	tradeNo := fmt.Sprintf("WX%dNO%s%d", userId, common.GetRandomString(6), time.Now().Unix())
	notifyURL := service.GetCallbackAddress() + "/api/wxpay/notify"

	// Convert yuan to fen (WeChat Pay uses integer fen)
	totalFen := int64(payMoney * 100)
	if totalFen <= 0 {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "支付金额无效"})
		return
	}

	cur := "CNY"
	svc := native.NativeApiService{Client: clients.client}
	resp, _, err := svc.Prepay(c.Request.Context(), native.PrepayRequest{
		Appid: core.String(setting.WxpayAppId),
		Mchid: core.String(setting.WxpayMchId),
		Description: core.String(func() string {
			if pkg != nil {
				return packageOrderSubject(pkg)
			}
			return "充值"
		}()),
		OutTradeNo: core.String(tradeNo),
		NotifyUrl:  core.String(notifyURL),
		Amount:     &native.Amount{Total: core.Int64(totalFen), Currency: &cur},
	})
	if err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("wxpay native prepay failed user=%d trade=%s err=%v", userId, tradeNo, err))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "拉起微信支付失败"})
		return
	}

	codeURL := ""
	if resp.CodeUrl != nil {
		codeURL = *resp.CodeUrl
	}
	if codeURL == "" {
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "微信支付返回二维码为空"})
		return
	}

	topUp := &model.TopUp{
		UserId:          userId,
		Amount:          internalQuota,
		Money:           payMoney,
		TradeNo:         tradeNo,
		PaymentMethod:   model.PaymentMethodWxpay,
		PaymentProvider: model.PaymentProviderWxpayDirect,
		CreateTime:      time.Now().Unix(),
		Status:          common.TopUpStatusPending,
		PackageId:       req.PackageId,
	}
	if err := topUp.Insert(); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("wxpay insert topup failed user=%d trade=%s err=%v", userId, tradeNo, err))
		c.JSON(http.StatusOK, gin.H{"message": "error", "data": "创建订单失败"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "success",
		"data": WxpayPayResponse{
			QRCode:  codeURL,
			TradeNo: tradeNo,
			Money:   payMoney,
		},
	})
}

// WxpayNotify POST /api/wxpay/notify
func WxpayNotify(c *gin.Context) {
	clients, err := getWxpayClient()
	if err != nil {
		logger.LogError(c.Request.Context(), "wxpay notify: client not ready: "+err.Error())
		c.JSON(http.StatusInternalServerError, gin.H{"code": "FAIL", "message": "server error"})
		return
	}

	rawBody, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "read body error"})
		return
	}

	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, "/", io.NopCloser(bytes.NewReader(rawBody)))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"code": "FAIL", "message": "build request error"})
		return
	}
	for k, vals := range c.Request.Header {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}

	var tx payments.Transaction
	nr, err := clients.handler.ParseNotifyRequest(c.Request.Context(), req, &tx)
	if err != nil {
		logger.LogError(c.Request.Context(), "wxpay notify parse: "+err.Error())
		c.JSON(http.StatusBadRequest, gin.H{"code": "FAIL", "message": "verify error"})
		return
	}
	if nr.EventType != "TRANSACTION.SUCCESS" {
		c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "ok"})
		return
	}

	tradeState := ""
	if tx.TradeState != nil {
		tradeState = *tx.TradeState
	}
	if tradeState != "SUCCESS" {
		c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "ok"})
		return
	}

	tradeNo := ""
	if tx.OutTradeNo != nil {
		tradeNo = *tx.OutTradeNo
	}
	if tradeNo == "" {
		c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "ok"})
		return
	}

	LockOrder(tradeNo)
	defer UnlockOrder(tradeNo)

	callerIp := c.ClientIP()
	if err := model.RechargeWxpay(tradeNo, callerIp); err != nil {
		logger.LogError(c.Request.Context(), fmt.Sprintf("wxpay recharge failed trade=%s err=%v", tradeNo, err))
		c.JSON(http.StatusInternalServerError, gin.H{"code": "FAIL", "message": "recharge error"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"code": "SUCCESS", "message": "ok"})
}

// QueryWxpayOrder GET /api/user/self/wxpay/query?trade_no=xxx
func QueryWxpayOrder(c *gin.Context) {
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

	clients, err := getWxpayClient()
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": topUp.Status})
		return
	}

	svc := native.NativeApiService{Client: clients.client}
	tx, _, err := svc.QueryOrderByOutTradeNo(c.Request.Context(), native.QueryOrderByOutTradeNoRequest{
		OutTradeNo: core.String(tradeNo),
		Mchid:      core.String(setting.WxpayMchId),
	})
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"message": "success", "data": topUp.Status})
		return
	}

	if tx.TradeState != nil && *tx.TradeState == "SUCCESS" {
		LockOrder(tradeNo)
		_ = model.RechargeWxpay(tradeNo, c.ClientIP())
		UnlockOrder(tradeNo)
		topUp = model.GetTopUpByTradeNo(tradeNo)
	}

	status := common.TopUpStatusPending
	if topUp != nil {
		status = topUp.Status
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": status})
}

// closePendingWxpayForUser mirrors closePendingAlipayForUser's two-phase
// async design: capture old trade_nos sync (cheap DB query in hot path),
// fire-and-forget goroutine to mark expired + call upstream close.
func closePendingWxpayForUser(userId int) {
	var oldTradeNos []string
	model.DB.Model(&model.TopUp{}).
		Where("user_id = ? AND payment_provider = ? AND status = ?",
			userId, model.PaymentProviderWxpayDirect, common.TopUpStatusPending).
		Pluck("trade_no", &oldTradeNos)
	if len(oldTradeNos) == 0 {
		return
	}

	go func() {
		for _, tn := range oldTradeNos {
			_ = model.UpdatePendingTopUpStatus(tn, model.PaymentProviderWxpayDirect, common.TopUpStatusExpired)
		}
		clients, err := getWxpayClient()
		if err != nil {
			common.SysLog(fmt.Sprintf("wxpay async close: client not ready: %v", err))
			return
		}
		svc := native.NativeApiService{Client: clients.client}
		for _, tn := range oldTradeNos {
			if _, err := svc.CloseOrder(context.Background(), native.CloseOrderRequest{
				OutTradeNo: core.String(tn),
				Mchid:      core.String(setting.WxpayMchId),
			}); err != nil {
				common.SysLog(fmt.Sprintf("wxpay async close %s: %v", tn, err))
			}
		}
	}()
}

// CloseExpiredWxpayOrders should be called by a cron task to close stale pending orders.
func CloseExpiredWxpayOrders() {
	if !isWxpayEnabled() {
		return
	}
	clients, err := getWxpayClient()
	if err != nil {
		common.SysError("wxpay close expired: client not ready: " + err.Error())
		return
	}

	cutoff := time.Now().Add(-15 * time.Minute).Unix()
	var orders []model.TopUp
	model.DB.Where("payment_provider = ? AND status = ? AND create_time < ?",
		model.PaymentProviderWxpayDirect, common.TopUpStatusPending, cutoff).Find(&orders)

	svc := native.NativeApiService{Client: clients.client}
	for _, order := range orders {
		_, err := svc.CloseOrder(context.Background(), native.CloseOrderRequest{
			OutTradeNo: core.String(order.TradeNo),
			Mchid:      core.String(setting.WxpayMchId),
		})
		if err != nil {
			common.SysError(fmt.Sprintf("wxpay close order %s: %v", order.TradeNo, err))
			continue
		}
		_ = model.UpdatePendingTopUpStatus(order.TradeNo, model.PaymentProviderWxpayDirect, common.TopUpStatusExpired)
	}
}
