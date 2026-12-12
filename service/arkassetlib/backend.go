// Package arkassetlib 素材库（火山方舟素材库，按用户隔离）的全部业务逻辑：
// 资格、配额、归属、计费、Action 处理、引用校验、后台任务、渠道 scope 计算与后端解析。
//
// 依赖方向：本包可以 import service / model / dto / setting / mediastore / arkasset，
// 但 service 包不得 import 本包（渠道过滤经 gin context 传 func 打破环路）。
package arkassetlib

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/relay/channel/task/doubao/arkasset"
	"github.com/QuantumNous/new-api/types"
)

// 火山官方的生成接口与素材 Action 不在同一个域名；兼容网关（界云等）两者同域。
const (
	officialArkHost       = "ark.cn-beijing.volces.com"
	officialAssetEndpoint = "https://ark.cn-beijing.volcengineapi.com"

	// 移动云 MoMA 的生成网关是 *.cmecloud.cn，素材资产库另在固定域名上（见 EcloudDefaultEndpoint）。
	ecloudHostSuffix = ".cmecloud.cn"
)

func assetEndpoint(settings dto.ChannelOtherSettings, baseURL string) string {
	if ep := strings.TrimSpace(settings.ArkAssetEndpoint); ep != "" {
		return strings.TrimRight(ep, "/")
	}
	if u, err := url.Parse(baseURL); err == nil && u.Host == officialArkHost {
		return officialAssetEndpoint
	}
	return strings.TrimRight(baseURL, "/")
}

// Backend 素材库协议 + 请求落点。协议决定用哪个客户端，地址决定打到哪个域名。
type Backend struct {
	Protocol string
	Endpoint string
}

// ResolveBackend 决定素材库协议与地址。
//
// 协议不由渠道类型唯一决定——同一个「Doubao 视频」渠道可以指向火山官方、界云这类方舟兼容
// 网关，也可以指向移动云 MoMA，三者的生成接口同构、素材接口却不同。所以：
//
//	显式指定 ark_asset_protocol 时为最高优先级（识别错了靠这个覆盖）；
//	否则按 API 地址的 host 识别，识别不出时按历史语义落到「方舟兼容网关」，与改动前一致。
func ResolveBackend(settings dto.ChannelOtherSettings, baseURL string) Backend {
	explicitEndpoint := strings.TrimSpace(settings.ArkAssetEndpoint)
	switch strings.TrimSpace(settings.ArkAssetProtocol) {
	case arkasset.ProtocolEcloud:
		// 刻意忽略 ArkAssetEndpoint：移动云素材库只在固定域名上，而这个字段是方舟/兼容网关的
		// 语义，从别的协议切过来时往往残留旧值，跟着它走会打到不认识移动云协议的地址上。
		return Backend{Protocol: arkasset.ProtocolEcloud, Endpoint: arkasset.EcloudDefaultEndpoint}
	case arkasset.ProtocolArk:
		return Backend{Protocol: arkasset.ProtocolArk, Endpoint: assetEndpoint(settings, baseURL)}
	}
	// 自动识别。显式填了素材库地址时保持存量语义：那是「方舟兼容网关」，地址以填写为准。
	if explicitEndpoint == "" {
		if u, err := url.Parse(baseURL); err == nil && strings.HasSuffix(u.Hostname(), ecloudHostSuffix) {
			return Backend{Protocol: arkasset.ProtocolEcloud, Endpoint: arkasset.EcloudDefaultEndpoint}
		}
	}
	return Backend{Protocol: arkasset.ProtocolArk, Endpoint: assetEndpoint(settings, baseURL)}
}

// 素材库鉴权方式（方舟协议）。
const (
	AuthAuto   = ""       // AK/SK 齐全则签名，否则 Bearer
	AuthBearer = "bearer" // 始终渠道 API Key（界云等兼容网关）
	AuthAKSK   = "aksk"   // 始终 AK/SK 签名（火山官方）
)

// EffectiveAuthMode 方舟协议下实际生效的鉴权方式（bearer / aksk）。
// 显式设置优先；自动时 AK/SK 齐全为 aksk，否则 bearer。移动云恒为 aksk（只支持签名）。
func EffectiveAuthMode(settings dto.ChannelOtherSettings) string {
	switch strings.TrimSpace(settings.ArkAssetAuth) {
	case AuthBearer:
		return AuthBearer
	case AuthAKSK:
		return AuthAKSK
	}
	if strings.TrimSpace(settings.ArkAssetAccessKey) != "" && strings.TrimSpace(settings.ArkAssetSecretKey) != "" {
		return AuthAKSK
	}
	return AuthBearer
}

