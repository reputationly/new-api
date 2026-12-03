package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestPerImageSettlementAppliesGroupRatio(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	info := &relaycommon.RelayInfo{
		OriginModelName: "doubao-seedream-test",
		PriceData: types.PriceData{
			UsePrice:   true,
			ModelPrice: 0.41,
			GroupRatioInfo: types.GroupRatioInfo{
				GroupRatio: 0.5,
			},
		},
		ImagePerImageBilling: &relaycommon.ImagePerImageBilling{},
	}
	summary := calculateTextQuotaSummary(ctx, info, &dto.Usage{})
	require.Equal(t, int(0.41*1e9*0.5), summary.Quota)
}
