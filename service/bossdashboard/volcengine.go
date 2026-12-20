package bossdashboard

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/shopspring/decimal"
)

const (
	volcRegion             = "cn-beijing"
	volcArkService         = "ark"
	volcBillingService     = "billing"
	volcArkEndpoint        = "https://ark.cn-beijing.volcengineapi.com"
	volcBillingEndpoint    = "https://billing.volcengineapi.com"
	volcArkVersion         = "2024-01-01"
	volcBillingVersion     = "2022-01-01"
	volcInferenceChunkDays = 31
	volcBillPageLimit      = 300
	volcBillMaxPages       = 1000
)

// ArkBillProductCodes 是方舟推理类产品的火山产品编码，刻意不含 ark_subscription
// （Agent Plan / Coding Plan 订阅）和非方舟产品。前面 7 个与火山官方 Ark CLI 的
// 默认「ARK 推理产品」白名单对齐；Doubao-SeedAudio 是实测测试账号时在账单里
// 看到的方舟音频产品编码（官方 CLI 的默认清单当时没有收录），也一并纳入。
// 这样不会把账号上的 ECS/TOS 等费用混进大模型看板。
var ArkBillProductCodes = []string{
	"ark_bd",
	"ark_open_source_llm",
	"Doubao-image-generation",
	"Doubao-Seedream",
	"Doubao-SeedAudio",
	"db_research",
	"ark_ym_sanfang",
	"ark_sm_sanfang",
}

type VolcCredential struct {
	AccessKeyId     string
	SecretAccessKey string
}

type VolcClient struct {
	credential      VolcCredential
	HTTPClient      *http.Client
	ArkEndpoint     string
	BillingEndpoint string
	now             func() time.Time
}

func NewVolcClient(accessKeyId, secretAccessKey string) *VolcClient {
	return &VolcClient{
		credential: VolcCredential{
			AccessKeyId:     accessKeyId,
			SecretAccessKey: secretAccessKey,
		},
		HTTPClient:      &http.Client{Timeout: 60 * time.Second},
		ArkEndpoint:     volcArkEndpoint,
		BillingEndpoint: volcBillingEndpoint,
		now:             time.Now,
	}
}

type ArkUsageDay struct {
	StatDate     string
	InputTokens  int64
	OutputTokens int64
	TotalTokens  int64
	RequestCount int64
}

type ArkBillDay struct {
	StatDate     string
	AmountMicros int64
}

// GetInferenceUsage 按北京时间自然日取账号维度推理用量。火山官方说明
// GetInferenceUsage 只支持 AK 鉴权，且单次查询范围有上限；这里按 31 天切片，
// 避免看板最大 92 天窗口被上游直接拒绝。返回的 accountID 来自返回列里的
// AccountID，用来自动补全账户的账号 ID（没有用量时可能为空）。
func (c *VolcClient) GetInferenceUsage(ctx context.Context, startDate, endDate string) ([]ArkUsageDay, string, error) {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return nil, "", fmt.Errorf("火山用量起始日期格式错误：%s", startDate)
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil, "", fmt.Errorf("火山用量结束日期格式错误：%s", endDate)
	}
	if start.After(end) {
		return nil, "", fmt.Errorf("火山用量结束日期不能早于起始日期")
	}

	byDate := make(map[string]*ArkUsageDay)
	accountID := ""
	for chunkStart := start; !chunkStart.After(end); {
		chunkEnd := chunkStart.AddDate(0, 0, volcInferenceChunkDays-1)
		if chunkEnd.After(end) {
			chunkEnd = end
		}
		days, aid, err := c.getInferenceUsageChunk(ctx, chunkStart.Format("2006-01-02"), chunkEnd.Format("2006-01-02"))
		if err != nil {
			return nil, "", fmt.Errorf("查询火山方舟用量 %s ~ %s：%w",
				chunkStart.Format("2006-01-02"), chunkEnd.Format("2006-01-02"), err)
		}
		if aid != "" && accountID != "" && aid != accountID {
			return nil, "", fmt.Errorf("查询火山方舟用量 %s ~ %s：返回的 AccountID %s 与其他切片 %s 不一致",
				chunkStart.Format("2006-01-02"), chunkEnd.Format("2006-01-02"), aid, accountID)
		}
		if accountID == "" {
			accountID = aid
		}
		for i := range days {
			day := days[i]
			if day.StatDate == "" {
				continue
			}
			cur := byDate[day.StatDate]
			if cur == nil {
				copy := day
				byDate[day.StatDate] = &copy
				continue
			}
			cur.InputTokens += day.InputTokens
			cur.OutputTokens += day.OutputTokens
			cur.TotalTokens += day.TotalTokens
			cur.RequestCount += day.RequestCount
		}
		chunkStart = chunkEnd.AddDate(0, 0, 1)
	}

	keys := make([]string, 0, len(byDate))
	for key := range byDate {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ArkUsageDay, 0, len(keys))
	for _, key := range keys {
		out = append(out, *byDate[key])
	}
	return out, accountID, nil
}