// arkConfig 按生效的鉴权方式构造客户端配置：只放该方式用到的凭据——
// bearer 即使填了 AK/SK 也不签名（兼容网关的素材空间按 API Key 隔离，
// 签名建的素材对 Bearer 生成不可见）；scope 与鉴权身份因此天然一致。
func arkConfig(backend Backend, settings dto.ChannelOtherSettings, apiKey string) arkasset.Config {
	cfg := arkasset.Config{
		Endpoint:    backend.Endpoint,
		ProjectName: strings.TrimSpace(settings.ArkAssetProjectName),
	}
	if cfg.ProjectName == "" {
		cfg.ProjectName = "default"
	}
	if EffectiveAuthMode(settings) == AuthAKSK {
		cfg.AccessKey = strings.TrimSpace(settings.ArkAssetAccessKey)
		cfg.SecretKey = strings.TrimSpace(settings.ArkAssetSecretKey)
	} else {
		cfg.APIKey = apiKey
	}
	return cfg
}

// BuildAPI 按协议构造客户端，并给出素材 ID 的缓存隔离键。
func BuildAPI(backend Backend, settings dto.ChannelOtherSettings, apiKey string, httpClient *http.Client) (arkasset.AssetAPI, string, error) {
	accessKey := strings.TrimSpace(settings.ArkAssetAccessKey)
	secretKey := strings.TrimSpace(settings.ArkAssetSecretKey)

	if backend.Protocol == arkasset.ProtocolEcloud {
		// 移动云统一签名必须用 AccessKey/SecretKey，没有「回落到渠道 API Key」这一说。
		if accessKey == "" || secretKey == "" {
			return nil, "", types.NewErrorWithStatusCode(
				errors.New("移动云素材库需要 AccessKey / SecretKey（移动云统一签名鉴权），当前未配置"),
				types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		cfg := arkasset.EcloudConfig{Endpoint: backend.Endpoint, AccessKey: accessKey, SecretKey: secretKey}
		return arkasset.NewEcloudClient(cfg, httpClient), arkasset.EcloudScope(cfg), nil
	}

	mode := EffectiveAuthMode(settings)
	if mode == AuthAKSK && (accessKey == "" || secretKey == "") {
		return nil, "", types.NewErrorWithStatusCode(
			errors.New("素材库鉴权方式为 AK/SK 签名，但 AccessKey / SecretKey 未配置齐全"),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if mode == AuthBearer && strings.TrimSpace(apiKey) == "" {
		return nil, "", types.NewErrorWithStatusCode(
			errors.New("素材库鉴权方式为渠道 API Key（Bearer），但渠道 Key 为空"),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	cfg := arkConfig(backend, settings, apiKey)
	return arkasset.NewClient(cfg, httpClient), arkasset.Scope(cfg), nil
}

// AssetError 输入本身的问题（素材预处理失败、参数不合法）回 400 且不跨渠道重试——换个渠道
// 也是同一张图；协议选错属渠道配置问题，单独提示（不改 400，因为用户请求本身没问题）；其余
// （网络、超时、素材服务异常）按上游故障处理，允许重试其它渠道。
func AssetError(err error) error {
	var mismatch *arkasset.ProtocolMismatchError
	if errors.As(err, &mismatch) {
		return types.NewErrorWithStatusCode(err, types.ErrorCodeDoRequestFailed, http.StatusBadGateway)
	}
	var failed *arkasset.FailedError
	if errors.As(err, &failed) {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("参考素材入库失败（%s）：%s %s", failed.URL, failed.Code, failed.Message),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	var apiErr *arkasset.APIError
	if errors.As(err, &apiErr) && strings.HasPrefix(apiErr.Code, "InvalidParameter") {
		return types.NewErrorWithStatusCode(
			fmt.Errorf("参考素材入库失败：%s %s", apiErr.Code, apiErr.Message),
			types.ErrorCodeInvalidRequest, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	return types.NewErrorWithStatusCode(fmt.Errorf("参考素材入库失败：%w", err),
		types.ErrorCodeDoRequestFailed, http.StatusBadGateway)
}
