package controller

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestFreezeArkVideoWebSearchPrice(t *testing.T) {
	info := &relaycommon.RelayInfo{
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeVolcEngine},
		OriginModelName: "doubao-seedance-2-5-260628",
		TaskRelayInfo:   &relaycommon.TaskRelayInfo{},
	}
	price := freezeArkVideoWebSearchPrice(info)
	require.NotNil(t, price)
	require.InDelta(t, 20.0, *price, 1e-9)

	info.ChannelMeta.ChannelType = constant.ChannelTypeOpenAI
	require.Nil(t, freezeArkVideoWebSearchPrice(info))
	info.ChannelMeta.ChannelType = constant.ChannelTypeDoubaoVideo
	price = freezeArkVideoWebSearchPrice(info)
	require.NotNil(t, price)
	require.InDelta(t, 20.0, *price, 1e-9)
	info.OriginModelName = "seedance-alias"
	price = freezeArkVideoWebSearchPrice(info)
	require.NotNil(t, price)
	require.InDelta(t, 20.0, *price, 1e-9)
}
