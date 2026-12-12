package arkasset

import (
	"crypto/hmac"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 入站 HMAC-SHA256 校验：本站作为「方舟兼容素材服务」对外提供 Action 接口时，
// 用户拿自己的 AK/SK 按火山官方规则签名打过来，这里按同一份算法重建 canonical
// request 验证。算法与 sign.go 共用，差异只在「 SignedHeaders 以来访者声明的为准」。

// HmacAuthorization 解析后的 Authorization 头。
type HmacAuthorization struct {
	AccessKey       string
	CredentialScope string // date/region/service/request
	SignedHeaders   []string
	Signature       string
}

var (
	ErrAuthFormat      = errors.New("authorization format invalid")
	ErrSignedHeaders   = errors.New("signed headers missing required entries")
	ErrPayloadMismatch = errors.New("x-content-sha256 mismatch")
	ErrTimestampSkew   = errors.New("x-date timestamp skew too large")
	ErrCredentialScope = errors.New("credential scope invalid")
	ErrSignature       = errors.New("signature mismatch")
)

// ParseHmacAuthorization 解析
// `HMAC-SHA256 Credential=AK/date/region/service/request, SignedHeaders=a;b, Signature=hex`。
func ParseHmacAuthorization(header string) (*HmacAuthorization, error) {
	header = strings.TrimSpace(header)
	if !strings.HasPrefix(header, "HMAC-SHA256 ") {
		return nil, ErrAuthFormat
	}
	rest := strings.TrimPrefix(header, "HMAC-SHA256 ")
	out := &HmacAuthorization{}
	for _, part := range strings.Split(rest, ",") {
		part = strings.TrimSpace(part)
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, ErrAuthFormat
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "Credential":
			ak, scope, ok := strings.Cut(v, "/")
			if !ok || ak == "" || scope == "" {
				return nil, ErrAuthFormat
			}
			out.AccessKey = ak
			out.CredentialScope = scope
		case "SignedHeaders":
			out.SignedHeaders = strings.Split(v, ";")
		case "Signature":
			out.Signature = v
		}
	}
	if out.AccessKey == "" || out.CredentialScope == "" || len(out.SignedHeaders) == 0 || out.Signature == "" {
		return nil, ErrAuthFormat
	}
	return out, nil
}

// canonicalHeaderValue 取签名头值。host 优先取 Host 头，缺省用 req.URL.Host / req.Host
// （客户端签的是它以为的 host；网关可能有反向代理改写，取请求原始 Host 头与签名方一致）。
func canonicalHeaderValue(req *http.Request, name string) string {
	if name == "host" {
		if v := req.Header.Get("Host"); v != "" {
			return strings.TrimSpace(v)
		}
		if req.Host != "" {
			return req.Host
		}
		return req.URL.Host
	}
	return strings.TrimSpace(req.Header.Get(name))
}

// VerifyRequest 按火山 V4 规则校验 req 的签名。secretKey 为 AK 对应的 SK。
// clockSkew 为允许的最大时钟偏差。不校验重放（那是调用方的事）。
func VerifyRequest(req *http.Request, body []byte, auth *HmacAuthorization, secretKey string, now time.Time, clockSkew time.Duration) error {
	// SignedHeaders 至少含 host、x-date、x-content-sha256。
	required := map[string]bool{"host": false, "x-date": false, "x-content-sha256": false}
	for _, h := range auth.SignedHeaders {
		if _, ok := required[strings.ToLower(strings.TrimSpace(h))]; ok {
			required[strings.ToLower(strings.TrimSpace(h))] = true
		}
	}
	for _, ok := range required {
		if !ok {
			return ErrSignedHeaders
		}
	}

	xDate := req.Header.Get("X-Date")
	if xDate == "" {
		return ErrTimestampSkew
	}
	ts, err := time.Parse("20060102T150405Z", xDate)
	if err != nil {
		return ErrTimestampSkew
	}
	if diff := now.Sub(ts); diff > clockSkew || diff < -clockSkew {
		return ErrTimestampSkew
	}

	payloadHash := req.Header.Get("X-Content-Sha256")
	if payloadHash == "" || payloadHash != Sha256Hex(body) {
		return ErrPayloadMismatch
	}

	// credential scope: date/region/service/request 固定，日期与 X-Date 一致。
	scopeParts := strings.Split(auth.CredentialScope, "/")
	if len(scopeParts) != 4 ||
		scopeParts[1] != SignRegion || scopeParts[2] != SignService || scopeParts[3] != "request" ||
		scopeParts[0] != xDate[:8] {
		return ErrCredentialScope
	}

	// 按客户端声明的 SignedHeaders 顺序重建 canonical headers。
	var canonicalHeaders strings.Builder
	signedList := make([]string, 0, len(auth.SignedHeaders))
	for _, h := range auth.SignedHeaders {
		name := strings.ToLower(strings.TrimSpace(h))
		if name == "" {
			return ErrSignedHeaders
		}
		canonicalHeaders.WriteString(name)
		canonicalHeaders.WriteString(":")
		canonicalHeaders.WriteString(canonicalHeaderValue(req, name))
		canonicalHeaders.WriteString("\n")
		signedList = append(signedList, name)
	}

	// query 用 URL.Query()——gin/net-http 已解码，重新编码时空格为 %20（见 CanonicalQueryString）。
	var q url.Values = req.URL.Query()
	canonical := CanonicalRequest(req.Method, req.URL.EscapedPath(),
		CanonicalQueryString(q), canonicalHeaders.String(), strings.Join(signedList, ";"), payloadHash)

	expected := Signature(secretKey, xDate, auth.CredentialScope, canonical)
	if expected == "" {
		return ErrCredentialScope
	}
	sigBytes, err := hex.DecodeString(auth.Signature)
	if err != nil {
		return ErrSignature
	}
	expBytes, err := hex.DecodeString(expected)
	if err != nil {
		return ErrSignature
	}
	if subtle.ConstantTimeCompare(sigBytes, expBytes) != 1 || !hmac.Equal(sigBytes, expBytes) {
		return ErrSignature
	}
	return nil
}

// VerifyError 包装校验失败原因，供调用方映射到固定错误码。
func VerifyError(err error) error {
	return fmt.Errorf("ark asset sign verify: %w", err)
}
