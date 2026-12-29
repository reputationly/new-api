package service

import (
	"encoding/json"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

// 管理员使用日志里的请求参数快照。
//
// 统一记录“网关解析、校验后的有效请求参数”：直接取各请求 DTO / 任务请求经
// 解析校验后的字段，不再做按模型或按模态的二次归一化，也不在日志生成时改值。
// 各模态（LLM、图片、视频、音频、音乐、语音）都写进 other.admin_info.request_params，
// 由 formatUserLogs 对普通用户整块剥掉；前端只渲染折叠 JSON。
//
// 安全与体积边界：
//   - 排除消息、提示词、媒体本体、工具定义、用户标识、密钥等敏感字段；
//   - 字符串里出现 :// 或 data: 一律丢弃，避免媒体链接、签名 OBS URL、回调地址落库；
//   - 单字符串最多 512 字符；
//   - 任意 JSON 对象（RawMessage / any）里的字符串只有键在白名单内才保留；
//   - 整份快照最多 16KB，超出停止添加字段并写 _truncated: true；
//   - 超出 JS 安全整数范围的大整数以字符串保存，避免种子等值丢精度。

const (
	adminParamStringLimit    = 512
	adminParamVoiceLimit     = 256
	adminParamCompositeLimit = 4096
	adminParamTotalLimit     = 16 * 1024
	adminParamMaxDepth       = 6
	adminParamMaxKeyLen      = 128
	// 过滤阶段的工作量上限：解码 RawMessage 按字节计，每访问一个值另计 adminParamNodeCost。
	// 请求体可达上百 MB，不能为一份 16KB 的快照完整扫描。
	adminParamWorkLimit = 1 << 20
	adminParamNodeCost  = 16
	// 表单数字值只有短标量才尝试解析，超长内容按普通字符串走统一过滤与限额。
	adminParamFormNumberLimit = 64
	// 单个数组 / 对象的元素数上限。超过时整体不采集：不排序、不遍历、不分配。
	adminParamMaxItems = 4096
	adminSafeIntLimit  = int64(1<<53 - 1)
)

var (
	rawMessageType = reflect.TypeOf(json.RawMessage{})
	jsonNumberType = reflect.TypeOf(json.Number(""))
)

var adminDeniedParamKeys = map[string]bool{
	"model":                  true,
	"prompt":                 true,
	"negative_prompt":        true,
	"negativeprompt":         true,
	"system_prompt":          true,
	"systemprompt":           true,
	"gpt_description_prompt": true,
	"lyrics":                 true,
	"messages":               true,
	"content":                true,
	"input":                  true,
	"instructions":           true,
	"instruction":            true,
	"system":                 true,
	"contents":               true,
	"systeminstruction":      true,
	"system_instruction":     true,
	"requests":               true,
	"tools":                  true,
	"functions":              true,
	"function_call":          true,
	"tool_calls":             true,
	"toolconfig":             true,
	"tool_config":            true,
	"mcpservers":             true,
	"mcp_servers":            true,
	"container":              true,
	"user":                   true,
	"user_id":                true,
	"userid":                 true,
	"safety_identifier":      true,
	"prediction":             true,
	"query":                  true,
	"documents":              true,
	"prefix":                 true,
	"suffix":                 true,
	"token":                  true,
	"access_key":             true,
	"accesskey":              true,
	"headers":                true,
	"notifyhook":             true,
	"notify_hook":            true,
	"callback_url":           true,
	"callbackurl":            true,
	"webhook":                true,
	"webhook_url":            true,
	"webhookurl":             true,
	"image":                  true,
	"images":                 true,
	"mask":                   true,
	"input_image":            true,
	"input_images":           true,
	"input_reference":        true,
	"reference_images":       true,
	"reference_image":        true,
	"reference_video":        true,
	"reference_videos":       true,
	"reference_audio":        true,
	"reference_audios":       true,
	"src_ref_images":         true,
	"src_video":              true,
	"image_url":              true,
	"image_urls":             true,
	"imageurl":               true,
	"imageurls":              true,
	"b64_json":               true,
	"b64json":                true,
	"base64":                 true,
	"file":                   true,
	"files":                  true,
	"data":                   true,
	"video_url":              true,
	"audio_url":              true,
	"first_frame":            true,
	"image_tail":             true,
	"last_frame":             true,
	"ref_audio":              true,
	"ref_audio_2":            true,
	"refaudio":               true,
	"ref_text":               true,
	"reftext":                true,
	"prompt_audio":           true,
	"target_audio":           true,
	"emotion_audio":          true,
	"group":                  true,
	"async":                  true,
	"user_location":          true,
	"schema":                 true,
	"response_schema":        true,
	"response_json_schema":   true,
}

// adminDeniedCompactKeys 是去掉分隔符后的黑名单，使 firstFrame、first-frame 与
// first_frame 命中同一条规则。
var adminDeniedCompactKeys = func() map[string]bool {
	out := make(map[string]bool, len(adminDeniedParamKeys))
	for key := range adminDeniedParamKeys {
		out[compactAdminKey(key)] = true
	}
	return out
}()

// adminFreeFormParamKeys 是只应装对象的自由容器；调用方直接传字符串或字符串数组时
// 也按未知内容丢弃（对象内部的字符串由 reflect.Map 分支统一走白名单）。
var adminFreeFormParamKeys = map[string]bool{
	"extrabody":          true,
	"extrafields":        true,
	"extraparams":        true,
	"parameters":         true,
	"chattemplatekwargs": true,
}

// adminMetadataAllowedStringKeys 是任务 metadata 与其它自由字段（图片自定义字段、
// 表单、任意 JSON 对象）中允许保留字符串值的已知参数，只收枚举/规格类配置。
// 自由字段不可能靠黑名单穷举；因此这里只放确认过的配置键，
// 其余字符串/数组/对象默认丢弃（数字与布尔值另行默认保留）。
var adminMetadataAllowedStringKeys = map[string]bool{
	"resolution":                true,
	"ratio":                     true,
	"aspectratio":               true,
	"duration":                  true,
	"durationseconds":           true,
	"seconds":                   true,
	"fps":                       true,
	"seed":                      true,
	"frames":                    true,
	"frame":                     true,
	"size":                      true,
	"width":                     true,
	"height":                    true,
	"mode":                      true,
	"tasktype":                  true,
	"imagemode":                 true,
	"imagerole":                 true,
	"action":                    true,
	"movementamplitude":         true,
	"quality":                   true,
	"responseformat":            true,
	"background":                true,
	"moderation":                true,
	"outputformat":              true,
	"outputcompression":         true,
	"partialimages":             true,
	"inputfidelity":             true,
	"watermark":                 true,
	"watermarkenabled":          true,
	"layers":                    true,
	"imagesize":                 true,
	"promptoptimizer":           true,
	"promptextend":              true,
	"sequentialimagegeneration": true,
	"aigcwatermark":             true,
	"layerdecomposition":        true,
	"stream":                    true,
	"guidancescale":             true,
	"cfgscale":                  true,
	"steps":                     true,
	"style":                     true,
	"n":                         true,
	"generateaudio":             true,
	"draft":                     true,
	"camerafixed":               true,
	"bgm":                       true,
	"template":                  true,
	"format":                    true,
	"language":                  true,
	"lang":                      true,
	"vocallanguage":             true,
	"speaker":                   true,
	"keyscale":                  true,
	"repaintmode":               true,
	"samplecount":               true,
	"numimages":                 true,
	"maximages":                 true,
	"scale":                     true,
	"thinkinglevel":             true,
	"reasoningeffort":           true,
	"effort":                    true,
	"type":                      true,
	"bottask":                   true,
	"systype":                   true,
	"thinkingtype":              true,
	"verbosity":                 true,
	"voicename":                 true,
	"languagecode":              true,
	"persongeneration":          true,
	"mimetype":                  true,
	"ttl":                       true,
	"searchengine":              true,
	"searchcontextsize":         true,
}

var adminMetadataAllowedCompositeKeys = map[string]bool{
	"sequentialimagegenerationoptions": true,
	"layerdecompositionoptions":        true,
}

type adminParamPolicy struct {
	allowMetadata   bool
	allowTextConfig bool
	// knownStringsOnly 用于自由字段：未知键的字符串一律丢弃，数字与布尔保留。
	knownStringsOnly bool
	work             *adminParamWork
}

// adminParamWork 是一次快照内共享的工作量预算。
type adminParamWork struct {
	remaining int
	truncated bool
}

func newAdminParamWork() *adminParamWork {
	return &adminParamWork{remaining: adminParamWorkLimit}
}

func (w *adminParamWork) allowItems(count int) bool {
	if count > adminParamMaxItems {
		w.truncated = true
		return false
	}
	return true
}

func (w *adminParamWork) spend(cost int) bool {
	if cost > w.remaining {
		w.truncated = true
		return false
	}
	w.remaining -= cost
	return true
}

// AdminRequestParams 返回同步请求的有效请求参数；ctx 用于补读 multipart 表单里
// 未声明进 DTO 的扩展字段。
func AdminRequestParams(ctx *gin.Context, info *relaycommon.RelayInfo) map[string]interface{} {
	if info == nil || info.Request == nil {
		return nil
	}
	policy := adminParamPolicy{work: newAdminParamWork()}
	if _, ok := info.Request.(*dto.OpenAIResponsesRequest); ok {
		// Responses 的 text 是输出格式配置；其它入口的 text 视为正文。
		policy.allowTextConfig = true
	}
	imageReq, isImage := info.Request.(*dto.ImageRequest)
	// 图片请求的 style、background 等声明字段是 RawMessage，同样可以塞任意对象。
	policy.knownStringsOnly = isImage
	params := adminSanitizedRequestParams(reflect.ValueOf(info.Request), policy)
	if params == nil {
		params = make(map[string]interface{})
	}
	if isImage {
		mergeAdminExtraParams(params, imageReq.Extra, policy.work)
	}
	mergeAdminFormParams(params, ctx, policy.work)
	return finalizeAdminRequestParams(params, policy.work.truncated)
}

// TaskAdminRequestParams 返回异步任务提交时的有效请求参数。任务请求由各适配器的
// ValidateRequestAndSetAction 解析后存进 context 的 task_request，覆盖视频、图片、
// 音乐、语音等所有任务类型；最终延迟记账日志用持久化在 TaskPrivateData 里的副本。
func TaskAdminRequestParams(ctx *gin.Context) map[string]interface{} {
	if ctx == nil {
		return nil
	}
	value, exists := ctx.Get("task_request")
	if !exists || value == nil {
		return nil
	}
	policy := adminParamPolicy{allowMetadata: true, work: newAdminParamWork()}
	params := adminSanitizedRequestParams(reflect.ValueOf(value), policy)
	return finalizeAdminRequestParams(params, policy.work.truncated)
}

// AdminRequestParamsFromValue 供不经过 RelayInfo.Request 的旧链路（如 Midjourney）
// 直接对已解析的请求对象生成同一份有效参数快照。
func AdminRequestParamsFromValue(value interface{}) map[string]interface{} {
	if value == nil {
		return nil
	}
	policy := adminParamPolicy{work: newAdminParamWork()}
	params := adminSanitizedRequestParams(reflect.ValueOf(value), policy)
	return finalizeAdminRequestParams(params, policy.work.truncated)
}

func adminSanitizedRequestParams(value reflect.Value, policy adminParamPolicy) map[string]interface{} {
	sanitized, ok := sanitizeAdminValue(value, "", policy, 0)
	if !ok {
		return nil
	}
	params, ok := sanitized.(map[string]interface{})
	if !ok {
		return nil
	}
	return params
}

func sanitizeAdminValue(value reflect.Value, key string, policy adminParamPolicy, depth int) (interface{}, bool) {
	if !value.IsValid() || depth > adminParamMaxDepth || !policy.work.spend(adminParamNodeCost) {
		return nil, false
	}
	if key != "" && !adminParamKeyAllowed(key, policy) {
		return nil, false
	}
	compactKey := compactAdminKey(key)
	if adminFreeFormParamKeys[compactKey] {
		policy.knownStringsOnly = true
	}

	for value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil, false
		}
		value = value.Elem()
	}
	if !value.IsValid() {
		return nil, false
	}

	if value.Type() == rawMessageType {
		if value.Len() == 0 || !policy.work.spend(value.Len()) {
			return nil, false
		}
		var decoded interface{}
		if err := common.UnmarshalWithNumber(value.Bytes(), &decoded); err != nil {
			return nil, false
		}
		return sanitizeAdminValue(reflect.ValueOf(decoded), key, policy, depth+1)
	}

	if policy.allowMetadata && strings.EqualFold(key, "metadata") {
		return sanitizeAdminMetadataMap(value, policy, depth)
	}

	if key != "" && strings.EqualFold(key, "text") {
		switch value.Kind() {
		case reflect.Map, reflect.Struct:
		default:
			return nil, false
		}
	}

	if key != "" && adminPromptLikeKey(key) {
		switch value.Kind() {
		case reflect.Bool,
			reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
			reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
			reflect.Float32, reflect.Float64:
		default:
			return nil, false
		}
	}

	if value.Type() == jsonNumberType {
		if !policy.work.spend(value.Len()) {
			return nil, false
		}
		return normalizeAdminJSONNumber(value.String())
	}

	switch value.Kind() {
	case reflect.Bool:
		return value.Bool(), true
	case reflect.String:
		if policy.knownStringsOnly && !adminMetadataAllowedStringKeys[compactKey] {
			return nil, false
		}
		// 先按字节计工作量再处理，避免对超大字符串做全量大小写转换或 rune 展开。
		if !policy.work.spend(value.Len()) {
			return nil, false
		}
		text := value.String()
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return nil, false
		}
		if len(trimmed) >= len("data:") && strings.EqualFold(trimmed[:len("data:")], "data:") {
			return nil, false
		}
		if strings.Contains(trimmed, "://") {
			return nil, false
		}
		// TTS 的 voice 可以直接传裸 base64 参考音；预设音色名不会这么长。
		if compactKey == "voice" && len(trimmed) > adminParamVoiceLimit {
			return nil, false
		}
		return truncateAdminParamText(text), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		signed := value.Int()
		if signed > adminSafeIntLimit || signed < -adminSafeIntLimit {
			return strconv.FormatInt(signed, 10), true
		}
		return signed, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		unsigned := value.Uint()
		if unsigned > uint64(adminSafeIntLimit) {
			return strconv.FormatUint(unsigned, 10), true
		}
		return unsigned, true
	case reflect.Float32, reflect.Float64:
		return normalizeAdminFloat(value.Float())
	case reflect.Map:
		if value.IsNil() || value.Type().Key().Kind() != reflect.String || !policy.work.allowItems(value.Len()) {
			return nil, false
		}
		// DTO 的已知字段都是结构体；走到 map 说明进入了调用方可任意填写的 JSON 对象。
		policy.knownStringsOnly = true
		out := make(map[string]interface{})
		for _, mapKey := range sortedAdminMapKeys(value) {
			key := mapKey.String()
			if nested, ok := sanitizeAdminValue(value.MapIndex(mapKey), key, policy, depth+1); ok && adminChildCompositeFits(key, nested) {
				out[key] = nested
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	case reflect.Slice, reflect.Array:
		if value.Type().Elem().Kind() == reflect.Uint8 || !policy.work.allowItems(value.Len()) {
			return nil, false
		}
		out := make([]interface{}, 0, value.Len())
		for i := 0; i < value.Len(); i++ {
			if nested, ok := sanitizeAdminValue(value.Index(i), "", policy, depth+1); ok {
				out = append(out, nested)
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	case reflect.Struct:
		out := make(map[string]interface{})
		typ := value.Type()
		for i := 0; i < value.NumField(); i++ {
			field := typ.Field(i)
			if field.PkgPath != "" {
				continue
			}
			name := adminJSONField(field)
			if name == "" {
				continue
			}
			fieldValue := value.Field(i)
			if adminValueIsEmpty(fieldValue) {
				continue
			}
			if nested, ok := sanitizeAdminValue(fieldValue, name, policy, depth+1); ok && adminChildCompositeFits(name, nested) {
				out[name] = nested
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		return out, true
	default:
		return nil, false
	}
}

func adminParamKeyAllowed(key string, policy adminParamPolicy) bool {
	if len(key) > adminParamMaxKeyLen {
		return false
	}
	lower := strings.ToLower(strings.TrimSpace(key))
	if lower == "" {
		return false
	}
	baseKey := lower
	if idx := strings.IndexAny(lower, "[]"); idx > 0 {
		baseKey = lower[:idx]
	}
	compactLower := compactAdminKey(lower)
	compactBase := compactAdminKey(baseKey)
	if lower == "text" {
		return policy.allowTextConfig
	}
	if baseKey == "text" {
		return false
	}
	if lower == "metadata" {
		return policy.allowMetadata
	}
	if baseKey == "metadata" {
		return false
	}
	if adminDeniedCompactKeys[compactLower] || adminDeniedCompactKeys[compactBase] {
		return false
	}
	if strings.HasSuffix(compactLower, "token") || strings.HasSuffix(compactBase, "token") {
		return false
	}
	for _, marker := range []string{
		"authorization", "apikey", "accesskey",
		"password", "secret", "base64", "cookie", "credential",
		// 计费来源筛选与履约率报表对 logs.other 做文本 LIKE（见 model.logOtherOveragePattern），
		// 调用方自定义的同名键会让日志被误判为套餐超额。
		"entitlement",
	} {
		if strings.Contains(compactLower, marker) || strings.Contains(compactBase, marker) {
			return false
		}
	}
	return true
}

// sortedAdminMapKeys 固定遍历顺序：预算或总大小用尽时，每次留下的字段保持一致。
func sortedAdminMapKeys(value reflect.Value) []reflect.Value {
	keys := value.MapKeys()
	sort.Slice(keys, func(i, j int) bool { return keys[i].String() < keys[j].String() })
	return keys
}

var adminKeySeparatorReplacer = strings.NewReplacer("_", "", "-", "", " ", "")

func compactAdminKey(key string) string {
	lower := strings.ToLower(strings.TrimSpace(key))
	return adminKeySeparatorReplacer.Replace(lower)
}

func adminPromptLikeKey(key string) bool {
	lower := strings.ToLower(key)
	if !strings.Contains(lower, "prompt") {
		return false
	}
	return !strings.Contains(lower, "extend") &&
		!strings.Contains(lower, "optimizer") &&
		!strings.Contains(lower, "optimize")
}

func adminJSONField(field reflect.StructField) string {
	tag := field.Tag.Get("json")
	if tag == "-" {
		return ""
	}
	if tag == "" {
		return field.Name
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		return field.Name
	}
	return name
}

func adminValueIsEmpty(value reflect.Value) bool {
	if !value.IsValid() {
		return true
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		return value.IsNil()
	case reflect.Array, reflect.Slice, reflect.Map, reflect.String:
		return value.Len() == 0
	case reflect.Bool:
		return !value.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return value.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return value.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return value.Float() == 0
	}
	return false
}

// adminChildCompositeFits 保留单字段的对象/数组上限；metadata 容器本身允许更大，
// 但它的每个子字段仍单独受限，避免一个长字段把整个 metadata 拖没。
func adminChildCompositeFits(key string, value interface{}) bool {
	if strings.EqualFold(key, "metadata") {
		return true
	}
	switch value.(type) {
	case map[string]interface{}, []interface{}:
		data, err := common.Marshal(value)
		return err == nil && len(data) <= adminParamCompositeLimit
	}
	return true
}

func sanitizeAdminMetadataMap(value reflect.Value, policy adminParamPolicy, depth int) (interface{}, bool) {
	if !value.IsValid() || value.Kind() != reflect.Map || value.Type().Key().Kind() != reflect.String ||
		!policy.work.allowItems(value.Len()) {
		return nil, false
	}
	out := make(map[string]interface{})
	for _, mapKey := range sortedAdminMapKeys(value) {
		key := mapKey.String()
		if !adminParamKeyAllowed(key, policy) {
			continue
		}
		nested, ok := sanitizeAdminValue(value.MapIndex(mapKey), key, policy, depth+1)
		if !ok || !adminMetadataValueAllowed(key, nested) || !adminChildCompositeFits(key, nested) {
			continue
		}
		out[key] = nested
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func adminMetadataValueAllowed(key string, value interface{}) bool {
	switch value.(type) {
	case bool, int, int64, uint, uint64, float32, float64:
		return true
	}
	compact := compactAdminKey(key)
	if adminMetadataAllowedCompositeKeys[compact] {
		return adminMetadataNumericOrBoolTree(value)
	}
	if _, ok := value.(string); !ok {
		return false
	}
	return adminMetadataAllowedStringKeys[compact]
}

func adminMetadataNumericOrBoolTree(value interface{}) bool {
	switch typed := value.(type) {
	case bool, int, int64, uint, uint64, float32, float64:
		return true
	case []interface{}:
		for _, item := range typed {
			if !adminMetadataNumericOrBoolTree(item) {
				return false
			}
		}
		return true
	case map[string]interface{}:
		for _, item := range typed {
			if !adminMetadataNumericOrBoolTree(item) {
				return false
			}
		}
		return true
	}
	return false
}

func normalizeAdminJSONNumber(raw string) (interface{}, bool) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return nil, false
	}
	if signed, err := strconv.ParseInt(text, 10, 64); err == nil {
		if signed > adminSafeIntLimit || signed < -adminSafeIntLimit {
			return text, true
		}
		return signed, true
	}
	if unsigned, err := strconv.ParseUint(text, 10, 64); err == nil {
		if unsigned > uint64(adminSafeIntLimit) {
			return text, true
		}
		return int64(unsigned), true
	}
	if floatValue, err := strconv.ParseFloat(text, 64); err == nil {
		return normalizeAdminFloat(floatValue)
	}
	return text, true
}

func normalizeAdminFloat(value float64) (interface{}, bool) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return nil, false
	}
	if value == math.Trunc(value) {
		if value > float64(adminSafeIntLimit) || value < -float64(adminSafeIntLimit) {
			// 源值已经在 float64 阶段舍入过；字符串形式至少避免前端再次舍入。
			return strconv.FormatFloat(value, 'f', -1, 64), true
		}
		return int64(value), true
	}
	return value, true
}

func truncateAdminParamText(text string) string {
	count := 0
	for index := range text {
		if count == adminParamStringLimit {
			return text[:index] + "…"
		}
		count++
	}
	return text
}

// finalizeAdminRequestParams 按键名顺序装入字段，总大小（含 _truncated 标记）不超过
// adminParamTotalLimit。字段数由调用方控制，所以逐项累加大小，不反复序列化整份快照。
func finalizeAdminRequestParams(params map[string]interface{}, truncated bool) map[string]interface{} {
	if len(params) == 0 && !truncated {
		return nil
	}
	keys := make([]string, 0, len(params))
	for key := range params {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	out := make(map[string]interface{})
	size := len(`{"_truncated":true}`)
	for _, key := range keys {
		// 单项序列化为 {"key":value}：两个花括号的长度足够覆盖合并后的逗号。
		data, err := common.Marshal(map[string]interface{}{key: params[key]})
		if err != nil || size+len(data) > adminParamTotalLimit {
			truncated = true
			continue
		}
		size += len(data)
		out[key] = params[key]
	}
	if truncated {
		out["_truncated"] = true
	}
	return out
}

func mergeAdminExtraParams(params map[string]interface{}, extra map[string]json.RawMessage, work *adminParamWork) {
	if !work.allowItems(len(extra)) {
		return
	}
	policy := adminParamPolicy{knownStringsOnly: true, work: work}
	for _, mapKey := range sortedAdminMapKeys(reflect.ValueOf(extra)) {
		key := mapKey.String()
		if _, exists := params[key]; exists {
			continue
		}
		if sanitized, ok := sanitizeAdminValue(reflect.ValueOf(extra[key]), key, policy, 0); ok && adminChildCompositeFits(key, sanitized) {
			params[key] = sanitized
		}
	}
}

func mergeAdminFormParams(params map[string]interface{}, ctx *gin.Context, work *adminParamWork) {
	if ctx == nil || ctx.Request == nil || !work.allowItems(len(ctx.Request.PostForm)) {
		return
	}
	policy := adminParamPolicy{knownStringsOnly: true, work: work}
	for _, mapKey := range sortedAdminMapKeys(reflect.ValueOf(ctx.Request.PostForm)) {
		key := mapKey.String()
		values := ctx.Request.PostForm[key]
		if len(values) == 0 {
			continue
		}
		if _, exists := params[key]; exists {
			continue
		}
		value := normalizeAdminFormScalar(values[0])
		if sanitized, ok := sanitizeAdminValue(reflect.ValueOf(value), key, policy, 0); ok {
			params[key] = sanitized
		}
	}
}

// normalizeAdminFormScalar 把表单里的数字、布尔文本还原成对应类型；其余原样返回。
func normalizeAdminFormScalar(raw string) interface{} {
	value := strings.TrimSpace(raw)
	if strings.EqualFold(value, "true") {
		return true
	}
	if strings.EqualFold(value, "false") {
		return false
	}
	// 表单里的数字不需要无限长；超长值按普通字符串交给统一的大小与工作量上限处理。
	if len(value) <= adminParamFormNumberLimit {
		if _, err := strconv.ParseFloat(value, 64); err == nil {
			return json.Number(value)
		}
	}
	return raw
}