type arkInferenceResult struct {
	Fields []struct {
		Name string `json:"Name"`
		Type string `json:"Type"`
	} `json:"Fields"`
	Data      [][]any `json:"Data"`
	DataCount *int    `json:"DataCount"`
}

func (c *VolcClient) getInferenceUsageChunk(ctx context.Context, startDate, endDate string) ([]ArkUsageDay, string, error) {
	payload := map[string]any{
		"QueryInterval": "Day",
		"StartTime":     startDate,
		"EndTime":       endDate,
	}
	var result arkInferenceResult
	err := c.doVolcJSON(ctx, c.ArkEndpoint, "GetInferenceUsage", volcArkVersion, volcArkService, payload, &result)
	if err != nil {
		return nil, "", err
	}
	if result.DataCount == nil {
		return nil, "", fmt.Errorf("GetInferenceUsage 返回结构缺少 DataCount")
	}
	if *result.DataCount < 0 {
		return nil, "", fmt.Errorf("GetInferenceUsage 返回的 DataCount 为负数：%d", *result.DataCount)
	}

	fieldIndex := make(map[string]int, len(result.Fields))
	for i, field := range result.Fields {
		fieldIndex[field.Name] = i
	}
	for _, name := range []string{"AccountID", "Day", "InputTokens", "OutputTokens", "TotalTokens", "ReqCnt"} {
		if _, ok := fieldIndex[name]; !ok {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回结构缺少字段 %s", name)
		}
	}
	if len(result.Data) != *result.DataCount {
		return nil, "", fmt.Errorf("GetInferenceUsage 返回的 Data 行数 %d 与 DataCount %d 不一致",
			len(result.Data), *result.DataCount)
	}
	valueAt := func(row []any, name string) any {
		idx, ok := fieldIndex[name]
		if !ok || idx >= len(row) {
			return nil
		}
		return row[idx]
	}

	byDate := make(map[string]ArkUsageDay)
	accountID := ""
	for _, row := range result.Data {
		if len(row) < len(result.Fields) {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回行字段不足：%d < %d", len(row), len(result.Fields))
		}
		day := anyToString(valueAt(row, "Day"))
		if day == "" {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回行缺少 Day")
		}
		if _, err := time.Parse("2006-01-02", day); err != nil {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回的 Day 格式异常：%q", day)
		}
		if day < startDate || day > endDate {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回的 Day %s 不在本次请求范围 %s ~ %s 内",
				day, startDate, endDate)
		}
		parseNumber := func(name string) (int64, error) {
			value := valueAt(row, name)
			n, err := anyToInt64(value)
			if err != nil {
				return 0, fmt.Errorf("%s=%v：%w", name, value, err)
			}
			return n, nil
		}
		input, err := parseNumber("InputTokens")
		if err != nil {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回数值异常：%w", err)
		}
		output, err := parseNumber("OutputTokens")
		if err != nil {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回数值异常：%w", err)
		}
		total, err := parseNumber("TotalTokens")
		if err != nil {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回数值异常：%w", err)
		}
		if total == 0 {
			total = input + output
		}
		reqCount, err := parseNumber("ReqCnt")
		if err != nil {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回数值异常：%w", err)
		}
		cur := byDate[day]
		cur.StatDate = day
		cur.InputTokens += input
		cur.OutputTokens += output
		cur.TotalTokens += total
		cur.RequestCount += reqCount
		byDate[day] = cur

		rowAccountID := anyToString(valueAt(row, "AccountID"))
		if rowAccountID == "" {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回行缺少 AccountID")
		}
		if accountID == "" {
			accountID = rowAccountID
		} else if accountID != rowAccountID {
			return nil, "", fmt.Errorf("GetInferenceUsage 返回了多个 AccountID（%s、%s）", accountID, rowAccountID)
		}
	}
	out := make([]ArkUsageDay, 0, len(byDate))
	for _, day := range byDate {
		out = append(out, day)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StatDate < out[j].StatDate })
	return out, accountID, nil
}

