package bossdashboard

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestSignVolcRequestMatchesOfficialSDKVector(t *testing.T) {
	body := []byte(`{"BillPeriod":"2026-06","GroupPeriod":1,"Limit":300,"Offset":0,"NeedRecordNum":1,"Product":["ark_bd"]}`)
	req, err := http.NewRequest(http.MethodPost,
		"https://billing.volcengineapi.com/?Action=ListBillDetail&Version=2022-01-01",
		bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	now, err := time.Parse(time.RFC3339, "2026-06-01T01:02:03Z")
	require.NoError(t, err)

	err = signVolcRequest(req, body,
		VolcCredential{AccessKeyId: "AKTEST", SecretAccessKey: "SKTEST"},
		now, "cn-beijing", "billing")
	require.NoError(t, err)
	require.Equal(t,
		"HMAC-SHA256 Credential=AKTEST/20260601/cn-beijing/billing/request, SignedHeaders=content-type;host;x-content-sha256;x-date, Signature=d16077601b5d2f74ef4466e8f518b4bd09469feb794e626199991cb47b58c4a5",
		req.Header.Get("Authorization"))
	require.Equal(t, "b80f3f96d6ee527ff3438073f930bfcb8b9f011eefea0d0ecefa101a3aa70ea9", req.Header.Get("X-Content-Sha256"))
	require.Equal(t, "20260601T010203Z", req.Header.Get("X-Date"))
}

func writeVolcTestResponse(t *testing.T, w http.ResponseWriter, result any) {
	t.Helper()
	payload, err := common.Marshal(map[string]any{
		"ResponseMetadata": map[string]any{"RequestId": "test-request"},
		"Result":           result,
	})
	require.NoError(t, err)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(payload)
}

func inferenceUsageFields() []map[string]any {
	return []map[string]any{
		{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
		{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
	}
}

func TestGetInferenceUsageChunksRangeAndAggregatesDays(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "GetInferenceUsage", r.URL.Query().Get("Action"))
		require.Equal(t, "2024-01-01", r.URL.Query().Get("Version"))
		require.Contains(t, r.Header.Get("Authorization"),
			"Credential=test-ak/")
		require.Contains(t, r.Header.Get("Authorization"), "/cn-beijing/ark/request")
		require.Contains(t, r.Header.Get("Authorization"), "SignedHeaders=content-type;host;x-content-sha256;x-date")
		require.Len(t, r.Header.Get("X-Content-Sha256"), 64)

		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		calls = append(calls, payload)

		result := map[string]any{
			"Fields": []map[string]any{
				{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
				{"Name": "OutputTokens"}, {"Name": "TotalTokens"}, {"Name": "ReqCnt"},
			},
			"Data":      [][]any{},
			"DataCount": 0,
		}
		if payload["StartTime"] == "2025-01-01" {
			result["Data"] = [][]any{
				{"2100001", "2025-01-02", "100", "20", "120", "1"},
				{"2100001", "2025-01-02", "7", "3", "10", "2"},
			}
			result["DataCount"] = 2
		} else {
			result["Data"] = [][]any{
				{"2100001", "2025-02-02", "5", "2", "7", "1"},
			}
			result["DataCount"] = 1
		}
		writeVolcTestResponse(t, w, result)
	}))
	defer srv.Close()

	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.ArkEndpoint = srv.URL

	days, accountID, err := client.GetInferenceUsage(context.Background(), "2025-01-01", "2025-02-05")
	require.NoError(t, err)
	require.Equal(t, "2100001", accountID)
	require.Len(t, calls, 2, "46 天应拆成 31 天 + 15 天两段")
	require.Equal(t, "2025-01-01", calls[0]["StartTime"])
	require.Equal(t, "2025-01-31", calls[0]["EndTime"])
	require.Equal(t, "2025-02-01", calls[1]["StartTime"])
	require.Equal(t, "2025-02-05", calls[1]["EndTime"])

	require.Equal(t, []ArkUsageDay{
		{StatDate: "2025-01-02", InputTokens: 107, OutputTokens: 23, TotalTokens: 130, RequestCount: 3},
		{StatDate: "2025-02-02", InputTokens: 5, OutputTokens: 2, TotalTokens: 7, RequestCount: 1},
	}, days)
}

func TestGetInferenceUsageAllowsEmptyDataWithFields(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 真实上游无数据时的合法响应：Fields 仍在，DataCount=0，Data 字段可以缺席。
		writeVolcTestResponse(t, w, map[string]any{
			"Fields":    inferenceUsageFields(),
			"DataCount": 0,
		})
	}))
	defer srv.Close()

	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.ArkEndpoint = srv.URL

	days, accountID, err := client.GetInferenceUsage(context.Background(), "2025-01-01", "2025-01-01")
	require.NoError(t, err)
	require.Empty(t, days)
	require.Empty(t, accountID)
}

