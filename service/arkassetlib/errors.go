package arkassetlib

import (
	"errors"
	"net/http"
	"strings"
)

// 固定错误码（火山信封 Error.Code）。HTTP 状态在 Action 层映射。
const (
	CodeMissingAuthentication   = "MissingAuthentication"
	CodeInvalidAccessKey        = "InvalidAccessKey"
	CodeSignatureDoesNotMatch   = "SignatureDoesNotMatch"
	CodeInvalidTimestamp        = "InvalidTimestamp"
	CodeInvalidSignatureReplay  = "InvalidSignature.Replay"
	CodeInvalidToken            = "InvalidToken"
	CodeCertificationRequired   = "AccessDenied.CertificationRequired"
	CodeAccessDeniedFrozen      = "AccessDenied.Frozen"
	CodeAccessDeniedReadOnly    = "AccessDenied.ReadOnly"
	CodeAccessDeniedGroup       = "AccessDenied.Group"
	CodeQuotaExceededAssetGroup = "QuotaExceeded.AssetGroup"
	CodeQuotaExceededAsset      = "QuotaExceeded.Asset"
	CodeQuotaExceededLiveness   = "QuotaExceeded.Liveness"
	CodeQuotaExceededPlatform   = "QuotaExceeded.Platform"
	CodeQuotaExceededCredential = "QuotaExceeded.Credential"
	CodeInsufficientBalance     = "InsufficientBalance"
	CodeServiceDisabled         = "ServiceUnavailable.Disabled"
	CodeHostingNotConfigured    = "ServiceUnavailable.HostingNotConfigured"
	CodeLivenessDisabled        = "ServiceUnavailable.LivenessDisabled"
	CodeNotFoundAssetGroup      = "NotFound.AssetGroup"
	CodeNotFoundAsset           = "NotFound.Asset"
	CodeNotFoundSession         = "NotFound.Session"
	CodeConflictAssetGroup      = "ResourceConflict.AssetGroup"
	CodeRequestLimitExceeded    = "RequestLimitExceeded"
	CodeMissingParameter        = "MissingParameter"
	CodeInvalidParameterPrefix  = "InvalidParameter"
	CodeInternalServiceError    = "InternalServiceError"
)

// ActionError 带固定错误码与 HTTP 状态的业务错误，Action 层原样透传到火山信封。
type ActionError struct {
	Code    string `json:"Code"`
	Message string `json:"Message"`
	Status  int    `json:"-"`
}

func (e *ActionError) Error() string {
	return e.Code + ": " + e.Message
}

func NewActionError(code, message string, status int) *ActionError {
	return &ActionError{Code: code, Message: message, Status: status}
}

// isNotFoundCode 上游错误码的 NotFound 类统一判定：官方是 "NotFound.Xxx" 前缀，
// 界云等兼容网关用 "ResourceNotFound"——一律按包含 "NotFound" 处理。
func isNotFoundCode(code string) bool {
	return strings.Contains(code, "NotFound")
}

// IsNotFoundErr 上游调用错误是否为「资源不存在」：错误码含 NotFound，或 HTTP 404
// （界云对不存在的资源返回 404 + ResourceNotFound，两者都算）。
func IsNotFoundErr(err error) bool {
	apiErr, ok := asAPIError(err)
	if !ok {
		return false
	}
	return apiErr.HTTPStatus == http.StatusNotFound || isNotFoundCode(apiErr.Code)
}

// actionErrNotFound Action 层错误（已翻译上游错误码/状态）的 NotFound 判定。
func actionErrNotFound(ae *ActionError) bool {
	if ae == nil {
		return false
	}
	return ae.Status == http.StatusNotFound || isNotFoundCode(ae.Code)
}

func errHostingNotConfigured() error {
	return errors.New("hosting not configured")
}

func errScopeNotFound() error {
	return errors.New("scope not found")
}

func errInvalidUser() error {
	return errors.New("invalid user id")
}

// sanitizeUpstreamMessage 上游业务错误对客户端的脱敏文案：保留火山风格 Code，
// Message 按 Code 前缀映射成中文通用文案，不带厂商名与内部细节。
func sanitizeUpstreamMessage(code string) string {
	switch {
	case strings.HasPrefix(code, "InvalidParameter"):
		return "参数错误（" + code + "）"
	case strings.Contains(code, "NotFound"):
		return "资源不存在"
	case strings.Contains(code, "Quota") || strings.Contains(code, "Limit"):
		return "上游限额或限流"
	default:
		return "素材服务返回错误（" + code + "）"
	}
}
