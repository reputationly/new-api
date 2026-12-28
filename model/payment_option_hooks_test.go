package model

import (
	"strconv"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/stretchr/testify/require"
)

type paymentSettingHookCase struct {
	key     string
	family  string
	get     func() string
	set     func(string)
	boolean bool
}

func TestPaymentClientResetHooksOnlyFireOnActualChanges(t *testing.T) {
	previousAlipayHook, previousWxpayHook := AlipayClientResetHook, WxpayClientResetHook
	t.Cleanup(func() {
		AlipayClientResetHook = previousAlipayHook
		WxpayClientResetHook = previousWxpayHook
	})
	withOptionMap(t)

	cases := []paymentSettingHookCase{
		{key: "AlipayAppId", family: "alipay", get: func() string { return setting.AlipayAppId }, set: func(v string) { setting.AlipayAppId = v }},
		{key: "AlipayPrivateKey", family: "alipay", get: func() string { return setting.AlipayPrivateKey }, set: func(v string) { setting.AlipayPrivateKey = v }},
		{key: "AlipayPublicKey", family: "alipay", get: func() string { return setting.AlipayPublicKey }, set: func(v string) { setting.AlipayPublicKey = v }},
		{key: "AlipaySandbox", family: "alipay", boolean: true, get: func() string { return strconv.FormatBool(setting.AlipaySandbox) }, set: func(v string) {
			parsed, _ := strconv.ParseBool(v)
			setting.AlipaySandbox = parsed
		}},
		{key: "WxpayAppId", family: "wxpay", get: func() string { return setting.WxpayAppId }, set: func(v string) { setting.WxpayAppId = v }},
		{key: "WxpayMchId", family: "wxpay", get: func() string { return setting.WxpayMchId }, set: func(v string) { setting.WxpayMchId = v }},
		{key: "WxpayPrivateKey", family: "wxpay", get: func() string { return setting.WxpayPrivateKey }, set: func(v string) { setting.WxpayPrivateKey = v }},
		{key: "WxpayApiV3Key", family: "wxpay", get: func() string { return setting.WxpayApiV3Key }, set: func(v string) { setting.WxpayApiV3Key = v }},
		{key: "WxpayCertSerial", family: "wxpay", get: func() string { return setting.WxpayCertSerial }, set: func(v string) { setting.WxpayCertSerial = v }},
		{key: "WxpayPublicKey", family: "wxpay", get: func() string { return setting.WxpayPublicKey }, set: func(v string) { setting.WxpayPublicKey = v }},
		{key: "WxpayPublicKeyId", family: "wxpay", get: func() string { return setting.WxpayPublicKeyId }, set: func(v string) { setting.WxpayPublicKeyId = v }},
	}

	for _, tc := range cases {
		t.Run(tc.key, func(t *testing.T) {
			original := tc.get()
			t.Cleanup(func() {
				common.OptionMapRWMutex.Lock()
				tc.set(original)
				common.OptionMapRWMutex.Unlock()
			})

			alipayCalls, wxpayCalls := 0, 0
			AlipayClientResetHook = func() { alipayCalls++ }
			WxpayClientResetHook = func() { wxpayCalls++ }

			require.NoError(t, updateOptionMap(tc.key, original))
			require.Zero(t, alipayCalls, "值未变的重放不得重置支付宝客户端")
			require.Zero(t, wxpayCalls, "值未变的重放不得重置微信支付客户端")

			changed := original + "-changed"
			if tc.boolean {
				if original == "true" {
					changed = "false"
				} else {
					changed = "true"
				}
			}
			require.NoError(t, updateOptionMap(tc.key, changed))
			require.Equal(t, changed, tc.get())
			if tc.family == "alipay" {
				require.Equal(t, 1, alipayCalls)
				require.Zero(t, wxpayCalls)
			} else {
				require.Equal(t, 1, wxpayCalls)
				require.Zero(t, alipayCalls)
			}
		})
	}
}