func TestGetInferenceUsageRejectsIncompleteResponse(t *testing.T) {
	cases := []struct {
		name   string
		result map[string]any
		want   string
	}{
		{name: "empty result", result: map[string]any{}, want: "DataCount"},
		{
			name:   "missing fields",
			result: map[string]any{"DataCount": 0},
			want:   "缺少字段",
		},
		{
			name: "missing required column",
			result: map[string]any{
				"Fields": []map[string]any{
					{"Name": "AccountID"}, {"Name": "Day"}, {"Name": "InputTokens"},
					{"Name": "OutputTokens"}, {"Name": "TotalTokens"},
				},
				"DataCount": 0,
			},
			want: "缺少字段 ReqCnt",
		},
		{
			name:   "count mismatch",
			result: map[string]any{"Fields": inferenceUsageFields(), "DataCount": 1},
			want:   "不一致",
		},
		{
			name: "invalid number",
			result: map[string]any{
				"Fields":    inferenceUsageFields(),
				"DataCount": 1,
				"Data":      [][]any{{"2100001", "2025-01-01", "not-a-number", "20", "120", "1"}},
			},
			want: "InputTokens",
		},
		{
			name: "multiple account ids",
			result: map[string]any{
				"Fields":    inferenceUsageFields(),
				"DataCount": 2,
				"Data": [][]any{
					{"2100001", "2025-01-01", "1", "1", "2", "1"},
					{"2100002", "2025-01-01", "1", "1", "2", "1"},
				},
			},
			want: "多个 AccountID",
		},
		{
			name: "day outside requested chunk",
			result: map[string]any{
				"Fields":    inferenceUsageFields(),
				"DataCount": 1,
				"Data":      [][]any{{"2100001", "2025-01-02", "1", "1", "2", "1"}},
			},
			want: "不在本次请求范围",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeVolcTestResponse(t, w, tc.result)
			}))
			defer srv.Close()
			client := NewVolcClient("test-ak", "test-secret")
			client.HTTPClient = srv.Client()
			client.ArkEndpoint = srv.URL

			_, _, err := client.GetInferenceUsage(context.Background(), "2025-01-01", "2025-01-01")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestGetInferenceUsageRejectsCrossChunkAccountIDMismatch(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		accountID := "123"
		day := "2025-01-02"
		if payload["StartTime"] == "2025-02-01" {
			accountID = "456"
			day = "2025-02-02"
		}
		writeVolcTestResponse(t, w, map[string]any{
			"Fields":    inferenceUsageFields(),
			"DataCount": 1,
			"Data":      [][]any{{accountID, day, "1", "1", "2", "1"}},
		})
	}))
	defer srv.Close()
	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.ArkEndpoint = srv.URL

	_, _, err := client.GetInferenceUsage(context.Background(), "2025-01-01", "2025-02-05")
	require.ErrorContains(t, err, "AccountID")
	require.Equal(t, 2, calls)
}

func TestGetArkBillDetailPaginatesAndFiltersProducts(t *testing.T) {
	var calls []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "ListBillDetail", r.URL.Query().Get("Action"))
		require.Equal(t, "2022-01-01", r.URL.Query().Get("Version"))
		require.Contains(t, r.Header.Get("Authorization"), "/cn-beijing/billing/request")

		body, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		var payload map[string]any
		require.NoError(t, common.Unmarshal(body, &payload))
		calls = append(calls, payload)
		require.Equal(t, "2025-06", payload["BillPeriod"])
		require.Equal(t, float64(1), payload["GroupPeriod"])
		products := payload["Product"].([]any)
		require.Contains(t, products, "ark_bd")
		require.Contains(t, products, "Doubao-SeedAudio")
		require.NotContains(t, products, "ark_subscription")
		require.Equal(t, float64(300), payload["MaxResults"])
		_, hasLimit := payload["Limit"]
		require.False(t, hasLimit, "游标分页不再传 Limit/Offset")
		_, hasOffset := payload["Offset"]
		require.False(t, hasOffset, "游标分页不再传 Limit/Offset")

		nextToken, _ := payload["NextToken"].(string)
		if nextToken == "" {
			writeVolcTestResponse(t, w, map[string]any{
				"Total": 5, "NextToken": "next-page",
				"List": []map[string]any{
					{"ExpenseDate": "2025-06-01", "Product": "ark_bd", "PayableAmount": "12.3456", "Currency": "CNY"},
					{"ExpenseDate": "2025-06-01", "Product": "ark_open_source_llm", "PayableAmount": "1.5", "Currency": "CNY"},
				},
			})
			return
		}
		require.Equal(t, "next-page", nextToken)
		writeVolcTestResponse(t, w, map[string]any{
			"Total":     5,
			"NextToken": "",
			"List": []map[string]any{
				{"ExpenseDate": "2025-06-02", "Product": "ark_bd", "PayableAmount": "-0.25", "Currency": "CNY"},
				{"ExpenseDate": "2025-06-02", "Product": "ECS", "PayableAmount": "99", "Currency": "CNY"},
				{"ExpenseDate": "2025-05-31", "Product": "ark_bd", "PayableAmount": "88", "Currency": "CNY"},
			},
		})
	}))
	defer srv.Close()

	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.BillingEndpoint = srv.URL

	days, err := client.GetArkBillDetail(context.Background(), "2025-06-01", "2025-06-02")
	require.NoError(t, err)
	require.Len(t, calls, 2, "账单应沿 NextToken 翻页取完，而不是只算第一页")
	require.Equal(t, []ArkBillDay{
		{StatDate: "2025-06-01", AmountMicros: 13845600},
		{StatDate: "2025-06-02", AmountMicros: -250000},
	}, days)
}

