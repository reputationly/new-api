package router

import (
	"github.com/QuantumNous/new-api/controller"
	"github.com/QuantumNous/new-api/middleware"

	// Import oauth package to register providers via init()
	_ "github.com/QuantumNous/new-api/oauth"

	"github.com/gin-contrib/gzip"
	"github.com/gin-gonic/gin"
)

func SetApiRouter(router *gin.Engine) {
	apiRouter := router.Group("/api")
	apiRouter.Use(middleware.RouteTag("api"))
	apiRouter.Use(gzip.Gzip(gzip.DefaultCompression))
	apiRouter.Use(middleware.BodyStorageCleanup()) // 清理请求体存储
	apiRouter.Use(middleware.GlobalAPIRateLimit())
	{
		apiRouter.GET("/setup", controller.GetSetup)
		apiRouter.POST("/setup", controller.PostSetup)
		apiRouter.GET("/status", controller.GetStatus)
		apiRouter.GET("/uptime/status", controller.GetUptimeKumaStatus)
		apiRouter.GET("/models", middleware.UserAuth(), controller.DashboardListModels)
		apiRouter.GET("/status/test", middleware.AdminAuth(), controller.TestStatus)
		apiRouter.GET("/notice", controller.GetNotice)
		apiRouter.GET("/user-agreement", controller.GetUserAgreement)
		apiRouter.GET("/privacy-policy", controller.GetPrivacyPolicy)
		apiRouter.GET("/about", controller.GetAbout)
		//apiRouter.GET("/midjourney", controller.GetMidjourney)
		apiRouter.GET("/home_page_content", controller.GetHomePageContent)
		apiRouter.GET("/pricing", middleware.TryUserAuth(), controller.GetPricing)
		apiRouter.GET("/model-test/start", middleware.ModelTestNavigationAuth(), controller.StartModelTest)
		perfMetricsRoute := apiRouter.Group("/perf-metrics")
		perfMetricsRoute.Use(middleware.TryUserAuth())
		{
			perfMetricsRoute.GET("/summary", controller.GetPerfMetricsSummary)
			perfMetricsRoute.GET("", controller.GetPerfMetrics)
		}
		apiRouter.GET("/rankings", controller.GetRankings)
		apiRouter.GET("/platform/overview", middleware.PlatformOverviewAuth(), controller.GetPlatformOverview)
		apiRouter.GET("/platform/overview/keys", middleware.RootAuth(), controller.ListPlatformOverviewAPIKeys)
		apiRouter.POST("/platform/overview/keys", middleware.RootAuth(), controller.CreatePlatformOverviewAPIKey)
		apiRouter.DELETE("/platform/overview/keys/:id", middleware.RootAuth(), controller.RevokePlatformOverviewAPIKey)
		apiRouter.GET("/verification", middleware.EmailVerificationRateLimit(), middleware.TurnstileCheck(), controller.SendEmailVerification)
		apiRouter.GET("/reset_password", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.SendPasswordResetEmail)
		apiRouter.POST("/user/reset", middleware.CriticalRateLimit(), controller.ResetPassword)
		// OAuth routes - specific routes must come before :provider wildcard
		apiRouter.GET("/oauth/state", middleware.CriticalRateLimit(), controller.GenerateOAuthCode)
		apiRouter.POST("/oauth/email/bind", middleware.CriticalRateLimit(), controller.EmailBind)
		// Non-standard OAuth (WeChat, Telegram) - keep original routes
		apiRouter.GET("/oauth/wechat", middleware.CriticalRateLimit(), controller.WeChatAuth)
		apiRouter.POST("/oauth/wechat/bind", middleware.CriticalRateLimit(), controller.WeChatBind)
		apiRouter.GET("/oauth/telegram/login", middleware.CriticalRateLimit(), controller.TelegramLogin)
		apiRouter.GET("/oauth/telegram/bind", middleware.CriticalRateLimit(), controller.TelegramBind)
		// Standard OAuth providers (GitHub, Discord, OIDC, LinuxDO) - unified route
		apiRouter.GET("/oauth/:provider", middleware.CriticalRateLimit(), controller.HandleOAuth)

		apiRouter.POST("/stripe/webhook", controller.StripeWebhook)
		apiRouter.POST("/creem/webhook", controller.CreemWebhook)
		apiRouter.POST("/waffo/webhook", controller.WaffoWebhook)
		//apiRouter.POST("/waffo-pancake/webhook", controller.WaffoPancakeWebhook)
		apiRouter.POST("/alipay/notify", controller.AlipayNotify)
		apiRouter.GET("/alipay/notify", controller.AlipayNotify)
		apiRouter.POST("/wxpay/notify", controller.WxpayNotify)

		// Universal secure verification routes
		apiRouter.GET("/verify", middleware.UserAuth(), middleware.DisableCache(), controller.IdentityVerificationStatus)
		apiRouter.POST("/verify", middleware.UserAuth(), middleware.CriticalRateLimit(), controller.UniversalVerify)

		// 素材库网页接口（规格 §12）。子账号的只读/冻结等门禁在 arkassetlib PrepareEnv 与凭据接口内判定。
		arkSelf := apiRouter.Group("/ark-asset/self")
		arkSelf.Use(middleware.UserAuth())
		{
			arkSelf.GET("/status", controller.ArkAssetSelfStatus)
			arkSelf.GET("/assets", controller.ArkAssetSelfListAssets)
			arkSelf.POST("/assets", controller.ArkAssetSelfCreateAssets)
			arkSelf.POST("/assets/upload", maxBytesBody(uploadBodyLimitBytes()), controller.ArkAssetSelfUpload)
			arkSelf.GET("/assets/:aid", controller.ArkAssetSelfGetAsset)
			arkSelf.PUT("/assets/:aid", controller.ArkAssetSelfUpdateAsset)
			arkSelf.DELETE("/assets/:aid", controller.ArkAssetSelfDeleteAsset)
			arkSelf.GET("/credentials", controller.ArkAssetSelfListCredentials)
			arkSelf.POST("/credentials", controller.ArkAssetSelfCreateCredential)
			arkSelf.PUT("/credentials/:id", controller.ArkAssetSelfUpdateCredential)
			arkSelf.DELETE("/credentials/:id", controller.ArkAssetSelfDeleteCredential)
		}
		arkAdmin := apiRouter.Group("/ark-asset/admin")
		arkAdmin.Use(middleware.AdminAuth())
		{
			arkAdmin.GET("/hosting-candidates", controller.ArkAssetAdminHostingCandidates)
			arkAdmin.POST("/verify", controller.ArkAssetAdminVerify)
			arkAdmin.GET("/usage", controller.ArkAssetAdminUsage)
			arkAdmin.POST("/reconcile", controller.ArkAssetAdminReconcile)
			arkAdmin.POST("/face-detect-test", controller.ArkAssetAdminFaceDetectTest)
			arkAdmin.GET("/users/:id/permission", controller.ArkAssetAdminGetUserPermission)
			arkAdmin.PUT("/users/:id/permission", controller.ArkAssetAdminUpdateUserPermission)
			arkAdmin.GET("/assets", controller.ArkAssetAdminListAssets)
			arkAdmin.DELETE("/assets/:id", controller.ArkAssetAdminDeleteAsset)
		}

		// 小助手（DSH 客户端）反馈：匿名不可提交，必须带会话或有效 new-api 令牌。
		// 该接口可能由外置 iframe 跨域调用，/api 组默认没有 CORS；这里显式挂上并补
		// OPTIONS 预检路由（gin 只对已注册方法的路径执行路由中间件）。
		apiRouter.OPTIONS("/assistant/feedback", middleware.CORSForTokenAPI())
		apiRouter.POST("/assistant/feedback", middleware.CORSForTokenAPI(), middleware.AssistantFeedbackRateLimit(), middleware.TokenOrUserAuth(), controller.SubmitAssistantFeedback)

		userRoute := apiRouter.Group("/user")
		{
			userRoute.POST("/register", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.Register)
			userRoute.POST("/login", middleware.CriticalRateLimit(), middleware.TurnstileCheck(), controller.Login)
			userRoute.POST("/login/2fa", middleware.CriticalRateLimit(), controller.Verify2FALogin)
			userRoute.POST("/passkey/login/begin", middleware.CriticalRateLimit(), controller.PasskeyLoginBegin)
			userRoute.POST("/passkey/login/finish", middleware.CriticalRateLimit(), controller.PasskeyLoginFinish)
			//userRoute.POST("/tokenlog", middleware.CriticalRateLimit(), controller.TokenLog)
			userRoute.GET("/logout", controller.Logout)
			userRoute.POST("/epay/notify", controller.EpayNotify)
			userRoute.GET("/epay/notify", controller.EpayNotify)
			userRoute.GET("/groups", controller.GetUserGroups)

			selfRoute := userRoute.Group("/")
			selfRoute.Use(middleware.UserAuth())
			{
				selfRoute.GET("/self/groups", controller.GetUserGroups)
				selfRoute.GET("/self", controller.GetSelf)
				selfRoute.GET("/models", controller.GetUserModels)
				// 子账户凭据由企业主账户管理（M3-4）：禁止自改用户名/密码/显示名。
				selfRoute.PUT("/self", middleware.SubAccountForbidden(), controller.UpdateSelf)
				// 子账户由企业主账户管理生命周期，禁止自删（否则绕过「有绑定不可删」的绑定保护）
				selfRoute.DELETE("/self", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.DeleteSelf)
				// 访问令牌不随改密码作废，子账户持有它会让企业「重置密码收回权限」失效。
				selfRoute.GET("/token", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.GenerateAccessToken)
				selfRoute.GET("/passkey", controller.PasskeyStatus)
				// 子账户不得自设 passkey（M3-4）：注册新登录因子会让企业「改密码吊销」失效。
				selfRoute.POST("/passkey/register/begin", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.PasskeyRegisterBegin)
				selfRoute.POST("/passkey/register/finish", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.PasskeyRegisterFinish)
				selfRoute.POST("/passkey/verify/begin", controller.PasskeyVerifyBegin)
				selfRoute.POST("/passkey/verify/finish", controller.PasskeyVerifyFinish)
				selfRoute.DELETE("/passkey", controller.PasskeyDelete)
				// 子账户黑名单：一切能改变余额/产生消费承诺的入口全部封死（设计 §4.4）。
				// 子账户是企业主账户的只读视图，不能充值/兑换/邀请/认证/管理令牌。
				selfRoute.GET("/aff", middleware.SubAccountForbidden(), controller.GetAffCode)
				selfRoute.GET("/aff/invitees", middleware.SubAccountForbidden(), controller.GetAffInvitees)
				selfRoute.GET("/topup/info", controller.GetTopUpInfo)
				selfRoute.GET("/topup/packages", controller.GetTopupPackages)
				selfRoute.GET("/topup/self", controller.GetUserTopUps)
				selfRoute.POST("/topup", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), controller.TopUp)
				selfRoute.POST("/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestEpay)
				selfRoute.POST("/amount", middleware.SubAccountForbidden(), controller.RequestAmount)
				selfRoute.POST("/stripe/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestStripePay)
				selfRoute.POST("/stripe/amount", middleware.SubAccountForbidden(), controller.RequestStripeAmount)
				selfRoute.POST("/creem/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestCreemPay)
				selfRoute.POST("/waffo/amount", middleware.SubAccountForbidden(), controller.RequestWaffoAmount)
				selfRoute.POST("/waffo/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestWaffoPay)
				//selfRoute.POST("/waffo-pancake/amount", controller.RequestWaffoPancakeAmount)
				//selfRoute.POST("/waffo-pancake/pay", middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestWaffoPancakePay)
				selfRoute.POST("/alipay/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestAlipay)
				selfRoute.GET("/alipay/query", controller.QueryAlipayOrder)
				selfRoute.POST("/wxpay/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.RequestWxpay)
				selfRoute.GET("/wxpay/query", controller.QueryWxpayOrder)
				selfRoute.POST("/aff_transfer", middleware.SubAccountForbidden(), controller.TransferAffQuota)
				selfRoute.PUT("/setting", controller.UpdateUserSetting)

				// 2FA routes — 子账户不得自设 2FA（M3-4），同 passkey 理由；禁用/查询保留。
				selfRoute.GET("/2fa/status", controller.Get2FAStatus)
				// 启用 2FA 必须先拿到 setup 下发的密钥，所以身份确认放在 setup。
				selfRoute.POST("/2fa/setup", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.Setup2FA)
				selfRoute.POST("/2fa/enable", middleware.SubAccountForbidden(), controller.Enable2FA)
				selfRoute.POST("/2fa/disable", controller.Disable2FA)
				selfRoute.POST("/2fa/backup_codes", middleware.SubAccountForbidden(), controller.RegenerateBackupCodes)

				// Check-in routes
				selfRoute.GET("/checkin", controller.GetCheckinStatus)
				selfRoute.POST("/checkin", middleware.SubAccountForbidden(), middleware.TurnstileCheck(), controller.DoCheckin)
				selfRoute.GET("/points/overview", controller.GetPointsOverview)
				selfRoute.GET("/points/lots/summary", controller.GetPointsLotsSummary)
				selfRoute.GET("/points/lots", controller.GetPointsLots)

				// Custom OAuth bindings
				selfRoute.GET("/oauth/bindings", controller.GetUserOAuthBindings)
				selfRoute.DELETE("/oauth/bindings/:provider_id", controller.UnbindCustomOAuth)

				// KYC routes — 子账户不是独立法律主体，写操作封禁
				selfRoute.GET("/kyc", controller.GetKYCStatus)
				selfRoute.POST("/kyc", middleware.SubAccountForbidden(), controller.SubmitKYC)
				selfRoute.PUT("/kyc", middleware.SubAccountForbidden(), controller.UpdateKYC)
				selfRoute.DELETE("/kyc", middleware.SubAccountForbidden(), controller.DeleteKYC)

				// Enterprise certification routes — 同上，写操作封禁
				selfRoute.GET("/enterprise", controller.GetEnterpriseStatus)
				selfRoute.POST("/enterprise", middleware.SubAccountForbidden(), controller.SubmitEnterprise)
				selfRoute.PUT("/enterprise", middleware.SubAccountForbidden(), controller.UpdateEnterprise)
				selfRoute.DELETE("/enterprise", middleware.SubAccountForbidden(), controller.DeleteEnterprise)
				selfRoute.GET("/bank_transfer/config", controller.GetBankTransferConfig)
				selfRoute.GET("/bank_transfer/self", controller.GetUserBankTransfers)
				selfRoute.POST("/bank_transfer", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), controller.SubmitBankTransfer)
				selfRoute.DELETE("/bank_transfer/:id", middleware.SubAccountForbidden(), controller.CancelBankTransfer)
				selfRoute.GET("/invoice/quota", controller.GetInvoiceQuota)
				selfRoute.GET("/invoice/self", controller.GetUserInvoices)
				selfRoute.POST("/invoice", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), controller.SubmitInvoice)
				selfRoute.DELETE("/invoice/:id", middleware.SubAccountForbidden(), controller.CancelInvoice)
				selfRoute.GET("/invoice/:id/file", controller.GetUserInvoiceFile)

				// 子账户管理（企业主账户操作）。全部挂 SubAccountForbidden 防套娃；
				// enterprise_status==2 前置校验在 controller 内进行。
				selfRoute.GET("/sub_account", middleware.SubAccountForbidden(), controller.GetSubAccounts)
				selfRoute.POST("/sub_account", middleware.SubAccountForbidden(), controller.CreateSubAccount)
				selfRoute.PUT("/sub_account/:id/password", middleware.SubAccountForbidden(), controller.ResetSubAccountPassword)
				selfRoute.PUT("/sub_account/:id/status", middleware.SubAccountForbidden(), controller.SetSubAccountStatus)
				selfRoute.DELETE("/sub_account/:id", middleware.SubAccountForbidden(), controller.DeleteSubAccount)
				selfRoute.GET("/sub_account/:id/bindings", middleware.SubAccountForbidden(), controller.GetSubAccountBindings)
				selfRoute.POST("/sub_account/:id/bind", middleware.SubAccountForbidden(), controller.BindSubAccountToken)
				selfRoute.POST("/sub_account/:id/unbind", middleware.SubAccountForbidden(), controller.UnbindSubAccountToken)

				// Feedback (建议及咨询/工单) routes
				selfRoute.GET("/feedback/topics", controller.GetUserFeedbackTopics)
				selfRoute.POST("/feedback/topics", middleware.CriticalRateLimit(), controller.CreateFeedbackTopic)
				selfRoute.GET("/feedback/unread", controller.GetUserFeedbackUnread)
				selfRoute.GET("/feedback/images/:imageId", controller.GetUserFeedbackImage)
				selfRoute.GET("/feedback/topics/:id", controller.GetUserFeedbackTopicDetail)
				selfRoute.POST("/feedback/topics/:id/messages", middleware.CriticalRateLimit(), controller.ReplyFeedbackTopic)
				selfRoute.PUT("/feedback/topics/:id/close", controller.CloseFeedbackTopicByUser)
			}

			// 用户管理页对普通管理员开放（前端 AdminRoute）。越权由各控制器自己挡：
			// 只能管比自己角色低的用户，提升为管理员仅超管可做
			userManageRoute := userRoute.Group("/")
			userManageRoute.Use(middleware.AdminAuth())
			{
				userManageRoute.GET("/", controller.GetAllUsers)
				userManageRoute.GET("/search", controller.SearchUsers)
				userManageRoute.GET("/:id/oauth/bindings", controller.GetUserOAuthBindingsByAdmin)
				userManageRoute.DELETE("/:id/oauth/bindings/:provider_id", controller.UnbindCustomOAuthByAdmin)
				userManageRoute.DELETE("/:id/bindings/:binding_type", controller.AdminClearUserBinding)
				userManageRoute.POST("/", controller.CreateUser)
				userManageRoute.POST("/manage", controller.ManageUser)
				userManageRoute.PUT("/", controller.UpdateUser)
				userManageRoute.DELETE("/:id", controller.DeleteUser)
				userManageRoute.DELETE("/:id/reset_passkey", controller.AdminResetPasskey)
				userManageRoute.GET("/2fa/stats", controller.Admin2FAStats)
				userManageRoute.DELETE("/:id/2fa", controller.AdminDisable2FA)
			}

			adminRoute := userRoute.Group("/")
			adminRoute.Use(middleware.AdminAuth())
			{
				adminRoute.GET("/topup", controller.GetAllTopUps)
				// 积分余额溢出批次核查（§9.3）。正常应恒为空；出现即排查发放路径
				// 是否绕过 GrantPoints。
				adminRoute.GET("/points/lots/surplus", controller.GetPointsSurplusLots)
				adminRoute.POST("/topup/complete", controller.AdminCompleteTopUp)
				// 单个用户详情留在 AdminAuth：日志页（使用日志、任务日志）点用户要读
				adminRoute.GET("/:id", controller.GetUser)

				// KYC admin routes — /kyc/admin/by-user/:user_id must be registered before /:id routes
				adminRoute.GET("/kyc/admin", controller.AdminGetKYCList)
				adminRoute.GET("/kyc/admin/by-user/:user_id", controller.AdminGetKYCByUser)
				// 已注销账号占用证件号：列表 AdminAuth 可见（诊断「该证件已被其他账号使用」），
				// 释放是硬删、仅超管可操作（同 reset）。
				adminRoute.GET("/kyc/admin/occupying", controller.AdminGetKYCReleaseList)
				adminRoute.PUT("/kyc/admin/:id/approve", controller.AdminApproveKYC)
				adminRoute.PUT("/kyc/admin/:id/reject", controller.AdminRejectKYC)
				// 重置仅超管：清空认证状态影响较大，叠加 RootAuth 强制（前端按钮也仅 root 可见）
				adminRoute.PUT("/kyc/admin/:id/reset", middleware.RootAuth(), controller.AdminResetKYC)
				adminRoute.PUT("/kyc/admin/:id/release", middleware.RootAuth(), controller.AdminReleaseOccupiedKYC)
				adminRoute.GET("/kyc/admin/:id/reveal", controller.AdminRevealKYC)
				adminRoute.GET("/kyc/admin/:id/images", controller.AdminGetKYCImages)

				// Enterprise admin routes — by-user/:user_id before /:id routes
				adminRoute.GET("/enterprise/admin", controller.AdminGetEnterpriseList)
				adminRoute.GET("/enterprise/admin/by-user/:user_id", controller.AdminGetEnterpriseByUser)
				adminRoute.PUT("/enterprise/admin/:id/approve", controller.AdminApproveEnterprise)
				adminRoute.PUT("/enterprise/admin/:id/reject", controller.AdminRejectEnterprise)
				// 重置仅超管（同 KYC）
				adminRoute.PUT("/enterprise/admin/:id/reset", middleware.RootAuth(), controller.AdminResetEnterprise)
				adminRoute.GET("/enterprise/admin/:id/reveal", controller.AdminRevealEnterprise)
				adminRoute.GET("/enterprise/admin/:id/images", controller.AdminGetEnterpriseImages)
				adminRoute.GET("/bank_transfer/admin", controller.AdminGetBankTransferList)
				adminRoute.GET("/bank_transfer/admin/:id/receipt", controller.AdminGetBankTransferReceipt)
				adminRoute.PUT("/bank_transfer/admin/:id/approve", controller.AdminApproveBankTransfer)
				adminRoute.PUT("/bank_transfer/admin/:id/reject", controller.AdminRejectBankTransfer)
				adminRoute.GET("/invoice/admin", controller.AdminGetInvoiceList)
				adminRoute.PUT("/invoice/admin/:id/issue", controller.AdminIssueInvoice)
				adminRoute.PUT("/invoice/admin/:id/reject", controller.AdminRejectInvoice)
				adminRoute.GET("/invoice/admin/:id/file", controller.AdminGetInvoiceFile)

				// 审核待办计数（侧边栏/页签红点）：实名认证 / 企业认证 / 对公转账+发票
				adminRoute.GET("/review/pending_counts", controller.GetReviewPendingCounts)

				// Feedback admin routes — static segments before /:id
				adminRoute.GET("/feedback/admin/assistant", controller.AdminGetAssistantFeedback)
				adminRoute.GET("/feedback/admin/assistant/:id", controller.AdminGetAssistantFeedbackDetail)
				adminRoute.GET("/feedback/admin/topics", controller.AdminGetFeedbackTopics)
				adminRoute.GET("/feedback/admin/unread", controller.AdminGetFeedbackUnread)
				adminRoute.GET("/feedback/admin/images/:imageId", controller.AdminGetFeedbackImage)
				adminRoute.GET("/feedback/admin/topics/:id", controller.AdminGetFeedbackTopicDetail)
				adminRoute.POST("/feedback/admin/topics/:id/messages", middleware.CriticalRateLimit(), controller.AdminReplyFeedbackTopic)
				adminRoute.PUT("/feedback/admin/topics/:id/status", controller.AdminUpdateFeedbackStatus)
			}
		}

		// Subscription billing (plans, purchase, admin management)
		subscriptionRoute := apiRouter.Group("/subscription")
		subscriptionRoute.Use(middleware.UserAuth())
		{
			subscriptionRoute.GET("/plans", controller.GetSubscriptionPlans)
			subscriptionRoute.GET("/plans/comparison", controller.GetSubscriptionPlanComparison)
			subscriptionRoute.GET("/self", controller.GetSubscriptionSelf)
			subscriptionRoute.PUT("/self/preference", middleware.SubAccountForbidden(), controller.UpdateSubscriptionPreference)
			subscriptionRoute.POST("/epay/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.SubscriptionRequestEpay)
			subscriptionRoute.POST("/stripe/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.SubscriptionRequestStripePay)
			subscriptionRoute.POST("/creem/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.SubscriptionRequestCreemPay)
			subscriptionRoute.POST("/alipay/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.SubscriptionRequestAlipay)
			subscriptionRoute.GET("/alipay/query", controller.SubscriptionQueryAlipayOrder)
			subscriptionRoute.POST("/wxpay/pay", middleware.SubAccountForbidden(), middleware.CriticalRateLimit(), middleware.KYCRequired(), controller.SubscriptionRequestWxpay)
			subscriptionRoute.GET("/wxpay/query", controller.SubscriptionQueryWxpayOrder)
		}
		// 订阅管理页仅超管可见可配（前端 RootRoute）
		subscriptionAdminRoute := apiRouter.Group("/subscription/admin")
		subscriptionAdminRoute.Use(middleware.RootAuth())
		{
			subscriptionAdminRoute.GET("/plans", controller.AdminListSubscriptionPlans)
			subscriptionAdminRoute.POST("/plans", controller.AdminCreateSubscriptionPlan)
			subscriptionAdminRoute.PUT("/plans/:id", controller.AdminUpdateSubscriptionPlan)
			subscriptionAdminRoute.PATCH("/plans/:id", controller.AdminUpdateSubscriptionPlanStatus)
			subscriptionAdminRoute.POST("/entitlement_cost_preview", controller.AdminPreviewEntitlementCost)
			subscriptionAdminRoute.POST("/bind", controller.AdminBindSubscription)

			// User subscription management (admin)
			subscriptionAdminRoute.GET("/users/:id/subscriptions", controller.AdminListUserSubscriptions)
			subscriptionAdminRoute.POST("/users/:id/subscriptions", controller.AdminCreateUserSubscription)
			subscriptionAdminRoute.POST("/user_subscriptions/:id/invalidate", controller.AdminInvalidateUserSubscription)
			subscriptionAdminRoute.DELETE("/user_subscriptions/:id", controller.AdminDeleteUserSubscription)
		}

		// Reconciliation v3.0 (upload-driven). Admin uploads supplier xlsx,
		// system compares against logs in memory, returns full diff in one
		// response. See docs/reconciliation-upload-design.md.
		reconcileAdmin := apiRouter.Group("/reconcile/admin")
		reconcileAdmin.Use(middleware.AdminAuth())
		{
			reconcileAdmin.POST("/upload", controller.AdminReconcileUpload)
			// 收入对账（与上面的成本对账平级：一个对收客户多少，一个对付供应商多少）
			reconcileAdmin.GET("/fund/summary", controller.AdminFundSummary)
			reconcileAdmin.GET("/fund/consistency", controller.AdminFundConsistency)
			reconcileAdmin.GET("/fund/entries", controller.AdminFundEntries)
			reconcileAdmin.GET("/fund/export", controller.AdminFundExportCSV)
			reconcileAdmin.POST("/fund/baseline", controller.AdminInitFundBaseline)
			// 套餐经营：套餐收入 vs 套餐内消耗的外采成本（履约率）
			reconcileAdmin.GET("/plan/fulfillment", controller.AdminPlanFulfillment)
		}

		// Subscription payment callbacks (no auth)
		apiRouter.POST("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/notify", controller.SubscriptionEpayNotify)
		apiRouter.GET("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/epay/return", controller.SubscriptionEpayReturn)
		apiRouter.POST("/subscription/alipay/notify", controller.SubscriptionAlipayNotify)
		apiRouter.GET("/subscription/alipay/notify", controller.SubscriptionAlipayNotify)
		apiRouter.POST("/subscription/wxpay/notify", controller.SubscriptionWxpayNotify)
		optionRoute := apiRouter.Group("/option")
		optionRoute.Use(middleware.RootAuth())
		{
			optionRoute.GET("/", controller.GetOptions)
			// 蒜狸小助手的出厂目录（只读）。设置页的「载入出厂目录」用它 ——
			// 不能拿下发接口的结果反推，那份响应里没有 platform_model。
			optionRoute.GET("/hilo_catalog_default", controller.GetHiloCatalogDefault)
			optionRoute.PUT("/", controller.UpdateOption)
			// 计费编辑器一次保存涉及多个互相依赖的 key，必须整体校验 + 单事务落库。
			optionRoute.POST("/pricing_batch", controller.UpdatePricingOptions)
			optionRoute.GET("/channel_affinity_cache", controller.GetChannelAffinityCacheStats)
			optionRoute.DELETE("/channel_affinity_cache", controller.ClearChannelAffinityCache)
			optionRoute.POST("/rest_model_ratio", controller.ResetModelRatio)
			optionRoute.POST("/migrate_console_setting", controller.MigrateConsoleSetting) // 用于迁移检测的旧键，下个版本会删除
			optionRoute.POST("/notification_test", controller.TestNotification)
			// 聚合模型配置的干跑校验:接受未保存的配置体,让运营在点保存前就看到问题。
			optionRoute.POST("/aggregate_model_dry_run", controller.AggregateModelDryRun)
		}

		modelPricingRoute := apiRouter.Group("/model_pricing", middleware.AdminAuth())
		{
			modelPricingRoute.GET("/options", controller.GetPricingOptions)
			modelPricingRoute.GET("/source_fx", controller.GetModelSourceFX)
			modelPricingRoute.POST("/options", controller.UpdatePricingOptions)
			modelPricingRoute.POST("/reset_model_ratio", controller.ResetModelRatio)
		}

		// Custom OAuth provider management (root only)
		customOAuthRoute := apiRouter.Group("/custom-oauth-provider")
		customOAuthRoute.Use(middleware.RootAuth())
		{
			customOAuthRoute.POST("/discovery", controller.FetchCustomOAuthDiscovery)
			customOAuthRoute.GET("/", controller.GetCustomOAuthProviders)
			customOAuthRoute.GET("/:id", controller.GetCustomOAuthProvider)
			customOAuthRoute.POST("/", controller.CreateCustomOAuthProvider)
			customOAuthRoute.PUT("/:id", controller.UpdateCustomOAuthProvider)
			customOAuthRoute.DELETE("/:id", controller.DeleteCustomOAuthProvider)
		}
		performanceRoute := apiRouter.Group("/performance")
		performanceRoute.Use(middleware.RootAuth())
		{
			performanceRoute.GET("/stats", controller.GetPerformanceStats)
			performanceRoute.DELETE("/disk_cache", controller.ClearDiskCache)
			performanceRoute.POST("/reset_stats", controller.ResetPerformanceStats)
			performanceRoute.POST("/gc", controller.ForceGC)
			performanceRoute.GET("/logs", controller.GetLogFiles)
			performanceRoute.DELETE("/logs", controller.CleanupLogFiles)
		}
		systemRoute := apiRouter.Group("/system")
		systemRoute.Use(middleware.RootAuth())
		{
			systemRoute.POST("/update", middleware.CriticalRateLimit(), controller.PerformUpdate)
		}

		mediaStoreRoute := apiRouter.Group("/media-store")
		mediaStoreRoute.Use(middleware.RootAuth())
		{
			mediaStoreRoute.GET("/stats", controller.GetMediaStoreStats)
			mediaStoreRoute.POST("/snapshot", controller.RefreshMediaStoreStats)
		}

		// 渠道列表与建渠道留在 AdminAuth：对账管理（上传对账）、日志页（渠道筛选）
		// 要读列表，模型部署创建集群后要建对应渠道——这三个页面仍对普通管理员开放。
		channelSharedRoute := apiRouter.Group("/channel")
		channelSharedRoute.Use(middleware.AdminAuth())
		{
			channelSharedRoute.GET("/", controller.GetAllChannels)
			channelSharedRoute.POST("/", controller.AddChannel)
		}

		// 渠道管理页仅超管可见可配（前端 RootRoute），其余渠道接口一并收紧到 RootAuth
		channelRoute := apiRouter.Group("/channel")
		channelRoute.Use(middleware.RootAuth())
		{
			channelRoute.GET("/search", controller.SearchChannels)
			channelRoute.GET("/models", controller.ChannelListModels)
			channelRoute.GET("/missing_cost", controller.GetChannelsMissingCost)
			// 汇总「哪些模型因渠道停用而对用户不可见」：渠道页据此把"一个红点"翻译成
			// "N 个模型不可用"，并给出全站口径的计数。
			channelRoute.GET("/invisible_models", controller.GetChannelInvisibleModels)
			// 「为什么这个模型看不到」的逐闸诊断（渠道/别名/端点类型/媒体配置/缓存）。
			// 响应含渠道 id 与名称，只挂 RootAuth。
			channelRoute.GET("/diagnose", controller.DiagnoseChannelModel)
			channelRoute.GET("/models_enabled", controller.EnabledListModels)
			// 渠道编辑页的保存前预警：这批模型挂在这类渠道上会被判成什么端点
			// （视频/图像/语音端点不会出现在文本体验区）。判据在服务端，避免前端复刻。
			channelRoute.POST("/endpoint_types", controller.GetChannelModelEndpointTypes)
			channelRoute.GET("/:id", controller.GetChannel)
			channelRoute.GET("/:id/cost", controller.GetChannelCosts)
			channelRoute.PUT("/:id/cost", controller.SaveChannelCosts)
			channelRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.SecureVerificationRequired(), controller.GetChannelKey)
			channelRoute.GET("/test", controller.TestAllChannels)
			channelRoute.GET("/test/:id", controller.TestChannel)
			channelRoute.GET("/update_balance", controller.UpdateAllChannelsBalance)
			channelRoute.GET("/update_balance/:id", controller.UpdateChannelBalance)
			channelRoute.PUT("/", controller.UpdateChannel)
			channelRoute.DELETE("/disabled", controller.DeleteDisabledChannel)
			channelRoute.POST("/tag/disabled", controller.DisableTagChannels)
			channelRoute.POST("/tag/enabled", controller.EnableTagChannels)
			channelRoute.PUT("/tag", controller.EditTagChannels)
			channelRoute.DELETE("/:id", controller.DeleteChannel)
			channelRoute.POST("/batch", controller.DeleteChannelBatch)
			channelRoute.POST("/fix", controller.FixChannelsAbilities)
			channelRoute.GET("/fetch_models/:id", controller.FetchUpstreamModels)
			channelRoute.POST("/fetch_models", controller.FetchModels)
			channelRoute.POST("/codex/oauth/start", controller.StartCodexOAuth)
			channelRoute.POST("/codex/oauth/complete", controller.CompleteCodexOAuth)
			channelRoute.POST("/:id/codex/oauth/start", controller.StartCodexOAuthForChannel)
			channelRoute.POST("/:id/codex/oauth/complete", controller.CompleteCodexOAuthForChannel)
			channelRoute.POST("/:id/codex/refresh", controller.RefreshCodexChannelCredential)
			channelRoute.GET("/:id/codex/usage", controller.GetCodexChannelUsage)
			channelRoute.POST("/ollama/pull", controller.OllamaPullModel)
			channelRoute.POST("/ollama/pull/stream", controller.OllamaPullModelStream)
			channelRoute.DELETE("/ollama/delete", controller.OllamaDeleteModel)
			channelRoute.GET("/ollama/version/:id", controller.OllamaVersion)
			channelRoute.POST("/batch/tag", controller.BatchSetChannelTag)
			channelRoute.GET("/tag/models", controller.GetTagModels)
			channelRoute.POST("/copy/:id", controller.CopyChannel)
			channelRoute.POST("/multi_key/manage", controller.ManageMultiKeys)
			channelRoute.POST("/upstream_updates/apply", controller.ApplyChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/apply_all", controller.ApplyAllChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/detect", controller.DetectChannelUpstreamModelUpdates)
			channelRoute.POST("/upstream_updates/detect_all", controller.DetectAllChannelUpstreamModelUpdates)
		}
		tokenRoute := apiRouter.Group("/token")
		tokenRoute.Use(middleware.UserAuth())
		{
			tokenRoute.GET("/", controller.GetAllTokens)
			tokenRoute.GET("/search", middleware.SearchRateLimit(), controller.SearchTokens)
			tokenRoute.GET("/:id", controller.GetToken)
			tokenRoute.POST("/:id/key", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.IdentityVerificationRequired(), controller.GetTokenKey)
			// 子账户令牌页只读：禁止创建/修改/删除（含批量）；读取走 GetAllTokens 的子账户分支。
			tokenRoute.POST("/", middleware.SubAccountForbidden(), middleware.IdentityVerificationRequired(), controller.AddToken)
			tokenRoute.PUT("/", middleware.SubAccountForbidden(), controller.UpdateToken)
			tokenRoute.DELETE("/:id", middleware.SubAccountForbidden(), controller.DeleteToken)
			tokenRoute.POST("/batch", middleware.SubAccountForbidden(), controller.DeleteTokenBatch)
			tokenRoute.POST("/batch/keys", middleware.CriticalRateLimit(), middleware.DisableCache(), middleware.IdentityVerificationRequired(), controller.GetTokenKeysBatch)
		}

		usageRoute := apiRouter.Group("/usage")
		usageRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			tokenUsageRoute := usageRoute.Group("/token")
			tokenUsageRoute.Use(middleware.TokenAuthReadOnly())
			{
				tokenUsageRoute.GET("/", controller.GetTokenUsage)
			}
		}

		redemptionRoute := apiRouter.Group("/redemption")
		redemptionRoute.Use(middleware.AdminAuth())
		{
			redemptionRoute.GET("/", controller.GetAllRedemptions)
			redemptionRoute.GET("/search", controller.SearchRedemptions)
			redemptionRoute.GET("/:id", controller.GetRedemption)
			redemptionRoute.POST("/", controller.AddRedemption)
			redemptionRoute.PUT("/", controller.UpdateRedemption)
			redemptionRoute.DELETE("/invalid", controller.DeleteInvalidRedemption)
			redemptionRoute.DELETE("/:id", controller.DeleteRedemption)
		}
		pointsAdminRoute := apiRouter.Group("/points/admin")
		pointsAdminRoute.Use(middleware.AdminAuth())
		{
			pointsAdminRoute.GET("/options", controller.GetPointsAdminOptions)
			pointsAdminRoute.PUT("/options", controller.UpdatePointsAdminOption)
			pointsAdminRoute.GET("/registration-rewards", controller.GetRegistrationRewards)
			pointsAdminRoute.PUT("/registration-rewards", controller.UpdateRegistrationRewards)
		}
		logRoute := apiRouter.Group("/log")
		logRoute.GET("/", middleware.AdminAuth(), controller.GetAllLogs)
		logRoute.DELETE("/", middleware.RootAuth(), controller.DeleteHistoryLogs)
		logRoute.GET("/stat", middleware.AdminAuth(), controller.GetLogsStat)
		logRoute.GET("/self/stat", middleware.UserAuth(), controller.GetLogsSelfStat)
		logRoute.GET("/channel_affinity_usage_cache", middleware.AdminAuth(), controller.GetChannelAffinityUsageCacheStats)
		logRoute.GET("/search", middleware.AdminAuth(), controller.SearchAllLogs)
		logRoute.GET("/self", middleware.UserAuth(), controller.GetUserLogs)
		logRoute.GET("/self/search", middleware.UserAuth(), middleware.SearchRateLimit(), controller.SearchUserLogs)
		logRoute.GET("/export", middleware.AdminAuth(), controller.ExportAllLogs)
		logRoute.GET("/self/export", middleware.UserAuth(), controller.ExportUserLogs)

		// 内容审核记录。原文查看单独一条路由：列表拿不到密文，看原文必须留痕。
		moderationRoute := apiRouter.Group("/moderation")
		moderationRoute.Use(middleware.AdminAuth())
		{
			moderationRoute.GET("/logs", controller.GetModerationLogs)
			moderationRoute.GET("/logs/summary", controller.GetModerationLogSummary)
			moderationRoute.GET("/logs/:id/content", controller.GetModerationLogContent)
			moderationRoute.GET("/logs/:id/media", controller.GetModerationLogMedia)
			moderationRoute.GET("/category-stats", controller.GetModerationCategoryStats)
			// 策略三件套必须原子保存，理由见 controller/moderation_policy.go 顶部。
			//
			// **单独收紧到 RootAuth**：它写的是 moderation.policies /
			// default_policy / group_policies 三个系统配置项，而这些键原本只能经
			// optionRoute（RootAuth）写入。挂在组的 AdminAuth 上等于让任何普通管理员
			// 都能把类别处置从 block 调成 ignore、把某个分组从 blocking 改成 off——
			// 一次静默的全站放行。读记录的那几个 GET 保持 AdminAuth 不变。
			//
			// 与同一文件里体验区管理页的处置一致（playgroundAdminRoute 也是 RootAuth）。
			moderationRoute.PUT("/policy-config", middleware.RootAuth(), controller.SaveModerationPolicyConfig)
			moderationRoute.GET("/status", controller.GetModerationStatus)
			// 保存前先验一次，免得配置错误要等审核真跑起来才暴露（§8.4）。
			moderationRoute.POST("/test-endpoint", controller.TestModerationEndpoint)
		}

		watermarkRoute := apiRouter.Group("/watermark")
		watermarkRoute.Use(middleware.AdminAuth())
		{
			watermarkRoute.PUT("/config", middleware.RootAuth(), controller.SaveWatermarkConfig)
			watermarkRoute.GET("/status", controller.GetWatermarkStatus)
			watermarkRoute.POST("/preview", controller.PreviewWatermark)
		}

		dataRoute := apiRouter.Group("/data")
		dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
		dataRoute.GET("/users", middleware.AdminAuth(), controller.GetQuotaDatesByUser)
		dataRoute.GET("/groups", middleware.AdminAuth(), controller.GetGroupQuotaDates)
		dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)

		bossDashboardRoute := apiRouter.Group("/boss-dashboard")
		bossDashboardRoute.Use(middleware.AdminAuth())
		{
			bossDashboardRoute.GET("/overview", controller.GetBossDashboardOverview)
			bossDashboardRoute.GET("/config", controller.GetBossDashboardConfig)
			bossDashboardRoute.PUT("/config", controller.UpdateBossDashboardConfig)
			bossDashboardRoute.GET("/chart-config", controller.GetBossDashboardChartConfig)
			bossDashboardRoute.PUT("/chart-config", controller.UpdateBossDashboardChartConfig)
		}
		bossVolcanoRoute := apiRouter.Group("/boss-dashboard/volcano")
		bossVolcanoRoute.Use(middleware.AdminAuth())
		{
			bossVolcanoRoute.GET("/accounts", controller.ListBossVolcanoAccounts)
			bossVolcanoRoute.POST("/accounts", controller.CreateBossVolcanoAccount)
			bossVolcanoRoute.PUT("/accounts/:id", controller.UpdateBossVolcanoAccount)
			bossVolcanoRoute.DELETE("/accounts/:id", controller.DeleteBossVolcanoAccount)
			bossVolcanoRoute.POST("/accounts/:id/sync", controller.SyncBossVolcanoAccount)
			bossVolcanoRoute.POST("/sync", controller.SyncBossVolcanoAccounts)
		}
		// 硅基面板同步器只能写每日快照，不能读看板或改配置；使用独立的
		// BOSS_DASHBOARD_SYNC_TOKEN，不走管理员会话。
		apiRouter.POST("/boss-dashboard/silicon/ingest",
			middleware.BossDashboardSyncAuth(), controller.IngestBossSiliconUsage)

		logRoute.Use(middleware.CORS(), middleware.CriticalRateLimit())
		{
			logRoute.GET("/token", middleware.TokenAuthReadOnly(), controller.GetLogByKey)
		}
		// GET "/" 是既有接口（渠道编辑、订阅计划编辑、模型管理等多处在用，其中
		// 模型管理仍对普通管理员开放），保持 AdminAuth 不动
		groupRoute := apiRouter.Group("/group", middleware.AdminAuth())
		{
			groupRoute.GET("/", controller.GetGroups)
			groupRoute.GET("/overview", controller.GetGroupOverview)
			groupRoute.GET("/models", controller.GetGroupModels)
			groupRoute.GET("/references", controller.GetGroupReferences)
			groupRoute.POST("/resolve", controller.ResolveGroupRatioPreview)
			groupRoute.GET("/options", controller.GetGroupOptions)
			groupRoute.POST("/options", controller.UpdateGroupOptions)
		}

		prefillGroupRoute := apiRouter.Group("/prefill_group")
		prefillGroupRoute.Use(middleware.AdminAuth())
		{
			prefillGroupRoute.GET("/", controller.GetPrefillGroups)
			prefillGroupRoute.POST("/", controller.CreatePrefillGroup)
			prefillGroupRoute.PUT("/", controller.UpdatePrefillGroup)
			prefillGroupRoute.DELETE("/:id", controller.DeletePrefillGroup)
		}

		mjRoute := apiRouter.Group("/mj")
		// 绘图日志本期不对子账户开放（D10）：midjourneys 无 token_id 维度，无法按绑定集合过滤。
		mjRoute.GET("/self", middleware.UserAuth(), middleware.SubAccountForbidden(), controller.GetUserMidjourney)
		mjRoute.GET("/", middleware.AdminAuth(), controller.GetAllMidjourney)

		taskRoute := apiRouter.Group("/task")
		{
			taskRoute.GET("/self", middleware.UserAuth(), controller.GetUserTask)
			taskRoute.GET("/self/:id/download", middleware.UserAuth(), controller.GetSelfTaskDownloadURL)
			taskRoute.POST("/self/:id/share", middleware.UserAuth(), controller.CreateTaskShareLink)
			taskRoute.GET("/", middleware.AdminAuth(), controller.GetAllTask)
			taskRoute.GET("/:id/download", middleware.AdminAuth(), controller.GetTaskDownloadURL)
		}

		vendorRoute := apiRouter.Group("/vendors")
		vendorRoute.Use(middleware.AdminAuth())
		{
			vendorRoute.GET("/", controller.GetAllVendors)
			vendorRoute.GET("/search", controller.SearchVendors)
			vendorRoute.GET("/:id", controller.GetVendorMeta)
			vendorRoute.POST("/", controller.CreateVendorMeta)
			vendorRoute.PUT("/", controller.UpdateVendorMeta)
			vendorRoute.DELETE("/:id", controller.DeleteVendorMeta)
		}

		topupPackageRoute := apiRouter.Group("/topup_package")
		topupPackageRoute.Use(middleware.AdminAuth())
		{
			topupPackageRoute.GET("/", controller.GetAllTopupPackages)
			topupPackageRoute.POST("/", controller.CreateTopupPackage)
			topupPackageRoute.PUT("/", controller.UpdateTopupPackage)
			topupPackageRoute.DELETE("/:id", controller.DeleteTopupPackageHandler)
		}

		modelsRoute := apiRouter.Group("/models")
		modelsRoute.Use(middleware.AdminAuth())
		{
			modelsRoute.GET("/sync_upstream/preview", controller.SyncUpstreamPreview)
			modelsRoute.POST("/sync_upstream", controller.SyncUpstreamModels)
			modelsRoute.GET("/missing", controller.GetMissingModels)
			// 「命名体检」：列出仅大小写不同的模型名分组（各自独立计价，只配一边会静默
			// 落到默认倍率）。只读，不自动合并。
			modelsRoute.GET("/case_variants", controller.GetModelCaseVariants)
			modelsRoute.GET("/pricing", controller.GetAllPricing)
			modelsRoute.GET("/", controller.GetAllModelsMeta)
			modelsRoute.GET("/search", controller.SearchModelsMeta)
			modelsRoute.GET("/:id", controller.GetModelMeta)
			modelsRoute.POST("/", controller.CreateModelMeta)
			modelsRoute.PUT("/", controller.UpdateModelMeta)
			modelsRoute.DELETE("/:id", controller.DeleteModelMeta)
		}

		// 体验区管理页仅超管可见可配（前端 RootRoute）。控制器的键白名单保留
		// （见 controller/playground_admin.go）：它限的不是权限，而是这一页的越界写入。
		playgroundAdminRoute := apiRouter.Group("/playground_admin")
		playgroundAdminRoute.Use(middleware.RootAuth())
		{
			playgroundAdminRoute.GET("/options", controller.GetPlaygroundAdminOptions)
			playgroundAdminRoute.PUT("/option", controller.UpdatePlaygroundAdminOption)
			// 只读：哪些模型当前有可用渠道。分类页据此把失效配置折叠起来。
			playgroundAdminRoute.GET("/model_availability", controller.GetPlaygroundAdminModelAvailability)
		}

		// Deployments (model deployment management)
		deploymentsRoute := apiRouter.Group("/deployments")
		deploymentsRoute.Use(middleware.AdminAuth())
		{
			deploymentsRoute.GET("/settings", controller.GetModelDeploymentSettings)
			deploymentsRoute.POST("/settings/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/", controller.GetAllDeployments)
			deploymentsRoute.GET("/search", controller.SearchDeployments)
			deploymentsRoute.POST("/test-connection", controller.TestIoNetConnection)
			deploymentsRoute.GET("/hardware-types", controller.GetHardwareTypes)
			deploymentsRoute.GET("/locations", controller.GetLocations)
			deploymentsRoute.GET("/available-replicas", controller.GetAvailableReplicas)
			deploymentsRoute.POST("/price-estimation", controller.GetPriceEstimation)
			deploymentsRoute.GET("/check-name", controller.CheckClusterNameAvailability)
			deploymentsRoute.POST("/", controller.CreateDeployment)

			deploymentsRoute.GET("/:id", controller.GetDeployment)
			deploymentsRoute.GET("/:id/logs", controller.GetDeploymentLogs)
			deploymentsRoute.GET("/:id/containers", controller.ListDeploymentContainers)
			deploymentsRoute.GET("/:id/containers/:container_id", controller.GetContainerDetails)
			deploymentsRoute.PUT("/:id", controller.UpdateDeployment)
			deploymentsRoute.PUT("/:id/name", controller.UpdateDeploymentName)
			deploymentsRoute.POST("/:id/extend", controller.ExtendDeployment)
			deploymentsRoute.DELETE("/:id", controller.DeleteDeployment)
		}
	}
}
