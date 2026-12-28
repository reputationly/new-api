package controller

import (
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting"
	"github.com/smartwalle/alipay/v3"
	"github.com/stretchr/testify/require"
)

func TestAlipayClientCachesPerConfigAndResets(t *testing.T) {
	previousBuilder := alipayClientBuilder
	previousConfig := currentAlipayClientConfig()
	t.Cleanup(func() {
		alipayClientBuilder = previousBuilder
		common.OptionMapRWMutex.Lock()
		setting.AlipayAppId = previousConfig.appId
		setting.AlipayPrivateKey = previousConfig.privateKey
		setting.AlipayPublicKey = previousConfig.publicKey
		setting.AlipaySandbox = previousConfig.sandbox
		common.OptionMapRWMutex.Unlock()
		ResetAlipayClient()
	})

	calls := 0
	alipayClientBuilder = func(alipayClientConfig) (*alipay.Client, error) {
		calls++
		return new(alipay.Client), nil
	}
	common.OptionMapRWMutex.Lock()
	setting.AlipayAppId = "app-a"
	setting.AlipayPrivateKey = "private-a"
	setting.AlipayPublicKey = "public-a"
	setting.AlipaySandbox = false
	common.OptionMapRWMutex.Unlock()
	ResetAlipayClient()

	first, err := getAlipayClient()
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, 1, calls)
	second, err := getAlipayClient()
	require.NoError(t, err)
	require.Same(t, first, second)
	require.Equal(t, 1, calls, "配置未变时必须复用客户端")

	common.OptionMapRWMutex.Lock()
	setting.AlipayAppId = "app-b"
	common.OptionMapRWMutex.Unlock()
	third, err := getAlipayClient()
	require.NoError(t, err)
	require.NotSame(t, first, third)
	require.Equal(t, 2, calls, "配置变化后必须重建客户端")

	ResetAlipayClient()
	_, err = getAlipayClient()
	require.NoError(t, err)
	require.Equal(t, 3, calls, "显式重置后即使配置未变也要重建")
}

func TestWxpayClientCachesPerConfigAndResets(t *testing.T) {
	previousBuilder := wxpayClientBuilder
	previousConfig := currentWxpayClientConfig()
	t.Cleanup(func() {
		wxpayClientBuilder = previousBuilder
		common.OptionMapRWMutex.Lock()
		setting.WxpayAppId = previousConfig.appId
		setting.WxpayMchId = previousConfig.mchId
		setting.WxpayPrivateKey = previousConfig.privateKey
		setting.WxpayCertSerial = previousConfig.certSerial
		setting.WxpayPublicKey = previousConfig.publicKey
		setting.WxpayPublicKeyId = previousConfig.publicKeyId
		setting.WxpayApiV3Key = previousConfig.apiV3Key
		common.OptionMapRWMutex.Unlock()
		ResetWxpayClient()
	})

	calls := 0
	wxpayClientBuilder = func(wxpayClientConfig) (*wxpayClients, error) {
		calls++
		return &wxpayClients{}, nil
	}
	common.OptionMapRWMutex.Lock()
	setting.WxpayAppId = "app-a"
	setting.WxpayMchId = "mch-a"
	setting.WxpayPrivateKey = "private-a"
	setting.WxpayCertSerial = "serial-a"
	setting.WxpayPublicKey = "public-a"
	setting.WxpayPublicKeyId = "public-id-a"
	setting.WxpayApiV3Key = "api-v3-a"
	common.OptionMapRWMutex.Unlock()
	ResetWxpayClient()

	first, err := getWxpayClient()
	require.NoError(t, err)
	require.NotNil(t, first)
	require.Equal(t, 1, calls)
	second, err := getWxpayClient()
	require.NoError(t, err)
	require.Same(t, first, second)
	require.Equal(t, 1, calls, "配置未变时必须复用客户端")

	common.OptionMapRWMutex.Lock()
	setting.WxpayAppId = "app-b"
	common.OptionMapRWMutex.Unlock()
	third, err := getWxpayClient()
	require.NoError(t, err)
	require.NotSame(t, first, third)
	require.Equal(t, 2, calls, "配置变化后必须重建客户端")

	ResetWxpayClient()
	_, err = getWxpayClient()
	require.NoError(t, err)
	require.Equal(t, 3, calls, "显式重置后即使配置未变也要重建")
}

func TestPaymentClientGettersConcurrentWithResetAndConfigChanges(t *testing.T) {
	previousAlipayBuilder, previousWxpayBuilder := alipayClientBuilder, wxpayClientBuilder
	previousAlipayConfig, previousWxpayConfig := currentAlipayClientConfig(), currentWxpayClientConfig()
	t.Cleanup(func() {
		alipayClientBuilder = previousAlipayBuilder
		wxpayClientBuilder = previousWxpayBuilder
		common.OptionMapRWMutex.Lock()
		setting.AlipayAppId = previousAlipayConfig.appId
		setting.AlipayPrivateKey = previousAlipayConfig.privateKey
		setting.AlipayPublicKey = previousAlipayConfig.publicKey
		setting.AlipaySandbox = previousAlipayConfig.sandbox
		setting.WxpayAppId = previousWxpayConfig.appId
		setting.WxpayMchId = previousWxpayConfig.mchId
		setting.WxpayPrivateKey = previousWxpayConfig.privateKey
		setting.WxpayCertSerial = previousWxpayConfig.certSerial
		setting.WxpayPublicKey = previousWxpayConfig.publicKey
		setting.WxpayPublicKeyId = previousWxpayConfig.publicKeyId
		setting.WxpayApiV3Key = previousWxpayConfig.apiV3Key
		common.OptionMapRWMutex.Unlock()
		ResetAlipayClient()
		ResetWxpayClient()
	})

	alipayClientBuilder = func(alipayClientConfig) (*alipay.Client, error) {
		return new(alipay.Client), nil
	}
	wxpayClientBuilder = func(wxpayClientConfig) (*wxpayClients, error) {
		return &wxpayClients{}, nil
	}

	const readers = 4
	const iterations = 150
	errCh := make(chan error, readers+1)
	var wg sync.WaitGroup
	for i := 0; i < readers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				if client, err := getAlipayClient(); err != nil || client == nil {
					errCh <- fmt.Errorf("alipay getter failed: client=%v err=%v", client, err)
					return
				}
				if clients, err := getWxpayClient(); err != nil || clients == nil {
					errCh <- fmt.Errorf("wxpay getter failed: clients=%v err=%v", clients, err)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < iterations; j++ {
			common.OptionMapRWMutex.Lock()
			setting.AlipayAppId = fmt.Sprintf("alipay-%d", j)
			setting.AlipayPrivateKey = fmt.Sprintf("alipay-key-%d", j)
			setting.WxpayApiV3Key = fmt.Sprintf("wxpay-key-%d", j)
			common.OptionMapRWMutex.Unlock()
			ResetAlipayClient()
			ResetWxpayClient()
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