type arkBillRow struct {
	ExpenseDate   *string `json:"ExpenseDate"`
	Product       *string `json:"Product"`
	PayableAmount *string `json:"PayableAmount"`
	Currency      *string `json:"Currency"`
}

type arkBillPage struct {
	List      []arkBillRow `json:"List"`
	Total     *int         `json:"Total"`
	NextToken *string      `json:"NextToken"`
	Warn      string       `json:"Warning"`
}

// GetArkBillDetail 按北京时间自然日汇总方舟推理产品账单中的应付金额。
// 只查 ArkBillProductCodes，且如果接口返回了名单外的产品会忽略，保证仅统计方舟。
// 金额用 1e-6 元为单位的整数保存，避免浮点误差。
func (c *VolcClient) GetArkBillDetail(ctx context.Context, startDate, endDate string) ([]ArkBillDay, error) {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return nil, fmt.Errorf("火山账单起始日期格式错误：%s", startDate)
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil, fmt.Errorf("火山账单结束日期格式错误：%s", endDate)
	}
	if start.After(end) {
		return nil, fmt.Errorf("火山账单结束日期不能早于起始日期")
	}

	allowedProducts := make(map[string]struct{}, len(ArkBillProductCodes))
	for _, code := range ArkBillProductCodes {
		allowedProducts[code] = struct{}{}
	}

	byDate := make(map[string]int64)
	month := time.Date(start.Year(), start.Month(), 1, 0, 0, 0, 0, time.UTC)
	lastMonth := time.Date(end.Year(), end.Month(), 1, 0, 0, 0, 0, time.UTC)
	for !month.After(lastMonth) {
		period := month.Format("2006-01")
		nextToken := ""
		seenNextTokens := make(map[string]struct{})
		monthRows := 0
		totalCount := 0
		for page := 0; page < volcBillMaxPages; page++ {
			payload := map[string]any{
				"BillPeriod":    period,
				"GroupPeriod":   1,
				"Product":       ArkBillProductCodes,
				"MaxResults":    volcBillPageLimit,
				"NeedRecordNum": 1,
			}
			if nextToken != "" {
				payload["NextToken"] = nextToken
			}
			var result arkBillPage
			err := c.doVolcJSON(ctx, c.BillingEndpoint, "ListBillDetail", volcBillingVersion, volcBillingService, payload, &result)
			if err != nil {
				return nil, fmt.Errorf("查询火山方舟账单 %s：%w", period, err)
			}
			if result.List == nil {
				return nil, fmt.Errorf("火山账单 %s 的返回结构缺少 List", period)
			}
			if result.Total == nil {
				return nil, fmt.Errorf("火山账单 %s 的返回结构缺少 Total", period)
			}
			if page == 0 {
				totalCount = *result.Total
			} else if *result.Total != totalCount {
				return nil, fmt.Errorf("火山账单 %s 分页返回的 Total 前后不一致", period)
			}
			monthRows += len(result.List)
			for i := range result.List {
				row := &result.List[i]
				product := ptrString(row.Product)
				if product == "" {
					return nil, fmt.Errorf("火山账单 %s 的返回行缺少 Product", period)
				}
				if _, ok := allowedProducts[product]; !ok {
					continue
				}
				date := ptrString(row.ExpenseDate)
				if date == "" {
					return nil, fmt.Errorf("火山账单 %s 的返回行缺少 ExpenseDate（无法按日汇总）", period)
				}
				if _, err := time.Parse("2006-01-02", date); err != nil {
					return nil, fmt.Errorf("火山账单 %s 的 ExpenseDate 格式异常：%q", period, date)
				}
				if date < startDate || date > endDate {
					continue
				}
				currency := ptrString(row.Currency)
				if currency != "" && currency != "CNY" {
					return nil, fmt.Errorf("火山账单 %s 出现非 CNY 币种 %q，暂不支持直接合计", period, currency)
				}
				amount, err := parseAmountMicros(ptrString(row.PayableAmount))
				if err != nil {
					return nil, fmt.Errorf("火山账单 %s 的 PayableAmount 无法解析：%w", period, err)
				}
				byDate[date] += amount
			}

			if result.NextToken == nil {
				return nil, fmt.Errorf("火山账单 %s 的返回结构缺少 NextToken", period)
			}
			nextToken = ptrString(result.NextToken)
			if nextToken == "" {
				if monthRows != totalCount {
					return nil, fmt.Errorf("火山账单 %s 返回行数 %d 与 Total %d 不一致",
						period, monthRows, totalCount)
				}
				break
			}
			if _, seen := seenNextTokens[nextToken]; seen {
				return nil, fmt.Errorf("火山账单 %s 分页游标重复：%q", period, nextToken)
			}
			seenNextTokens[nextToken] = struct{}{}
			if page == volcBillMaxPages-1 {
				return nil, fmt.Errorf("火山账单 %s 超过最大分页数 %d", period, volcBillMaxPages)
			}
		}
		month = month.AddDate(0, 1, 0)
	}

	keys := make([]string, 0, len(byDate))
	for key := range byDate {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([]ArkBillDay, 0, len(keys))
	for _, date := range keys {
		out = append(out, ArkBillDay{StatDate: date, AmountMicros: byDate[date]})
	}
	return out, nil
}

