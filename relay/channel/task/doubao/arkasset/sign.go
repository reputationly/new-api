package arkasset

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// 火山 OpenAPI 的 HMAC-SHA256 签名，参数固定为方舟素材库的 service=ark、region=cn-beijing。
// 规则逐字照方舟官方文档与界云「素材库认证与签名」的 Go 示例：签四个头
// content-type;host;x-content-sha256;x-date，query 按 key 排序、空格编码为 %20。
//
// 不复用 relay/channel/jimeng/sign.go：那份绑死了 gin.Context、"ak|sk" 渠道 key 格式
// 与即梦的 service=cv / region=cn-north-1。
//
// 签名与校验共用一份算法：CanonicalRequest / SigningKey / Signature 同时服务
// 出站签名（signRequest）与入站校验（verify.go），两边各写一份必然漂移。
const (
	SignRegion  = "cn-beijing"
	SignService = "ark"
)

const signedHeaders = "content-type;host;x-content-sha256;x-date"

// CanonicalQueryString 按 key 排序、同 key 的值再排序，空格编码为 %20。
func CanonicalQueryString(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		values := append([]string(nil), q[k]...)
		sort.Strings(values)
		for _, v := range values {
			parts = append(parts, queryEscape(k)+"="+queryEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func queryEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// Sha256Hex 小写 hex 的 SHA-256。
func Sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

// CanonicalRequest 拼火山 V4 的 canonical request：
//
//	method \n escapedPath \n canonicalQuery \n canonicalHeaders \n signedHeaders \n payloadHash
//
// canonicalHeaders 由调用方按 SignedHeaders 的顺序逐个给出（含末尾 \n）。
func CanonicalRequest(method, escapedPath, canonicalQuery, canonicalHeaders, signedHeaderList, payloadHash string) string {
	if escapedPath == "" {
		escapedPath = "/"
	}
	return strings.Join([]string{
		method, escapedPath, canonicalQuery, canonicalHeaders, signedHeaderList, payloadHash,
	}, "\n")
}

// SigningKey 派生 kSigning：HMAC 链 secretKey → date → region → service → "request"。
func SigningKey(secretKey, shortDate, region, service string) []byte {
	key := hmacSHA256([]byte(secretKey), shortDate)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "request")
	return key
}

// Signature 由 canonical request 算出最终签名 hex。
func Signature(secretKey, xDate, credentialScope, canonical string) string {
	parts := strings.Split(credentialScope, "/")
	if len(parts) != 4 {
		return ""
	}
	stringToSign := strings.Join([]string{
		"HMAC-SHA256", xDate, credentialScope, Sha256Hex([]byte(canonical)),
	}, "\n")
	return hex.EncodeToString(hmacSHA256(SigningKey(secretKey, parts[0], parts[1], parts[2]), stringToSign))
}

// signRequest 给 req 写上 X-Date / X-Content-Sha256 / Authorization。body 必须是随后
// 真正发送的那份字节——签名后再改 JSON 就对不上了。credential scope 解析失败时返回
// 错误而不是静默签一个空串（空签名出站必然 401 且排查困难）。
func signRequest(req *http.Request, body []byte, accessKey, secretKey string, now time.Time) error {
	xDate := now.UTC().Format("20060102T150405Z")
	shortDate := xDate[:8]
	payloadHash := Sha256Hex(body)
	contentType := req.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
		req.Header.Set("Content-Type", contentType)
	}

	canonicalHeaders := "content-type:" + contentType + "\n" +
		"host:" + req.URL.Host + "\n" +
		"x-content-sha256:" + payloadHash + "\n" +
		"x-date:" + xDate + "\n"
	canonicalRequest := CanonicalRequest(req.Method, req.URL.EscapedPath(),
		CanonicalQueryString(req.URL.Query()), canonicalHeaders, signedHeaders, payloadHash)

	credentialScope := fmt.Sprintf("%s/%s/%s/request", shortDate, SignRegion, SignService)
	signature := Signature(secretKey, xDate, credentialScope, canonicalRequest)
	if signature == "" {
		return fmt.Errorf("ark asset sign: invalid credential scope %q", credentialScope)
	}

	req.Header.Set("X-Date", xDate)
	req.Header.Set("X-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		accessKey, credentialScope, signedHeaders, signature))
	return nil
}
