package common

import (
	"testing"

	"github.com/QuantumNous/new-api/constant"

	"github.com/stretchr/testify/require"
)

// magi-2 走任务子系统，必须被判成视频端点；判成文本端点会让它从视频体验区消失，
// 也会在模型定价页给出错误的「场景计费」提示。
func TestMagiVideoChannelEndpointTypes(t *testing.T) {
	got := GetEndpointTypesByChannelType(constant.ChannelTypeMagiVideo, "magi-2")
	require.Equal(t, []constant.EndpointType{constant.EndpointTypeOpenAIVideo}, got)
}