func parseAmountMicros(raw string) (int64, error) {
	if strings.TrimSpace(raw) == "" {
		return 0, fmt.Errorf("金额为空")
	}
	value, err := decimal.NewFromString(raw)
	if err != nil {
		return 0, err
	}
	return value.Mul(decimal.NewFromInt(1_000_000)).Round(0).IntPart(), nil
}

func ptrString(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func anyToString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return fmt.Sprint(x)
	}
}

func anyToInt64(v any) (int64, error) {
	switch x := v.(type) {
	case nil:
		return 0, fmt.Errorf("值为空")
	case json.Number:
		n, err := x.Int64()
		if err != nil {
			return 0, fmt.Errorf("无法解析数字 %q：%w", x.String(), err)
		}
		return n, nil
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, 64)
		if err != nil {
			return 0, fmt.Errorf("无法解析数字 %q：%w", x, err)
		}
		return n, nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return 0, fmt.Errorf("不是有效整数：%v", x)
		}
		return int64(x), nil
	case float32:
		return anyToInt64(float64(x))
	case int:
		return int64(x), nil
	case int64:
		return x, nil
	default:
		return 0, fmt.Errorf("不支持的数字类型 %T", v)
	}
}

type volcEnvelope struct {
	ResponseMetadata struct {
		RequestId string          `json:"RequestId"`
		Error     json.RawMessage `json:"Error"`
	} `json:"ResponseMetadata"`
	Result json.RawMessage `json:"Result"`
}

