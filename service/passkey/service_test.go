package passkey

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func TestBuildWebAuthnFollowsCurrentServerAddress(t *testing.T) {
	rawSettings := config.GlobalConfig.Get("passkey")
	require.NotNil(t, rawSettings)
	previousSettings, err := config.ConfigToMap(rawSettings)
	require.NoError(t, err)

	common.OptionMapRWMutex.Lock()
	previousServerAddress := system_setting.ServerAddress
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		system_setting.ServerAddress = previousServerAddress
		require.NoError(t, config.UpdateConfigFromMap(rawSettings, previousSettings))
	})

	applySettings := func(serverAddress string, values map[string]string) {
		t.Helper()
		common.OptionMapRWMutex.Lock()
		defer common.OptionMapRWMutex.Unlock()
		system_setting.ServerAddress = serverAddress
		require.NoError(t, config.UpdateConfigFromMap(rawSettings, values))
	}

	applySettings("https://old.example.com", map[string]string{
		"enabled":               "true",
		"rp_id":                 "",
		"origins":               "",
		"allow_insecure_origin": "false",
		"user_verification":     "preferred",
	})
	request := httptest.NewRequest(http.MethodGet, "https://request.example.com/", nil)

	first, err := BuildWebAuthn(request)
	require.NoError(t, err)
	require.Equal(t, "old.example.com", first.Config.RPID)
	require.Equal(t, []string{"https://old.example.com"}, first.Config.RPOrigins)

	applySettings("https://new.example.com", nil)
	second, err := BuildWebAuthn(request)
	require.NoError(t, err)
	require.Equal(t, "new.example.com", second.Config.RPID)
	require.Equal(t, []string{"https://new.example.com"}, second.Config.RPOrigins)

	applySettings("https://new.example.com", map[string]string{
		"rp_id":   "login.example.com",
		"origins": "https://login.example.com",
	})
	explicit, err := BuildWebAuthn(request)
	require.NoError(t, err)
	require.Equal(t, "login.example.com", explicit.Config.RPID)
	require.Equal(t, []string{"https://login.example.com"}, explicit.Config.RPOrigins)
}
