package volcengine

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	channelconstant "github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/config"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func withBillingExpr(t *testing.T, model, mode, expr string) {
	t.Helper()
	oldModes := billing_setting.GetBillingModeCopy()
	oldExprs := billing_setting.GetBillingExprCopy()
	apply := func(modes, exprs map[string]string) {
		modeJSON, _ := common.Marshal(modes)
		exprJSON, _ := common.Marshal(exprs)
		require.NoError(t, config.GlobalConfig.LoadFromDB(map[string]string{
			"billing_setting.billing_mode": string(modeJSON),
			"billing_setting.billing_expr": string(exprJSON),
		}))
	}
	modes := map[string]string{model: mode}
	exprs := map[string]string{model: expr}
	apply(modes, exprs)
	t.Cleanup(func() { apply(oldModes, oldExprs) })
}

func gateInfo(model string, allow bool) *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{
			ChannelType:          channelconstant.ChannelTypeVolcEngine,
			ChannelOtherSettings: dto.ChannelOtherSettings{AllowServiceTier: allow},
		},
		OriginModelName: model,
	}
}

func TestArkServiceTierGate(t *testing.T) {
	model := "gate-model"
	request := &dto.GeneralOpenAIRequest{ServiceTier: json.RawMessage(`"flex"`)}

	withBillingExpr(t, model, billing_setting.BillingModeTieredExpr, `v2:tier("base", p * 6)`)
	require.Error(t, rejectUnsupportedArkCapability(gateInfo(model, true), request), "expr without st must reject flex")
	require.NoError(t, rejectUnsupportedArkCapability(gateInfo(model, false), request), "disabled channel field is stripped later, no local 400")

	withBillingExpr(t, model, billing_setting.BillingModeTieredExpr, `v2:st == "flex" ? tier("flex", p * 3) : tier("default", p * 6)`)
	require.NoError(t, rejectUnsupportedArkCapability(gateInfo(model, true), request))
}

func TestArkCachingGate(t *testing.T) {
	model := "cache-gate-model"
	request := &dto.OpenAIResponsesRequest{Caching: json.RawMessage(`{"type":"enabled"}`)}

	withBillingExpr(t, model, billing_setting.BillingModeTieredExpr, `v2:tier("base", p * 6)`)
	require.Error(t, rejectUnsupportedArkCapability(gateInfo(model, true), request), "expr without cs must reject caching")

	withBillingExpr(t, model, billing_setting.BillingModeTieredExpr, `v2:tier("base", p * 6 + cs * 0.000001)`)
	require.NoError(t, rejectUnsupportedArkCapability(gateInfo(model, true), request))
}

func TestArkKnowledgeSearchRejected(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := gateInfo("m", true)
	request := dto.OpenAIResponsesRequest{Tools: json.RawMessage(`[{"type":"knowledge_search"}]`)}
	_, err := (&Adaptor{}).ConvertOpenAIResponsesRequest(c, info, request)
	require.Error(t, err)
	require.Contains(t, err.Error(), types.MsgModelCapabilityUnsupported)
	require.NotContains(t, err.Error(), "方舟")
}

func TestArkResponsesBetaHeaders(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "k"},
		RelayMode:   relayconstant.RelayModeResponses,
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{BuiltInTools: map[string]*relaycommon.BuildInToolInfo{
			"doubao_app":    {},
			"image_process": {},
			"mcp":           {},
		}},
	}
	header := http.Header{}
	require.NoError(t, (&Adaptor{}).SetupRequestHeader(c, &header, info))
	require.Equal(t, "true", header.Get("ark-beta-doubao-app"))
	require.Equal(t, "true", header.Get("ark-beta-image-process"))
	require.Equal(t, "true", header.Get("ark-beta-mcp"))
}

func TestVolcengineModelsURL(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelBaseUrl: "https://ark.example.com"},
		RelayMode:   relayconstant.RelayModeChatCompletions,
	}
	url, err := (&Adaptor{}).GetRequestURL(info)
	require.NoError(t, err)
	require.Equal(t, "https://ark.example.com/api/v3/chat/completions", url)
}
