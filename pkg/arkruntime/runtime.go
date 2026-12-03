package arkruntime

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
)

const ArkDefaultCacheTTLSeconds = 259200.0

func NormalizeArkServiceTier(tier string) string {
	tier = strings.ToLower(strings.TrimSpace(tier))
	if tier == "" || tier == "auto" {
		return "default"
	}
	return tier
}

func rawJSONString(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := common.Unmarshal(raw, &s); err == nil {
		return s
	}
	return strings.Trim(string(raw), `"`)
}

func rawJSONFloat(raw json.RawMessage) float64 {
	if len(raw) == 0 {
		return 0
	}
	var f float64
	if err := common.Unmarshal(raw, &f); err == nil {
		return f
	}
	var s string
	if err := common.Unmarshal(raw, &s); err == nil {
		var v float64
		if err := common.UnmarshalJsonStr(strings.TrimSpace(s), &v); err == nil {
			return v
		}
	}
	return 0
}

func ArkServiceTierFromRequest(request any) string {
	switch req := request.(type) {
	case *dto.GeneralOpenAIRequest:
		return NormalizeArkServiceTier(rawJSONString(req.ServiceTier))
	case dto.GeneralOpenAIRequest:
		return NormalizeArkServiceTier(rawJSONString(req.ServiceTier))
	case *dto.OpenAIResponsesRequest:
		return NormalizeArkServiceTier(req.ServiceTier)
	case dto.OpenAIResponsesRequest:
		return NormalizeArkServiceTier(req.ServiceTier)
	default:
		return "default"
	}
}

type ArkCachingRequestInfo struct {
	Enabled  bool
	ExpireAt float64
}

func ArkCachingFromRequest(request any) ArkCachingRequestInfo {
	var rawCaching, rawExpire json.RawMessage
	switch req := request.(type) {
	case *dto.OpenAIResponsesRequest:
		rawCaching, rawExpire = req.Caching, req.ExpireAt
	case dto.OpenAIResponsesRequest:
		rawCaching, rawExpire = req.Caching, req.ExpireAt
	default:
		return ArkCachingRequestInfo{}
	}
	var caching struct {
		Type string `json:"type"`
	}
	if len(rawCaching) > 0 {
		_ = common.Unmarshal(rawCaching, &caching)
	}
	expireAt := rawJSONFloat(rawExpire)
	return ArkCachingRequestInfo{
		Enabled:  strings.EqualFold(strings.TrimSpace(caching.Type), "enabled"),
		ExpireAt: expireAt,
	}
}

// ArkCacheStorageTokenHours computes explicit-cache storage token·hours.
// N currently uses input-cached+output per the Ark billing-document interpretation;
// the exact upstream N definition still needs invoice calibration, so keep the
// formula centralized here rather than scattered through pre-consume/settlement.
func ArkCacheStorageTokenHours(inputTokens, cachedTokens, outputTokens int, createdAt, expireAt float64) float64 {
	n := inputTokens - cachedTokens + outputTokens
	if n < 0 {
		n = 0
	}
	if expireAt <= 0 || createdAt <= 0 {
		return 0
	}
	hours := math.Floor(expireAt/3600) - math.Floor(createdAt/3600) + 1
	if hours < 1 {
		hours = 1
	}
	return float64(n) * hours
}

func ArkEstimateCacheStorageTokenHours(promptTokens int, expireAt float64, now time.Time) float64 {
	if expireAt <= 0 {
		expireAt = float64(now.Unix()) + ArkDefaultCacheTTLSeconds
	}
	return ArkCacheStorageTokenHours(promptTokens, 0, 0, float64(now.Unix()), expireAt)
}