func TestGetArkBillDetailFailsWhenExpenseDateMissing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeVolcTestResponse(t, w, map[string]any{
			"Total":     1,
			"NextToken": "",
			"List": []map[string]any{
				{"Product": "ark_bd", "PayableAmount": "1", "Currency": "CNY"},
			},
		})
	}))
	defer srv.Close()
	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.BillingEndpoint = srv.URL

	_, err := client.GetArkBillDetail(context.Background(), "2025-06-01", "2025-06-01")
	require.ErrorContains(t, err, "ExpenseDate")
}

func TestGetArkBillDetailAllowsEmptyList(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeVolcTestResponse(t, w, map[string]any{
			"Total":     0,
			"NextToken": "",
			"List":      []map[string]any{},
		})
	}))
	defer srv.Close()
	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.BillingEndpoint = srv.URL

	days, err := client.GetArkBillDetail(context.Background(), "2025-01-01", "2025-01-31")
	require.NoError(t, err)
	require.Empty(t, days)
}

func TestGetArkBillDetailRejectsIncompleteResponse(t *testing.T) {
	validRow := map[string]any{
		"ExpenseDate": "2025-06-01", "Product": "ark_bd",
		"PayableAmount": "1", "Currency": "CNY",
	}
	cases := []struct {
		name   string
		result map[string]any
		want   string
	}{
		{
			name:   "empty result",
			result: map[string]any{},
			want:   "缺少 List",
		},
		{
			name:   "missing list",
			result: map[string]any{"Total": 0, "NextToken": ""},
			want:   "缺少 List",
		},
		{
			name:   "missing next token",
			result: map[string]any{"Total": 1, "List": []map[string]any{validRow}},
			want:   "缺少 NextToken",
		},
		{
			name:   "total mismatch",
			result: map[string]any{"Total": 3, "NextToken": "", "List": []map[string]any{}},
			want:   "Total",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				writeVolcTestResponse(t, w, tc.result)
			}))
			defer srv.Close()
			client := NewVolcClient("test-ak", "test-secret")
			client.HTTPClient = srv.Client()
			client.BillingEndpoint = srv.URL

			_, err := client.GetArkBillDetail(context.Background(), "2025-06-01", "2025-06-01")
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestGetArkBillDetailRejectsRepeatedNextToken(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		writeVolcTestResponse(t, w, map[string]any{
			"Total": 2, "NextToken": "same-token",
			"List": []map[string]any{
				{"ExpenseDate": "2025-06-01", "Product": "ark_bd", "PayableAmount": "1", "Currency": "CNY"},
			},
		})
	}))
	defer srv.Close()
	client := NewVolcClient("test-ak", "test-secret")
	client.HTTPClient = srv.Client()
	client.BillingEndpoint = srv.URL

	_, err := client.GetArkBillDetail(context.Background(), "2025-06-01", "2025-06-01")
	require.ErrorContains(t, err, "游标重复")
	require.Equal(t, 2, calls)
}

func TestVolcAPIErrorIsReturnedWithoutLeakingCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := fmt.Sprintf(`{"ResponseMetadata":{"RequestId":"x","Error":{"Code":"AccessDenied","Message":"%s"}}}`, "没有权限")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	client := NewVolcClient("secret-ak", "secret-sk-should-not-appear")
	client.HTTPClient = srv.Client()
	client.ArkEndpoint = srv.URL

	_, _, err := client.GetInferenceUsage(context.Background(), "2025-01-01", "2025-01-01")
	require.ErrorContains(t, err, "AccessDenied")
	require.ErrorContains(t, err, "没有权限")
	require.False(t, strings.Contains(err.Error(), "secret-sk-should-not-appear"))
}
