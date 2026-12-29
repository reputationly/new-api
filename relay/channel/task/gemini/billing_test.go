package gemini

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/stretchr/testify/require"
)

func TestResolveVeoDurationFromMetadata(t *testing.T) {
	require.Equal(t, 4, ResolveVeoDuration(map[string]any{"durationSeconds": float64(4)}, 0, ""))
	require.Equal(t, 6, ResolveVeoDuration(map[string]any{"durationSeconds": float64(6)}, 0, ""))
	require.Equal(t, 8, ResolveVeoDuration(map[string]any{}, 0, ""))

	var metadata map[string]any
	require.NoError(t, common.Unmarshal([]byte(`{"durationSeconds":4}`), &metadata))
	require.Equal(t, 4, ResolveVeoDuration(metadata, 0, ""), "解析后的 durationSeconds:4 必须按 4 秒计费")
	require.NoError(t, common.Unmarshal([]byte(`{"durationSeconds":6}`), &metadata))
	require.Equal(t, 6, ResolveVeoDuration(metadata, 0, ""), "解析后的 durationSeconds:6 必须按 6 秒计费")
	require.NoError(t, common.Unmarshal([]byte(`{"durationSeconds":4.0}`), &metadata))
	require.Equal(t, 4, ResolveVeoDuration(metadata, 0, ""), "整数写成 4.0 仍按 4 秒计费")

	var req relaycommon.TaskSubmitReq
	require.NoError(t, common.Unmarshal([]byte(`{"prompt":"p","metadata":{"durationSeconds":4}}`), &req))
	require.Equal(t, 4, ResolveVeoDuration(req.Metadata, req.Duration, req.Seconds), "经过 TaskSubmitReq 解析后仍按 4 秒计费")
	require.NoError(t, common.Unmarshal([]byte(`{"prompt":"p","metadata":{"durationSeconds":4.0}}`), &req))
	require.Equal(t, 4, ResolveVeoDuration(req.Metadata, req.Duration, req.Seconds))
}
