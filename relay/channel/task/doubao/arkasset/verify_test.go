package arkasset

import (
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

const (
	testAK  = "AKNAABCDEFGHIJKLMNOPQRST"
	testSK  = "testsecretkey0123456789abcdef0123456789"
	testNow = "2024-01-15 08:30:00"
)

func fixedNow(t *testing.T) time.Time {
	t.Helper()
	ts, err := time.Parse(time.RFC3339, "2024-01-15T08:30:00Z")
	if err != nil {
		t.Fatal(err)
	}
	return ts
}

func signedTestRequest(t *testing.T, body, query string) (*http.Request, []byte) {
	t.Helper()
	bodyBytes := []byte(body)
	req := httptest.NewRequest(http.MethodPost, "https://open.volcengineapi.com/?"+query, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	signRequest(req, bodyBytes, testAK, testSK, fixedNow(t))
	return req, bodyBytes
}

func verifySigned(t *testing.T, req *http.Request, body []byte) error {
	t.Helper()
	auth, err := ParseHmacAuthorization(req.Header.Get("Authorization"))
	if err != nil {
		t.Fatalf("parse authorization: %v", err)
	}
	return VerifyRequest(req, body, auth, testSK, fixedNow(t), 5*time.Minute)
}

// §15-1a：signRequest 签出的请求 verify 通过。
func TestVerifySignRoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		query string
	}{
		{"simple", `{"Name":"g1"}`, "Action=CreateAssetGroup&Version=2023-08-01"},
		{"unicode body", `{"Name":"素材组一","Description":"测试"}`, "Action=CreateAssetGroup&Version=2023-08-01"},
		{"empty body", "", "Action=ListAssets&Version=2023-08-01"},
		{"multi query", `{"x":1}`, "Action=GetAsset&Version=2023-08-01&Extra=a+b"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req, body := signedTestRequest(t, tc.body, tc.query)
			if err := verifySigned(t, req, body); err != nil {
				t.Fatalf("verify should pass: %v", err)
			}
		})
	}
}