func (c *VolcClient) doVolcJSON(ctx context.Context, baseURL, action, version, service string, payload any, out any) error {
	if c.credential.AccessKeyId == "" || c.credential.SecretAccessKey == "" {
		return fmt.Errorf("火山 AK/SK 不能为空")
	}
	if c.HTTPClient == nil {
		c.HTTPClient = &http.Client{Timeout: 60 * time.Second}
	}
	if c.now == nil {
		c.now = time.Now
	}

	u, err := url.Parse(strings.TrimRight(baseURL, "/") + "/")
	if err != nil {
		return err
	}
	q := u.Query()
	q.Set("Action", action)
	q.Set("Version", version)
	u.RawQuery = q.Encode()

	body, err := common.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if err := signVolcRequest(req, body, c.credential, c.now(), volcRegion, service); err != nil {
		return err
	}

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return err
	}

	var envelope volcEnvelope
	if err := common.UnmarshalWithNumber(respBody, &envelope); err != nil {
		if resp.StatusCode >= 400 {
			return fmt.Errorf("HTTP %d：%s", resp.StatusCode, abbreviate(string(respBody), 300))
		}
		return fmt.Errorf("解析火山响应失败：%w", err)
	}
	if msg := volcErrorDetail(envelope.ResponseMetadata.Error); msg != "" {
		return fmt.Errorf("%s", msg)
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("HTTP %d：%s", resp.StatusCode, abbreviate(string(respBody), 300))
	}
	if out == nil {
		return nil
	}
	if len(envelope.Result) == 0 || string(envelope.Result) == "null" {
		return fmt.Errorf("火山响应缺少 Result")
	}
	if err := common.UnmarshalWithNumber(envelope.Result, out); err != nil {
		return fmt.Errorf("解析火山 Result 失败：%w", err)
	}
	return nil
}

func volcErrorDetail(raw json.RawMessage) string {
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var one struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	if err := common.Unmarshal(raw, &one); err == nil && (one.Code != "" || one.Message != "") {
		return strings.TrimSpace(one.Code + " " + one.Message)
	}
	var many []struct {
		Code    string `json:"Code"`
		Message string `json:"Message"`
	}
	if err := common.Unmarshal(raw, &many); err == nil && len(many) > 0 {
		parts := make([]string, 0, len(many))
		for _, e := range many {
			parts = append(parts, strings.TrimSpace(e.Code+" "+e.Message))
		}
		return strings.Join(parts, "; ")
	}
	return abbreviate(string(raw), 300)
}

func abbreviate(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) <= max {
		return s
	}
	return s[:max] + "…"
}

func canonicalVolcQuery(q url.Values) string {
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
			parts = append(parts, volcQueryEscape(k)+"="+volcQueryEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func volcQueryEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func volcHmac(key []byte, value string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(value))
	return mac.Sum(nil)
}

func volcSha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func volcSigningKey(secretKey, shortDate, region, service string) []byte {
	key := volcHmac([]byte(secretKey), shortDate)
	key = volcHmac(key, region)
	key = volcHmac(key, service)
	return volcHmac(key, "request")
}

// signVolcRequest 实现火山 OpenAPI 的 HMAC-SHA256 签名（签 content-type /
// host / x-content-sha256 / x-date 四个头）。算法与仓库里已验证的方舟素材库
// 出站签名一致，但 service 可变，供方舟（ark）与费用中心（billing）共用。
func signVolcRequest(req *http.Request, body []byte, cred VolcCredential, now time.Time, region, service string) error {
	xDate := now.UTC().Format("20060102T150405Z")
	shortDate := xDate[:8]
	payloadHash := volcSha256Hex(body)
	contentType := req.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/json"
		req.Header.Set("Content-Type", contentType)
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonicalHeaders := "content-type:" + contentType + "\n" +
		"host:" + req.URL.Host + "\n" +
		"x-content-sha256:" + payloadHash + "\n" +
		"x-date:" + xDate + "\n"
	signedHeaders := "content-type;host;x-content-sha256;x-date"
	canonicalRequest := strings.Join([]string{
		req.Method,
		path,
		canonicalVolcQuery(req.URL.Query()),
		canonicalHeaders,
		signedHeaders,
		payloadHash,
	}, "\n")
	scope := shortDate + "/" + region + "/" + service + "/request"
	stringToSign := strings.Join([]string{
		"HMAC-SHA256",
		xDate,
		scope,
		volcSha256Hex([]byte(canonicalRequest)),
	}, "\n")
	signature := hex.EncodeToString(volcHmac(volcSigningKey(cred.SecretAccessKey, shortDate, region, service), stringToSign))
	req.Header.Set("X-Date", xDate)
	req.Header.Set("X-Content-Sha256", payloadHash)
	req.Header.Set("Authorization", fmt.Sprintf("HMAC-SHA256 Credential=%s/%s, SignedHeaders=%s, Signature=%s",
		cred.AccessKeyId, scope, signedHeaders, signature))
	return nil
}
