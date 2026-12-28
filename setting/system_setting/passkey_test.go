package system_setting

import (
	"fmt"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func withPasskeyTestSettings(t *testing.T, settings PasskeySettings, serverAddress string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	previousSettings := defaultPasskeySettings
	previousServerAddress := ServerAddress
	defaultPasskeySettings = settings
	ServerAddress = serverAddress
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defaultPasskeySettings = previousSettings
		ServerAddress = previousServerAddress
		common.OptionMapRWMutex.Unlock()
	})
}

func TestGetPasskeySettingsDerivesFromCurrentServerAddressWithoutWriteBack(t *testing.T) {
	withPasskeyTestSettings(
		t,
		PasskeySettings{Enabled: true, RPDisplayName: "Test", RPID: "", Origins: ""},
		"https://old.example.com",
	)

	first := GetPasskeySettings()
	require.Equal(t, "old.example.com", first.RPID)
	require.Equal(t, "https://old.example.com", first.Origins)

	common.OptionMapRWMutex.RLock()
	stored := defaultPasskeySettings
	common.OptionMapRWMutex.RUnlock()
	require.Empty(t, stored.RPID, "getter 不得把自动推导值写回全局配置")
	require.Empty(t, stored.Origins, "getter 不得把自动推导值写回全局配置")

	common.OptionMapRWMutex.Lock()
	ServerAddress = "https://new.example.com"
	common.OptionMapRWMutex.Unlock()

	second := GetPasskeySettings()
	require.Equal(t, "new.example.com", second.RPID)
	require.Equal(t, "https://new.example.com", second.Origins)
}

func TestGetPasskeySettingsExplicitValuesTakePriority(t *testing.T) {
	withPasskeyTestSettings(
		t,
		PasskeySettings{
			Enabled:       true,
			RPID:          "login.example.com",
			Origins:       "https://login.example.com",
			RPDisplayName: "Test",
		},
		"https://server.example.com",
	)

	settings := GetPasskeySettings()
	require.Equal(t, "login.example.com", settings.RPID)
	require.Equal(t, "https://login.example.com", settings.Origins)
}

func TestGetPasskeySettingsConcurrentWithServerAddressUpdates(t *testing.T) {
	withPasskeyTestSettings(
		t,
		PasskeySettings{Enabled: true, RPDisplayName: "Test"},
		"https://site-0.example.com",
	)

	const iterations = 200
	errCh := make(chan error, 5)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < iterations; j++ {
				settings := GetPasskeySettings()
				switch settings.RPID {
				case "site-0.example.com":
					if settings.Origins != "https://site-0.example.com" {
						errCh <- fmt.Errorf("inconsistent snapshot: rp_id=%q origins=%q", settings.RPID, settings.Origins)
						return
					}
				case "site-1.example.com":
					if settings.Origins != "https://site-1.example.com" {
						errCh <- fmt.Errorf("inconsistent snapshot: rp_id=%q origins=%q", settings.RPID, settings.Origins)
						return
					}
				default:
					errCh <- fmt.Errorf("unexpected snapshot: rp_id=%q origins=%q", settings.RPID, settings.Origins)
					return
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < iterations; j++ {
			address := "https://site-0.example.com"
			if j%2 == 1 {
				address = "https://site-1.example.com"
			}
			common.OptionMapRWMutex.Lock()
			defaultPasskeySettings.RPID = ""
			defaultPasskeySettings.Origins = ""
			ServerAddress = address
			common.OptionMapRWMutex.Unlock()
		}
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Error(err)
	}
}
