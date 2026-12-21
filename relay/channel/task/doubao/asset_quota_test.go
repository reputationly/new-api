package doubao

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/service/arkassetlib"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
	"github.com/stretchr/testify/require"
)

func TestArkAssetsExcludesPreexistingAssetRefsFromEviction(t *testing.T) {
	settings := system_setting.GetArkAssetLibrarySettings()
	snap := *settings
	settings.SmartIngestEnabled = false
	t.Cleanup(func() { *settings = snap })

	stubAssets(t, nil)
	orig := prepareAutoIngestCapacity
	t.Cleanup(func() { prepareAutoIngestCapacity = orig })

	var exclude map[string]bool
	var need int
	prepareAutoIngestCapacity = func(_ context.Context, _ arkasset.AssetAPI, _ string, _ int, n int, ex map[string]bool) (int, int) {
		need = n
		exclude = map[string]bool{}
		for id, ok := range ex {
			exclude[id] = ok
		}
		return n, 0
	}

	// 原请求里既有客户端直接写的 asset:// 图片，也有音频引用；都必须进入淘汰排除集。
	raw := strings.Replace(referenceRequest, "https://x/voice.mp3", "asset://asset-already-audio", 1)
	_, err := buildWithAssets(t, raw, dto.ChannelOtherSettings{ArkAssetEnabled: true})
	require.NoError(t, err)
	require.Equal(t, 2, need, "只有两条 http URL 会进入入库候选")
	require.True(t, exclude["asset-already"], "客户端直接传的 asset:// 图片不能被淘汰")
	require.True(t, exclude["asset-already-audio"], "客户端直接传的 asset:// 音频不能被淘汰")
}

func stubTwoSmartDecisions(t *testing.T, imageReason, videoReason string) {
	t.Helper()
	origImage, origVideo := planSmartIngest, planSmartIngestVideos
	t.Cleanup(func() {
		planSmartIngest, planSmartIngestVideos = origImage, origVideo
	})
	planSmartIngest = func(_ context.Context, _ int, _ string, inputs []arkassetlib.PlanInput) []arkassetlib.IngestDecision {
		require.Len(t, inputs, 1)
		return []arkassetlib.IngestDecision{{
			URL: inputs[0].URL, Type: arkasset.AssetTypeImage,
			Action: arkassetlib.IngestActionIngest, Reason: imageReason,
		}}
	}
	planSmartIngestVideos = func(_ context.Context, _ int, _ string, _ []string) []arkassetlib.IngestDecision {
		return []arkassetlib.IngestDecision{{
			URL: "https://x/ref.mp4", Type: arkasset.AssetTypeVideo,
			Action: arkassetlib.IngestActionIngest, Reason: videoReason,
		}}
	}
}

func TestArkAssetsQuotaPrioritizesFaceAndSkipsOptional(t *testing.T) {
	call := stubAssets(t, nil)
	stubTwoSmartDecisions(t, "detect-face", "detect-error-ingest")
	orig := prepareAutoIngestCapacity
	t.Cleanup(func() { prepareAutoIngestCapacity = orig })
	prepareAutoIngestCapacity = func(_ context.Context, _ arkasset.AssetAPI, _ string, _ int, _ int, _ map[string]bool) (int, int) {
		return 1, 0 // 只能容纳一张：应当留给人脸必需项
	}

	p, err := buildWithAssets(t, referenceRequest, dto.ChannelOtherSettings{ArkAssetEnabled: true})
	require.NoError(t, err)
	require.Len(t, call.items, 1)
	require.Equal(t, "https://x/face.jpg", call.items[0].URL, "人脸必需项必须优先于识别失败项")
	byRole := contentByRole(p.Content)
	require.Equal(t, "https://x/ref.mp4", byRole["reference_video"][0].VideoURL.URL,
		"放不下的识别失败项应保持原 URL 透传")
}

func TestArkAssetsFaceQuotaExhaustedReturnsClearError(t *testing.T) {
	stubAssets(t, nil)
	stubTwoSmartDecisions(t, "detect-face", "detect-error-ingest")
	orig := prepareAutoIngestCapacity
	t.Cleanup(func() { prepareAutoIngestCapacity = orig })
	prepareAutoIngestCapacity = func(_ context.Context, _ arkasset.AssetAPI, _ string, _ int, _ int, _ map[string]bool) (int, int) {
		return 0, 0
	}

	_, err := buildWithAssets(t, referenceRequest, dto.ChannelOtherSettings{ArkAssetEnabled: true})
	require.Error(t, err)
	var apiErr *types.NewAPIError
	require.True(t, errors.As(err, &apiErr))
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	require.Contains(t, apiErr.Error(), "素材库配额已满")
}

func TestPrivacyRetryQuotaExhaustedReturns403AndDoesNotRetryUpstream(t *testing.T) {
	up := newPrivacyUpstream(t, 400, privacyRejectBody)
	a, c, info, _ := setupPrivacyTest(t, up.server.URL)
	reader, err := a.BuildRequestBody(c, info)
	require.NoError(t, err)
	payload, err := io.ReadAll(reader)
	require.NoError(t, err)
	a.arkPrivacy = &arkPrivacyRetry{
		body:      mustParsePayload(t, payload),
		scope:     "s",
		owner:     "1",
		groupName: "g",
		passthrough: []arkassetlib.IngestDecision{
			{URL: "https://x/face.jpg", Action: arkassetlib.IngestActionPassthrough, ContentHex: "deadbeef"},
		},
	}
	orig := prepareAutoIngestCapacity
	t.Cleanup(func() { prepareAutoIngestCapacity = orig })
	prepareAutoIngestCapacity = func(_ context.Context, _ arkasset.AssetAPI, _ string, _ int, _ int, _ map[string]bool) (int, int) {
		return 0, 0
	}
	withPrivacyRetry(t, true)

	_, err = a.DoRequest(c, info, bytes.NewReader(payload))
	require.Error(t, err)
	var apiErr *types.NewAPIError
	require.True(t, errors.As(err, &apiErr))
	require.Equal(t, http.StatusForbidden, apiErr.StatusCode)
	require.Equal(t, types.ErrorCode("ark_asset_quota_exceeded"), apiErr.GetErrorCode())
	require.True(t, types.IsSkipRetryError(apiErr))
	require.Equal(t, int32(1), up.calls.Load(), "配额不足不能再发第二次上游请求")
}