// §15-1b：界云文档 Go 示例的签名流程作为夹具——按文档分步（canonical request →
// string to sign → signing key → signature）手工重放，与实现输出一致。
func TestVerifyDocumentedFlowFixture(t *testing.T) {
	now := fixedNow(t)
	xDate := now.UTC().Format("20060102T150405Z")
	shortDate := xDate[:8]
	body := []byte(`{"Name":"fixture"}`)
	payloadHash := Sha256Hex(body)

	// 文档步骤 1：canonical request。
	canonicalHeaders := "content-type:application/json\n" +
		"host:open.volcengineapi.com\n" +
		"x-content-sha256:" + payloadHash + "\n" +
		"x-date:" + xDate + "\n"
	canonical := CanonicalRequest(http.MethodPost, "/",
		CanonicalQueryString(url.Values{"Action": {"CreateAssetGroup"}, "Version": {"2023-08-01"}}),
		canonicalHeaders, signedHeaders, payloadHash)

	// 文档步骤 2/3/4：string to sign、kSigningKey 链、hex hmac。
	credentialScope := fmt.Sprintf("%s/%s/%s/request", shortDate, SignRegion, SignService)
	sig := Signature(testSK, xDate, credentialScope, canonical)
	if sig == "" {
		t.Fatal("signature empty")
	}
	// signing key 链必须是 4 层 HMAC 嵌套（文档示例）。
	kDate := hmacSHA256([]byte(testSK), shortDate)
	kRegion := hmacSHA256(kDate, SignRegion)
	kService := hmacSHA256(kRegion, SignService)
	kSigning := hmacSHA256(kService, "request")
	stringToSign := "HMAC-SHA256\n" + xDate + "\n" + credentialScope + "\n" + Sha256Hex([]byte(canonical))
	expected := hex.EncodeToString(hmacSHA256(kSigning, stringToSign))
	if sig != expected {
		t.Fatalf("documented flow signature mismatch: got %s want %s", sig, expected)
	}
	// 同一夹具验签通过。
	req := httptest.NewRequest(http.MethodPost, "https://open.volcengineapi.com/?Action=CreateAssetGroup&Version=2023-08-01", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	signRequest(req, body, testAK, testSK, now)
	if err := verifySigned(t, req, body); err != nil {
		t.Fatalf("fixture verify failed: %v", err)
	}
}

// §15-1c：篡改 body / X-Date / Host / query / SignedHeaders 各项分别失败。
func TestVerifyTampering(t *testing.T) {
	baseBody := `{"Name":"g1"}`
	baseQuery := "Action=CreateAssetGroup&Version=2023-08-01"

	t.Run("body tampered", func(t *testing.T) {
		req, _ := signedTestRequest(t, baseBody, baseQuery)
		tampered := []byte(`{"Name":"evil"}`)
		if err := verifySigned(t, req, tampered); err == nil {
			t.Fatal("tampered body should fail")
		}
	})
	t.Run("x-date tampered", func(t *testing.T) {
		req, body := signedTestRequest(t, baseBody, baseQuery)
		// 改 X-Date 且仍在时钟容差内：签名串含 x-date，必然不匹配。
		req.Header.Set("X-Date", fixedNow(t).Add(-time.Minute).UTC().Format("20060102T150405Z"))
		if err := verifySigned(t, req, body); err == nil {
			t.Fatal("tampered x-date should fail")
		}
	})
	t.Run("host tampered", func(t *testing.T) {
		req, body := signedTestRequest(t, baseBody, baseQuery)
		req.Host = "evil.example.com"
		req.Header.Set("Host", "evil.example.com")
		if err := verifySigned(t, req, body); err == nil {
			t.Fatal("tampered host should fail")
		}
	})
	t.Run("query tampered", func(t *testing.T) {
		req, body := signedTestRequest(t, baseBody, baseQuery)
		req.URL.RawQuery = "Action=DeleteAsset&Version=2023-08-01"
		if err := verifySigned(t, req, body); err == nil {
			t.Fatal("tampered query should fail")
		}
	})
	t.Run("signed headers tampered", func(t *testing.T) {
		req, body := signedTestRequest(t, baseBody, baseQuery)
		auth := req.Header.Get("Authorization")
		// 把 SignedHeaders 里的 host 换成 content-type 重复项——声明变了签名就不匹配。
		forged := strings.Replace(auth, "SignedHeaders=content-type;host;x-content-sha256;x-date",
			"SignedHeaders=content-type;x-content-sha256;x-date;host", 1)
		if forged == auth {
			t.Skip("signed headers order not as expected")
		}
		req.Header.Set("Authorization", forged)
		if err := verifySigned(t, req, body); err == nil {
			t.Fatal("tampered signed headers should fail")
		}
	})
}

// §15-1d：时钟偏差 6 分钟 → InvalidTimestamp。
func TestVerifyClockSkew(t *testing.T) {
	req, body := signedTestRequest(t, `{"a":1}`, "Action=GetAsset&Version=2023-08-01")
	err := verifySigned(t, req, body)
	if err != nil {
		t.Fatalf("control verify failed: %v", err)
	}
	auth, _ := ParseHmacAuthorization(req.Header.Get("Authorization"))
	err = VerifyRequest(req, body, auth, testSK, fixedNow(t).Add(6*time.Minute), 5*time.Minute)
	if err != ErrTimestampSkew {
		t.Fatalf("6min skew should be ErrTimestampSkew, got %v", err)
	}
	err = VerifyRequest(req, body, auth, testSK, fixedNow(t).Add(-6*time.Minute), 5*time.Minute)
	if err != ErrTimestampSkew {
		t.Fatalf("negative 6min skew should be ErrTimestampSkew, got %v", err)
	}
}

// §15-1e：SignedHeaders 缺 host → 拒绝。
func TestVerifySignedHeadersMissingHost(t *testing.T) {
	now := fixedNow(t)
	xDate := now.UTC().Format("20060102T150405Z")
	body := []byte(`{"a":1}`)
	payloadHash := Sha256Hex(body)
	// 手工构造一份不含 host 的签名（本身是合法签法，但服务端策略要求 host 必签）。
	canonicalHeaders := "content-type:application/json\nx-content-sha256:" + payloadHash + "\nx-date:" + xDate + "\n"
	shortDate := xDate[:8]
	credentialScope := fmt.Sprintf("%s/%s/%s/request", shortDate, SignRegion, SignService)
	canonical := CanonicalRequest(http.MethodPost, "/",
		CanonicalQueryString(url.Values{"Action": {"GetAsset"}, "Version": {"2023-08-01"}}),
		canonicalHeaders, "content-type;x-content-sha256;x-date", payloadHash)
	sig := Signature(testSK, xDate, credentialScope, canonical)
	req := httptest.NewRequest(http.MethodPost, "https://open.volcengineapi.com/?Action=GetAsset&Version=2023-08-01", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Date", xDate)
	req.Header.Set("X-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=content-type;x-content-sha256;x-date, Signature=%s",
		testAK, credentialScope, sig))
	auth, err := ParseHmacAuthorization(req.Header.Get("Authorization"))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if err := VerifyRequest(req, body, auth, testSK, now, 5*time.Minute); err != ErrSignedHeaders {
		t.Fatalf("missing host must be rejected with ErrSignedHeaders, got %v", err)
	}
}

// §15-1f：credential scope 中的 region/service 与平台固定值不符 → 拒绝。
func TestVerifyCredentialScope(t *testing.T) {
	req, body := signedTestRequest(t, `{"a":1}`, "Action=GetAsset&Version=2023-08-01")
	auth, _ := ParseHmacAuthorization(req.Header.Get("Authorization"))
	auth.CredentialScope = strings.Replace(auth.CredentialScope, "/"+SignRegion+"/", "/cn-shanghai/", 1)
	if err := VerifyRequest(req, body, auth, testSK, fixedNow(t), 5*time.Minute); err != ErrCredentialScope {
		t.Fatalf("wrong region should be ErrCredentialScope, got %v", err)
	}
}
