package common

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/constant"
)

// 图片/视频"模型尺寸/参数"配置(超管在系统设置里维护,存 OptionMap 的
// ImageModelSizeConfig / VideoModelConfig 两个 JSON 键)。
//
// **sizes 只驱动前端体验区的可选值,不做后端接口校验。** 早前版本拿它当接口白名单,
// 但配置值与请求值存在语义层级错配:运营填的是档位词或宽高比("720P"/"16:9"),
// API 客户端发的是引擎真正接受的精确像素("720x1280"),纯字符串比较永远对不上,
// 合法请求被一律拒成 400。引擎自身会拒绝它不支持的尺寸,网关这层重复拦截收益极小、
// 误伤成本极高,故已移除。durations(整数秒,单位统一、不存在错配)仍作为校验来源。
//
// JSON 结构(与前端 parseImageSizeConfig / parseVideoModelConfig 对应):
//
//	Image: { "default":[...], "models": { "name": {"sizes":[],"capabilities":[]} | [sizes...] } }
//	Video: { "default": {"sizes":[],"durations":[]},
//	         "models": { "name": {"sizes":[],"durations":[],"capabilities":[]} } }
//
// 注意:default 段仅供前端兜底,后端**不**用它做校验(未配置的模型不加限制)。
//
// ── tab 子层(2026-08)──────────────────────────────────────────────────
// 一个模型常同时挂多个体验区玩法(如既文生视频又图生视频),但两个玩法的参数并不通用:
// 文生视频有尺寸/宽高比,图生视频画幅跟随输入图、只需要上传上限。改造前所有参数都只按
// 模型名存一份,结果是给一个玩法配的时长白名单会连带卡住另一个玩法的请求。
// 现在参数按 tab 分格存放:
//
//	models[name].tabs[<tab key>] = { 该 tab 用得到的字段 }
//
// 本文件所有护栏的读取优先级统一为:
//
//	tabs[PlaygroundTabForTaskType(task_type)] → 模型级 → (前端才用的)default
//
// task_type 解析不出 tab(sr / v2m / tts 等,见 constant/playground_tab.go)时跳过第一级,
// 退回模型级 —— 即改造前的语义,不会比原来更严。老配置没有 tabs 键,同样自然落到模型级。

var digitsPrefixRe = regexp.MustCompile(`^\d+`)
var pOnlyRe = regexp.MustCompile(`^\d+p$`)

// normalizeSizeToken 与前端 normalizeVideoSize 对齐:小写、去空格、分隔符统一为 x,
// 纯 "\d+p" 形态转大写(如 720p -> 720P)。图片尺寸("1024x1024")同样适用。
func normalizeSizeToken(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	v = strings.ReplaceAll(v, " ", "")
	for _, sep := range []string{"×", "✕", "╳", "*"} {
		v = strings.ReplaceAll(v, sep, "x")
	}
	if pOnlyRe.MatchString(v) {
		return strings.ToUpper(v)
	}
	return v
}

// toStringList 把 JSON 数组([]any of string/number)转成去空字符串列表。
func toStringList(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		var s string
		switch t := item.(type) {
		case string:
			s = strings.TrimSpace(t)
		case float64:
			s = strconv.FormatFloat(t, 'f', -1, 64)
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func modelEntryDurations(entry any) []string {
	if e, ok := entry.(map[string]any); ok {
		return toStringList(e["durations"])
	}
	return nil
}

// modelEntryTabDurations 取 models[name].tabs[tab].durations;无该 tab 或未配返回 nil,
// 由调用方降级到模型级。
func modelEntryTabDurations(entry any, tab string) []string {
	if tab == "" {
		return nil
	}
	e, ok := entry.(map[string]any)
	if !ok {
		return nil
	}
	tabs, ok := e["tabs"].(map[string]any)
	if !ok {
		return nil
	}
	tabEntry, ok := tabs[tab].(map[string]any)
	if !ok {
		return nil
	}
	return toStringList(tabEntry["durations"])
}

// modelsMap 从原始配置里取 models 子对象。
func modelsMap(raw string) map[string]any {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var cfg map[string]any
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return nil
	}
	models, _ := cfg["models"].(map[string]any)
	return models
}

// ---- 视频参数配置 ----

func normalizeDurationSet(list []string) []string {
	out := make([]string, 0, len(list))
	for _, d := range list {
		if t := strings.TrimSpace(d); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// durationMatches 先按 trim 后字符串精确匹配(体验区下拉即取配置原值),再退化到
// 前导整数相等(兼容 "5" / "5s" / "5秒" 与请求的整数秒),减少误拒。
func durationMatches(allowed []string, candidates []string) bool {
	for _, want := range candidates {
		w := strings.TrimSpace(want)
		if w == "" {
			continue
		}
		wi := digitsPrefixRe.FindString(w)
		for _, a := range allowed {
			if a == w {
				return true
			}
			if wi != "" && digitsPrefixRe.FindString(a) == wi {
				return true
			}
		}
	}
	return false
}

// VideoDurationsAllowedForModel 返回该模型在本次玩法(task_type → tab)下配置的允许
// 时长集及是否已配置(非空)。tab 未配则降级到模型级。
// 只看 durations——sizes 不参与后端校验(见文件头说明)。
func VideoDurationsAllowedForModel(taskType string, candidates ...string) (durations []string, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	models := modelsMap(raw)
	if models == nil {
		return nil, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		entry, ok := models[name]
		if !ok {
			continue
		}
		if d := normalizeDurationSet(modelEntryTabDurations(entry, tab)); len(d) > 0 {
			return d, true
		}
		if d := normalizeDurationSet(modelEntryDurations(entry)); len(d) > 0 {
			return d, true
		}
	}
	return nil, false
}

// IsPipelineVideoModel 该模型是否声明为「自建引擎（可编排超分/配音/插帧）」。
//
// 两段式的第二段拿的是生成段落在共享 NFS 上的产物，只有自建 gpustackplus 渠道有这条
// 物化链路；第三方渠道（豆包/Sora 等）回的是自家 URL。所以"能不能编排"等价于
// "生成段是不是自建引擎"。
//
// 判据与体验区同源（VideoModelConfig.models[name].pipeline），只是从服务端再读一次：
// 直连调用方没有前端，前端那道闸对它们不存在。
func IsPipelineVideoModel(name string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	entry, ok := modelsMap(raw)[name]
	if !ok {
		return false
	}
	obj, ok := entry.(map[string]any)
	if !ok {
		return false
	}
	flag, _ := obj["pipeline"].(bool)
	return flag
}

// ValidateVideoDurationForModel 校验视频时长:模型未配置 durations 则放行;配置了
// 则要求请求值落在允许集内。seconds 无值时跳过(无值可校验)。
// 尺寸不在此校验——运营配的档位词/宽高比与客户端发的精确像素无法字符串比较,
// 拦截只会误伤合法请求,交由引擎自行拒绝。
func ValidateVideoDurationForModel(taskType string, seconds int, secondsStr string, candidates ...string) error {
	allowedDurations, configured := VideoDurationsAllowedForModel(taskType, candidates...)
	if !configured {
		return nil
	}
	var cands []string
	if seconds > 0 {
		cands = append(cands, strconv.Itoa(seconds))
	}
	if strings.TrimSpace(secondsStr) != "" {
		cands = append(cands, secondsStr)
	}
	if len(cands) > 0 && !durationMatches(allowedDurations, cands) {
		return fmt.Errorf("模型 %s 不支持时长 %s,仅支持: %s",
			firstNonEmptyStr(candidates...), strings.Join(cands, "/"), strings.Join(allowedDurations, ", "))
	}
	return nil
}

const (
	// ImageEditImagesCeiling 图生图底图张数的内置天花板 = 自建 GPUStack 门面的
	// _TASK_INPUT_CAPS["i2i"]["image"](= nfsinput.MaxEditImageRefs)。运营配置只能
	// 收窄,不能突破它:配得更大不会让请求通过,只会把「必被门面拒」的错推迟到用户
	// 传满了才暴露。与前端 IMAGE_EDIT_IMAGES_CEILING 是同一个数,改一处要改两处。
	//
	// 9 取的是各 i2i 引擎里声明得最高的那个(SenseNova-U1),**不是**说每个模型都能吃 9 张
	// ——Qwen-Image-Edit-Plus 4、HunyuanImage-3 3、Boogu-Image 1。天花板只保证
	// 「能力最强的模型不被网关卡住」,具体每个模型开几张由运营按模型配置,见
	// ImageMaxEditImagesForModel。
	ImageEditImagesCeiling = 9
)

// ImageMaxEditImagesForModel 返回该图片模型允许的底图张数上限,以及运营是否配了它。
//
// **只读 tab 级 models[name].tabs[image2image].maxEditImages**,没有模型级/default 回落:
// 底图张数只在「图生图」一个玩法下有意义,而调用方永远知道自己在处理 i2i(端点就是
// /v1/images/edits),不存在「解析不出 tab 只能回落模型级」的场景。前端同样是 tab-only
// (getMaxEditImagesForModel),recomputeModelLevel 也跳过它 —— 写/读/parse 三处口径一致。
//
// **未配置时返回 configured=false,调用方不得自行套用前端那个内置默认 3**:
// 3 是体验区 UI 开几个槽位的产品选择,不是接口契约。直连 /v1/images/edits 在改造前
// 一直允许到门面上限 5 张,拿 UI 默认值去收紧它会打断存量调用方 —— 与本文件开头
// 「未配置的模型不加限制」是同一条原则。要让某个模型的接口收到 3 张,去体验区管理里
// 把它填成 3。
func ImageMaxEditImagesForModel(candidates ...string) (maxImages int, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["ImageModelSizeConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Models map[string]struct {
			Tabs map[string]struct {
				MaxEditImages *int `json:"maxEditImages"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType("i2i")
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		t, ok := m.Tabs[tab]
		if !ok || t.MaxEditImages == nil {
			continue
		}
		v := *t.MaxEditImages
		if v > ImageEditImagesCeiling {
			v = ImageEditImagesCeiling
		}
		// 0 在别的 int 字段里是「不限」,这里不成立:底图是图生图的唯一视觉输入。
		// 前端同样把 0 抬回 1(getMaxEditImagesForModel),两边保持一致。
		if v < 1 {
			v = 1
		}
		return v, true
	}
	return 0, false
}

// ValidateImageEditCountForModel 校验底图张数:运营没配该模型则放行(既有行为,
// 上限仍由渠道自身兜底,如 gpustackplus 的 nfsinput.MaxImageRefs)。
func ValidateImageEditCountForModel(count int, candidates ...string) error {
	maxImages, configured := ImageMaxEditImagesForModel(candidates...)
	if !configured {
		return nil
	}
	if count > maxImages {
		return fmt.Errorf("模型 %s 图生图最多支持 %d 张底图,当前 %d 张",
			firstNonEmptyStr(candidates...), maxImages, count)
	}
	return nil
}

// playgroundConfigKeys 是四份体验区模型配置的 option 键。查候选集要全扫:模型属于哪个
// 大类由它配在哪份里决定,调用方(relay 适配器)并不知道。
var playgroundConfigKeys = []string{
	"ImageModelSizeConfig",
	"VideoModelConfig",
	"AudioModelConfig",
	"MusicModelConfig",
}

// PlaygroundTaskTypeCandidates 返回该模型在体验区配置里「声明服务」的 task_type 候选集
// (已排序去重);模型未配进任何一份配置时返回 nil。
//
// 为什么需要它:玩法是**请求**的属性,不是**模型**的属性。一个部署同时服务文生/图生/
// 首尾帧是我们期望的部署形态(省显存),这时模型名里不可能编码出"这一次是哪种玩法"——
// 靠名字里的 token 猜(见 gpustackplus.inferTaskType)本质上是把 GPUStack 的部署命名
// 当成了跨系统 API 契约,而部署名是运营随手起的,没有任何地方能强制。
//
// 候选集把范围先框住(该模型只可能是这几种玩法),再由请求的输入形态收敛到一个。
//
// 取值规则,逐个 tab:
//   - tabs[x].taskType 显式声明了 → 只取它(用于收敛一个 tab 内部的多个 task_type,
//     如关键帧格声明本模型是 flf2v 还是 i2v);
//   - 否则 → 取该 tab 覆盖的全部 task_type(见 constant.PlaygroundTaskTypesForTab)。
func PlaygroundTaskTypeCandidates(candidates ...string) []string {
	set := map[string]struct{}{}
	OptionMapRWMutex.RLock()
	raws := make([]string, 0, len(playgroundConfigKeys))
	for _, key := range playgroundConfigKeys {
		raws = append(raws, OptionMap[key])
	}
	OptionMapRWMutex.RUnlock()

	for _, raw := range raws {
		models := modelsMap(raw)
		if models == nil {
			continue
		}
		for _, name := range candidates {
			entry, ok := models[strings.TrimSpace(name)]
			if !ok {
				continue
			}
			e, ok := entry.(map[string]any)
			if !ok {
				continue
			}
			tabs, ok := e["tabs"].(map[string]any)
			if !ok {
				continue
			}
			for tabKey, tabEntry := range tabs {
				if te, ok := tabEntry.(map[string]any); ok {
					if declared, ok := te["taskType"].(string); ok && strings.TrimSpace(declared) != "" {
						set[strings.ToLower(strings.TrimSpace(declared))] = struct{}{}
						continue
					}
				}
				for _, tt := range constant.PlaygroundTaskTypesForTab(tabKey) {
					set[tt] = struct{}{}
				}
			}
		}
	}
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for tt := range set {
		out = append(out, tt)
	}
	sort.Strings(out)
	return out
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return "model"
}

// 语音引擎族标识。与视频/音乐侧同一套理由:同一个体验区玩法下可以挂多个引擎的模型,
// 而它们能吃的参数不同,必须能区分。
//
// IndexTTS-2.5 相对 2 是**能力超集**(IndexTTS25Adapter 继承 IndexTTS2Adapter):情感参数
// 全部继承,另有 speed(0.5~2.0 原生语速)、extra_params.lang、
// extra_params.text_normalization 三项 2 不支持。给 2 发这三个不会报错,只会被忽略,
// 但体验区不该给用户展示一个在当前模型上无效的控件。
//
// lang 的取值范围别照抄 tokenizer 里那张表:前 99 项与 Whisper 的语种表逐字同序,
// 是拿来即用的,不是 TTS 实测能力;模型卡只声明 5 种。体验区下拉只放逐条实测过的
// (见 web 侧 AUDIO_TTS25_LANGUAGES)。引擎仍接受任意合法值,API 直连不受限制。
const AudioEngineIndexTTS25 = "indextts2.5"

// AudioEngineBreeze 是 Breeze TTS 2 的引擎族标识。与 IndexTTS-2.5 同一套理由:
// 它跑在自己的独立引擎上,参考音契约(必须 ref_audio + ref_text 成对)和
// vLLM-Omni / IndexTTS 都不同,故必须能按配置声明区分。
//
// 名字兜底见 task/gpustackplus.IsBreezeTTSModel;这里是**声明优先**的那条路。
const AudioEngineBreeze = "breeze"

// AudioEngineFamilyForModel 返回该语音模型声明的引擎族
// (AudioModelConfig.models[name].engine),未声明返回空串。
//
// 判据是**配置声明而非模型名 substring** —— 前端拿对外模型名、后端拿渠道重定向后的
// 上游名,靠名字判断两边必然分叉(见 VideoEngineFamilyForModel 的注释)。
func AudioEngineFamilyForModel(candidates ...string) string {
	OptionMapRWMutex.RLock()
	raw := OptionMap["AudioModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var cfg struct {
		Models map[string]struct {
			Engine string `json:"engine"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return ""
	}
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if e := strings.ToLower(strings.TrimSpace(m.Engine)); e != "" {
			return e
		}
	}
	return ""
}

// AudioMaxCharsForModel 返回该模型合成文本的字数上限(0=不限制)及是否配置了 AudioModelConfig。
// 优先 tab 级,其次模型级,再次全局 default;都无返回 configured=false。
// 注:语音四个玩法共用 task_type=tts,解析不出 tab,实际总是走模型级(见 constant/playground_tab.go)。
func AudioMaxCharsForModel(taskType string, candidates ...string) (maxChars int, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["AudioModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			MaxChars *int `json:"maxChars"`
		} `json:"default"`
		Models map[string]struct {
			MaxChars *int `json:"maxChars"`
			Tabs     map[string]struct {
				MaxChars *int `json:"maxChars"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.MaxChars != nil {
			return *t.MaxChars, true
		}
		if m.MaxChars != nil {
			return *m.MaxChars, true
		}
	}
	if cfg.Default.MaxChars != nil {
		return *cfg.Default.MaxChars, true
	}
	return 0, false
}

// EngineAudioOutputFormats 是自部署语音引擎(vLLM-Omni)真正能编码的音频容器集合。
//
// 与引擎的 SUPPORTED_AUDIO_FORMATS(entrypoints/openai/protocol/audio.py)保持同集合:
// 引擎的 OpenAICreateSpeechRequest.response_format 就是这份名单的 Literal,多报一种
// (历史白名单里的 aac/m4a/ogg)在引擎侧是 422,客户端拿到的不是"参数不受支持"而是
// pydantic 校验错。所以网关这层的可选项必须由这里收口,而不是各自维护一张更宽的表。
var EngineAudioOutputFormats = []string{"wav", "mp3", "flac", "opus", "pcm"}

// audioOutputFormatSet 是 EngineAudioOutputFormats 的查表形式。
var audioOutputFormatSet = func() map[string]bool {
	out := make(map[string]bool, len(EngineAudioOutputFormats))
	for _, f := range EngineAudioOutputFormats {
		out[f] = true
	}
	return out
}()

// AudioOutputFormatsForModel 返回该模型允许的音频产物容器(小写、去重、按引擎能力收口)。
//
// 配置位置为 AudioModelConfig:models[name].audioFormats,其次 default.audioFormats。
// **未配置时返回引擎能力全集** —— 缺省即"引擎能出什么就允许什么",不需要运营先填配置
// 才能用 mp3;配置只用于按模型收紧(某个模型只想对外给 wav 时)。
// 语音四个玩法共用 task_type=tts,解析不出 tab,故只支持模型级与全局默认两级,
// 与 AudioMaxCharsForModel 的说明一致。
//
// 返回的 (formats, configured):configured 表示调用方是否显式声明过。
func AudioOutputFormatsForModel(candidates ...string) ([]string, bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["AudioModelConfig"]
	OptionMapRWMutex.RUnlock()

	var declared []string
	configured := false
	if strings.TrimSpace(raw) != "" {
		var cfg struct {
			Default struct {
				AudioFormats []string `json:"audioFormats"`
			} `json:"default"`
			Models map[string]struct {
				AudioFormats []string `json:"audioFormats"`
			} `json:"models"`
		}
		if err := UnmarshalJsonStr(raw, &cfg); err == nil {
			for _, name := range candidates {
				name = strings.TrimSpace(name)
				if name == "" {
					continue
				}
				if m, ok := cfg.Models[name]; ok && len(m.AudioFormats) > 0 {
					declared = m.AudioFormats
					configured = true
					break
				}
			}
			if !configured && len(cfg.Default.AudioFormats) > 0 {
				declared = cfg.Default.AudioFormats
				configured = true
			}
		}
	}
	if !configured {
		return append([]string(nil), EngineAudioOutputFormats...), false
	}

	seen := make(map[string]bool, len(declared))
	out := make([]string, 0, len(declared))
	for _, f := range declared {
		f = strings.ToLower(strings.TrimSpace(f))
		if f == "" || seen[f] || !audioOutputFormatSet[f] {
			continue
		}
		seen[f] = true
		out = append(out, f)
	}
	if len(out) == 0 {
		// 配了但全是引擎不识别的值(写错/历史遗留):回落到引擎能力,别把模型打成不可用。
		SysLog(fmt.Sprintf("AudioModelConfig audioFormats=%v 与引擎能力 %v 无交集,回落到引擎全集",
			declared, EngineAudioOutputFormats))
		return append([]string(nil), EngineAudioOutputFormats...), true
	}
	return out, true
}

// CheckAudioOutputFormatForModel 归一化并校验请求的音频产物容器。
//
// 返回归一化后的格式(未传时为空串,表示交给引擎默认=wav);不合法返回带可选项的 error。
// 同步口(/v1/audio/speech)与任务口(/v1/videos, task_type=tts)共用这一份判断,
// 避免两条链路对同一个模型给出不同的可选项。
func CheckAudioOutputFormatForModel(format string, candidates ...string) (string, error) {
	f := strings.ToLower(strings.TrimSpace(format))
	if f == "" {
		return "", nil
	}
	allowed, _ := AudioOutputFormatsForModel(candidates...)
	for _, ok := range allowed {
		if f == ok {
			return f, nil
		}
	}
	return "", fmt.Errorf("模型 %s 不支持 response_format=%s(允许:%s)",
		firstNonEmptyStr(candidates...), f, strings.Join(allowed, "/"))
}

// ValidateAudioTextForModel 校验合成文本长度:未配置或上限=0 放行;否则要求字符数不超过上限。
// 按 rune 计数(与前端 text.length 对中文一致)。
func ValidateAudioTextForModel(taskType, text string, candidates ...string) error {
	maxChars, configured := AudioMaxCharsForModel(taskType, candidates...)
	if !configured || maxChars <= 0 {
		return nil
	}
	if n := len([]rune(text)); n > maxChars {
		return fmt.Errorf("模型 %s 合成文本超过字数上限 %d(当前 %d)",
			firstNonEmptyStr(candidates...), maxChars, n)
	}
	return nil
}

// VideoMaxInputBytesForModel 返回该视频模型输入文件大小上限(字节;0=不限)及是否已配置。
// 优先 tab 级,其次模型级,再次全局 default。适用于吃上传的能力(i2v/flf2v/s2v/sr/vace/v2a),
// 服务端物化时兜底(前端限制可被直连绕过)。
func VideoMaxInputBytesForModel(taskType string, candidates ...string) (maxBytes int64, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			MaxInputMB *int `json:"maxInputMB"`
		} `json:"default"`
		Models map[string]struct {
			MaxInputMB *int `json:"maxInputMB"`
			Tabs       map[string]struct {
				MaxInputMB *int `json:"maxInputMB"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.MaxInputMB != nil {
			return int64(*t.MaxInputMB) * 1024 * 1024, true
		}
		if m.MaxInputMB != nil {
			return int64(*m.MaxInputMB) * 1024 * 1024, true
		}
	}
	if cfg.Default.MaxInputMB != nil {
		return int64(*cfg.Default.MaxInputMB) * 1024 * 1024, true
	}
	return 0, false
}

// VideoMaxAudioSecForModel 返回该视频模型驱动音频的时长上限(秒;0=不限)及是否已配置。
// 优先按模型,其次全局 default。与 maxInputMB 是两个正交的轴:1 MB 的 mp3 可能有 60 秒,
// 10 MB 的 wav 可能只有 10 秒,体积上限挡不住时长。
//
// 它只对数字人(s2v)有实际意义:该任务的输出时长 = min(驱动音频时长, video_duration,
// 参考视频时长),引擎不读 target_video_length。音频越长生成越久,过长会让引擎 OOM 或
// 长时间占卡,故需要这道闸门。
//
// 本值同时是两处的来源:物化层按音频真实时长拒绝超限输入(newVideoMaterializer),
// 以及请求体里下发给引擎的 video_duration 上限(buildRequest 的 s2v 分支)——一个配置
// 管两头,避免"放行了却被引擎截断"。
func VideoMaxAudioSecForModel(taskType string, candidates ...string) (maxSec float64, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			MaxAudioSec *float64 `json:"maxAudioSec"`
		} `json:"default"`
		Models map[string]struct {
			MaxAudioSec *float64 `json:"maxAudioSec"`
			Tabs        map[string]struct {
				MaxAudioSec *float64 `json:"maxAudioSec"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.MaxAudioSec != nil {
			return *t.MaxAudioSec, true
		}
		if m.MaxAudioSec != nil {
			return *m.MaxAudioSec, true
		}
	}
	if cfg.Default.MaxAudioSec != nil {
		return *cfg.Default.MaxAudioSec, true
	}
	return 0, false
}

// 引擎族标识:自建视频链路上不同引擎对参数的读法差别很大(帧数约定、时长字段、
// 画布推导),必须能在 adaptor 里区分。已知值见下方常量。
const VideoEngineMinimaxH3 = "minimax-h3"

// SenseNova-Realita:音频驱动数字人。它额外要求逐段 motion segments/source_fps,
// 并且超过 maxAudioSec 的驱动音频按产品约定截断到上限,而不是直接拒绝。
const VideoEngineSenseNovaRealita = "sensenova-realita"

// LTX-2.5:24fps + 8k+1 帧栅格,时长走顶层 num_frames。与 wan 的 4n+1 @16fps
// (target_video_length)、H3 的 17n+5 @24fps(extra_params.duration)都不同。
// 整形逻辑见 relay/channel/task/gpustackplus/ltx25.go。
const VideoEngineLTX25 = "ltx-2.5"

// MAGI-2（vLLM-Omni Magi2VideoPipeline）。官方协议形状走 Ark v3 兼容层，字段整形与
// 自建能力门在 GPUStackPlus 适配器的 magi2.go。取值必须与前端
// playgroundAdmin.constants.js 的 VIDEO_ENGINE_MAGI2 一致。
const VideoEngineMagi2 = "magi-2"

// VideoEngineFamilyForModel 返回该模型声明的引擎族(VideoModelConfig.models[name].engine),
// 未声明返回空串。
//
// **判据必须是配置声明,不能用模型名 substring** —— 这条是踩过的坑:前端拿到的是对外
// 模型名、后端拿到的是渠道重定向后的上游名,靠名字判断两边必然分叉(同 tabs[x].taskType
// 那次改造的教训,见 web/classic/src/constants/videoPlayground.constants.js 的注释)。
// 所以这里接受多个候选名(公开名 + 上游名),任一命中即可。
//
// 与 inferTaskType 里的 fl2va/ref2va 名字分支是两回事,别混淆:那条只服务「没配进体验区
// 的纯直连模型」的兜底推断,配了体验区的根本走不到。引擎族则是**每次请求都要知道**的,
// 不能靠兜底。
//
// 注意本函数是**模型级**,没有 tab 层:一个部署跑的是哪个引擎与用户选哪个玩法无关。
func VideoEngineFamilyForModel(candidates ...string) string {
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var cfg struct {
		Models map[string]struct {
			Engine string `json:"engine"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return ""
	}
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if e := strings.ToLower(strings.TrimSpace(m.Engine)); e != "" {
			return e
		}
	}
	return ""
}

// VideoInferenceStepsForModel 返回该模型声明的采样步数
// (VideoModelConfig.models[name].defaultSteps),未声明或非正数返回 0。
//
// 存在的理由是蒸馏模型:同一个引擎族下,基座与蒸馏版的标定步数可以差一个数量级
// (H3 基座 20 步,Turbo8 蒸馏版 8 步)。而引擎族是**每次请求都要下发的**整形依据 ——
// 蒸馏模型必须照样声明 engine 才能拿到时长下发、17n+5 帧栅格、aspect_ratio 归一和那道
// 时长白名单加固,于是它也一并吃到引擎族的默认步数。步数若只能按引擎族给一个常量,
// 结局是二选一:要么声明 engine 让蒸馏版被强塞 20 步(速度优势全丢,还会跑到远超标定
// 步数导致画面劣化),要么不声明 engine 换取实例侧 deploy-config 的 8 步生效、代价是
// 上面那四项整形全部失效。所以步数必须与引擎族正交,单独按模型配。
//
// 与 engine 同为**模型级**,没有 tab 层:部署跑多少步与用户选哪个玩法无关。
func VideoInferenceStepsForModel(candidates ...string) int {
	OptionMapRWMutex.RLock()
	raw := OptionMap["VideoModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0
	}
	var cfg struct {
		Models map[string]struct {
			DefaultSteps *int `json:"defaultSteps"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0
	}
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if m.DefaultSteps != nil && *m.DefaultSteps > 0 {
			return *m.DefaultSteps
		}
	}
	return 0
}

// AudioRefAudioMaxBytesForModel 返回该模型参考音大小上限(字节;0=不限制)及是否已配置。
// 优先 tab 级,其次模型级,再次全局 default。用于服务端物化参考音时兜底(前端上传限制可被直连绕过)。
// 注:语音四个玩法共用 task_type=tts,解析不出 tab,实际总是走模型级。
func AudioRefAudioMaxBytesForModel(taskType string, candidates ...string) (maxBytes int64, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["AudioModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			RefAudioMaxMB *int `json:"refAudioMaxMB"`
		} `json:"default"`
		Models map[string]struct {
			RefAudioMaxMB *int `json:"refAudioMaxMB"`
			Tabs          map[string]struct {
				RefAudioMaxMB *int `json:"refAudioMaxMB"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.RefAudioMaxMB != nil {
			return int64(*t.RefAudioMaxMB) * 1024 * 1024, true
		}
		if m.RefAudioMaxMB != nil {
			return int64(*m.RefAudioMaxMB) * 1024 * 1024, true
		}
	}
	if cfg.Default.RefAudioMaxMB != nil {
		return int64(*cfg.Default.RefAudioMaxMB) * 1024 * 1024, true
	}
	return 0, false
}

// ---- 音乐参数配置(ACE-Step 等文生音乐引擎,存 OptionMap 的 MusicModelConfig 键) ----
//
// JSON 结构(与前端 parseMusicModelConfig 对应):
//
//	Music: { "default": {"maxChars":int,"refAudioMaxMB":int},
//	         "models": { "name": {"capabilities":[],"maxChars":int,"refAudioMaxMB":int} } }
//
// capabilities ∈ 文生音乐(t2m)/音乐改编(cover)/音乐重绘(repaint),供前端体验区按能力过滤模型 + tab。

// 音乐引擎族标识。与视频侧同一套理由:不同引擎读参数的方式差别很大,必须能在
// 请求整形时区分。
//
// 为什么音乐侧也需要这个:体验区的音乐引擎此前**按 tab 硬编码**
// (MUSIC_MODES[mode].engine,「文生音乐」恒为 acestep),而一个 tab 完全可以挂多个
// 引擎的模型。MiniMax-Music3 同样是文生音乐,挂上去就会走 ACE-Step 分支,拿到
// lyrics/thinking/batch_size 这些它不认的键,而它必需的 instructions 一个都不下发 ——
// 引擎侧直接 400("requires 'instructions' describing the music")。
// 引擎族必须跟模型走,不能跟 tab 走。
const MusicEngineMinimaxMusic3 = "minimax-music3"

// MusicEngineAceMusic = "ace-music" —— ACE-Music-V1-Flash(vLLM-Omni 的
// ace_music_flash 适配器)。
//
// 它与 MiniMax-Music3 共用同一套 vLLM-Omni 音乐契约:描述 → instructions、
// 歌词 → input(顶层 prompt)、task_type 改写成 tts 走 /v1/tasks/audio/。
// 请求整形、字数校验、聚合增强都能沿用 Music3 那条路。**唯一必须按引擎族
// 分开的是纯器乐**:ACE-Music 支持(引擎用 input 里的 [Instrumental] 标记),
// Music3 不支持(实测只出碎片)。所以"是不是 vLLM-Omni 音乐引擎"用
// IsVllmOmniMusicFamily 判,单看 Music3 的地方(器乐闸)仍用 IsMusic3GeneratingModel。
const MusicEngineAceMusic = "ace-music"

// MusicInstrumentalLyrics 是 ACE-Music 在歌词位(顶层 prompt)表示纯器乐的占位标记。
// 兼容层、聚合增强的预算校验和引擎输入必须使用同一个值。
const MusicInstrumentalLyrics = "[Instrumental]"

// IsVllmOmniMusicFamily 引擎族是不是 vLLM-Omni 音乐引擎(MiniMax-Music3 / ACE-Music)。
func IsVllmOmniMusicFamily(family string) bool {
	return family == MusicEngineMinimaxMusic3 || family == MusicEngineAceMusic
}

// MusicEngineYue2 = "yue2" —— GPUStack 内置的 YuE2 后端(部署名习惯写 music2),
// 与 ACE-Step 共用同一扇音乐门(task_type t2m/cover → kind "music"),但参数面是它自己的:
//
//	顶层 prompt        = 风格描述(流派/乐器/人声/氛围)
//	metadata.lyrics    = 歌词(留空 = 纯器乐)
//	metadata.cot       = 曲式规划 full(规划乐谱)/ melody(只留旋律)/ off;t2m 默认 full,
//	                     cover 默认 melody
//	metadata.abc       = 交回渲染的 ABC 乐谱(t2m 专用;cover 的谱由引擎从参考音扒出来)
//	metadata.seed      = 可复现
//
// 它**没有** audio_duration / bpm / key_scale / vocal_language / guidance_scale /
// inference_steps 这些 ACE-Step 字段 —— 引擎对未知键是"忽略"而不是报错,所以判错引擎族
// 不会炸,只是那一排控件全成了假开关;反过来它真正的 cot/abc 两个位在 ACE-Step 那套
// 控件里无处可放。这就是它必须是一代独立引擎族的理由。
const MusicEngineYue2 = "yue2"

// MusicEngineFamilyForModel 返回该音乐模型声明的引擎族
// (MusicModelConfig.models[name].engine),未声明返回空串(= 沿用 tab 的默认引擎)。
//
// 判据与 VideoEngineFamilyForModel 一致:**配置声明,不是模型名 substring** ——
// 前端拿对外模型名、后端拿渠道重定向后的上游名,靠名字判断两边必然分叉,所以接受
// 多个候选名,任一命中即可。同样是模型级、没有 tab 层。
func MusicEngineFamilyForModel(candidates ...string) string {
	OptionMapRWMutex.RLock()
	raw := OptionMap["MusicModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var cfg struct {
		Models map[string]struct {
			Engine string `json:"engine"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return ""
	}
	for _, name := range candidates {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if e := strings.ToLower(strings.TrimSpace(m.Engine)); e != "" {
			return e
		}
	}
	return ""
}

// musicCapabilityRepaint 「音乐重绘」的能力标签名(= constant.MusicCapabilities 的第三项,
// 中文即值)。起个名字是为了让下面那条校验读起来是"拒重绘",而不是一串魔法字符串。
const musicCapabilityRepaint = "音乐重绘"

// isYue2EngineFamily 引擎族标识是否指 YuE2。
//
// 运营可能写 yue2 / YuE2 / yu-e2 / yu_e2 —— 与 service 里判断 ACE-Step 那套同一容忍度:
// 判错的代价是校验不生效(保存放行一个体验区根本提交不了的配置),而且不报错。
func isYue2EngineFamily(family string) bool {
	s := strings.ToLower(strings.TrimSpace(family))
	s = strings.NewReplacer("-", "", "_", "", " ", "").Replace(s)
	return s == "yue2"
}

// ValidateMusicModelConfig 保存「音乐模型配置」之前的防呆。
//
// 目前只有一条规则,但它是静默出错那类里最贵的一条:模型声明成 YuE2 却同时挂进
// 「音乐重绘」时,体验区照常给出重绘控件(区间、模式、强度),用户填完点提交才拿到 400
// —— 因为 YuE2 没有局部重绘(见 MusicEngineYue2)。在保存时拦住,比等用户踩到便宜得多。
//
// 判据同时看 tab 声明与 capabilities 两处:管理页会两边同步写,但直连 API 可以只写一处,
// 而体验区的模型过滤读的是 capabilities、任务提交读的是 tab —— 只查一处就会漏掉另一条
// 入口造出来的坏配置。
//
// 顺带拒绝非法 JSON:这份配置解析失败时,各处读取一律回落到默认值(模型从体验区消失、
// 引擎族判定失效),而保存这一刻是唯一能把它变成一句人话报错的时候。
func ValidateMusicModelConfig(raw string) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var cfg struct {
		Models map[string]struct {
			Engine       string         `json:"engine"`
			Capabilities []string       `json:"capabilities"`
			Tabs         map[string]any `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return fmt.Errorf("音乐模型配置不是合法的 JSON:%v", err)
	}
	for name, m := range cfg.Models {
		if !isYue2EngineFamily(m.Engine) {
			continue
		}
		_, hasRepaintTab := m.Tabs["repaint"]
		hasRepaintCap := false
		for _, c := range m.Capabilities {
			if strings.TrimSpace(c) == musicCapabilityRepaint {
				hasRepaintCap = true
				break
			}
		}
		if hasRepaintTab || hasRepaintCap {
			return fmt.Errorf("模型 %s 声明为 YuE2 引擎族，但 YuE2 没有音乐重绘能力：请把它从「音乐重绘」里摘掉（或取消勾选该能力）后再保存", name)
		}
	}
	return nil
}

// MusicMaxCharsForModel 返回该音乐模型歌词/描述文本的字数上限(0=不限制)及是否配置了 MusicModelConfig。
// 优先 tab 级,其次模型级,再次全局 default;都无返回 configured=false。
func MusicMaxCharsForModel(taskType string, candidates ...string) (maxChars int, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["MusicModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			MaxChars *int `json:"maxChars"`
		} `json:"default"`
		Models map[string]struct {
			MaxChars *int `json:"maxChars"`
			Tabs     map[string]struct {
				MaxChars *int `json:"maxChars"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.MaxChars != nil {
			return *t.MaxChars, true
		}
		if m.MaxChars != nil {
			return *m.MaxChars, true
		}
	}
	if cfg.Default.MaxChars != nil {
		return *cfg.Default.MaxChars, true
	}
	return 0, false
}

// ValidateMusicTextForModel 校验歌词/描述文本长度:未配置或上限=0 放行;否则要求字符数不超过上限。
// 按 rune 计数(与前端 text.length 对中文一致)。
func ValidateMusicTextForModel(taskType, text string, candidates ...string) error {
	maxChars, configured := MusicMaxCharsForModel(taskType, candidates...)
	if !configured || maxChars <= 0 {
		return nil
	}
	if n := len([]rune(text)); n > maxChars {
		return fmt.Errorf("模型 %s 文本超过字数上限 %d(当前 %d)",
			firstNonEmptyStr(candidates...), maxChars, n)
	}
	return nil
}

// MiniMax-Music3 的联合 prompt 预算,来自 checkpoint 自身而不是运营配置。
//
// 引擎把 caption 和歌词**拼成一条 prompt** 再编码,超了就整条拒:
//
//	prompt = build_prompt(request.instructions, request.input)
//	if len(tokenizer.encode(prompt)) > MAX_PROMPT_TOKENS:  # 5000
//	    raise ValueError("... Shorten the caption or the lyrics.")
//
// 所以它和 MusicModelConfig.maxChars 是**两种不同形状的约束**:后者按字段、
// 按字符,前者是两个字段合起来按 token。用 maxChars 去卡 Music3 会同时错在
// 单位、粒度和量级上 —— 实测运营配的 600 字符会把官方推荐的结构化 caption
// (README:250-450 英文词)直接挡掉,而引擎本身能吃下 3268 字符的 caption。
//
// 换算依据(用该 checkpoint 自带 tokenizer 实测):中文歌词最密,1.27 字符/token;
// 中文描述 1.48;英文描述 4.77。取最密的中文,5000 字符 ≈ 3937 token,连同
// build_prompt 的框架 token 仍稳在 5000 以内;而任何非中文文本只会更省。
// 因此用一个语言无关的 5000 字符联合上限近似它,不必在网关侧引入 tokenizer。
const music3JointPromptMaxChars = 5000

// ValidateMusic3JointPrompt 校验 Music3 的 caption + 歌词联合长度。
//
// 单独存在而不是并进 ValidateMusicTextForModel:后者是「逐字段、可运营配置」
// 的闸,这条是「联合、由 checkpoint 决定」的闸,两者会同时生效且含义不同。
// 混在一起会让运营以为调 maxChars 就能放开 Music3,而实际放不开。
//
// 参数对应引擎的 build_prompt(instructions, input):caption 是
// metadata.instructions,**歌词是顶层 prompt**(门面把它映射到 input)。
// 不是 metadata.lyrics —— 那个键会被透传,但引擎 schema 里没有它,到了就丢,
// 计进预算只会凭空拒掉合法请求。
func ValidateMusic3JointPrompt(caption, lyricsFromPrompt, modelName string) error {
	n := len([]rune(caption)) + len([]rune(lyricsFromPrompt))
	if n <= music3JointPromptMaxChars {
		return nil
	}
	return fmt.Errorf("模型 %s 的描述与歌词合计 %d 字,超过上限 %d 字:请缩短描述或歌词",
		modelName, n, music3JointPromptMaxChars)
}

// Music3CaptionBudget 返回在给定歌词下,描述(caption)还能用多少字符。
//
// 聚合增强要用它做两件事:把"还剩多少字"作为事实告诉改写模型,以及写完回填前再
// 核一次。两者缺一都会浪费一次 LLM 调用 —— 超预算的请求在**适配器**才被拒
// (ValidateMusic3JointPrompt),而那时增强的钱已经花了,客户拿到的是一个 400。
//
// 返回值可能为负(歌词本身就超预算),调用方按"没有余量"处理。
func Music3CaptionBudget(lyrics string) int {
	return music3JointPromptMaxChars - len([]rune(lyrics))
}

// MusicRefAudioMaxBytesForModel 返回该音乐模型参考音/源音大小上限(字节;0=不限制)及是否已配置。
// 优先 tab 级,其次模型级,再次全局 default。用于 cover/repaint/svs 服务端物化时兜底
// (前端上传限制可被直连绕过)。
func MusicRefAudioMaxBytesForModel(taskType string, candidates ...string) (maxBytes int64, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["MusicModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			RefAudioMaxMB *int `json:"refAudioMaxMB"`
		} `json:"default"`
		Models map[string]struct {
			RefAudioMaxMB *int `json:"refAudioMaxMB"`
			Tabs          map[string]struct {
				RefAudioMaxMB *int `json:"refAudioMaxMB"`
			} `json:"tabs"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	tab := constant.PlaygroundTabForTaskType(taskType)
	for _, name := range candidates {
		m, ok := cfg.Models[name]
		if !ok {
			continue
		}
		if t, ok := m.Tabs[tab]; tab != "" && ok && t.RefAudioMaxMB != nil {
			return int64(*t.RefAudioMaxMB) * 1024 * 1024, true
		}
		if m.RefAudioMaxMB != nil {
			return int64(*m.RefAudioMaxMB) * 1024 * 1024, true
		}
	}
	if cfg.Default.RefAudioMaxMB != nil {
		return int64(*cfg.Default.RefAudioMaxMB) * 1024 * 1024, true
	}
	return 0, false
}

// MusicVideoMaxBytesForModel 返回该音乐模型视频输入大小上限(字节;0=不限制)及是否已配置。
// 优先按模型,其次全局 default。用于 AudioX 视频→音乐(v2m/tv2m)服务端物化
// 时兜底——这些模型归「音乐」大类,其视频上限配在 MusicModelConfig.videoMaxMB(而非
// VideoModelConfig),直连 /pg/videos 也走这里,防绕过。
// 注:v2a(视频配乐)已改判视频大类,走 VideoMaxInputBytesForModel,不经此处。
func MusicVideoMaxBytesForModel(candidates ...string) (maxBytes int64, configured bool) {
	OptionMapRWMutex.RLock()
	raw := OptionMap["MusicModelConfig"]
	OptionMapRWMutex.RUnlock()
	if strings.TrimSpace(raw) == "" {
		return 0, false
	}
	var cfg struct {
		Default struct {
			VideoMaxMB *int `json:"videoMaxMB"`
		} `json:"default"`
		Models map[string]struct {
			VideoMaxMB *int `json:"videoMaxMB"`
		} `json:"models"`
	}
	if err := UnmarshalJsonStr(raw, &cfg); err != nil {
		return 0, false
	}
	for _, name := range candidates {
		if m, ok := cfg.Models[name]; ok && m.VideoMaxMB != nil {
			return int64(*m.VideoMaxMB) * 1024 * 1024, true
		}
	}
	if cfg.Default.VideoMaxMB != nil {
		return int64(*cfg.Default.VideoMaxMB) * 1024 * 1024, true
	}
	return 0, false
}

var wxhRe = regexp.MustCompile(`^(\d+)x(\d+)$`)

// DimsFromSize 解析 "WxH"(容忍 × ✕ * 等分隔符与空格)为像素宽高;无法解析
// (如 "720P"、空串)返回 ok=false。用于把用户选的绝对尺寸透传给引擎,而不是
// 只保留宽高比——否则引擎会按 aspect_ratio 的离散分辨率表出固定尺寸,忽略用户选择。
func DimsFromSize(size string) (w, h int, ok bool) {
	m := wxhRe.FindStringSubmatch(normalizeSizeToken(size))
	if m == nil {
		return 0, 0, false
	}
	w, _ = strconv.Atoi(m[1])
	h, _ = strconv.Atoi(m[2])
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	return w, h, true
}

// SizeShortEdge 取一个 size 所表达的**输出短边**像素;取不到返回 0。
//
// 认两种形态:
//   - 档位词:`\d+p`(数字就是短边,480P/768P/1080P),以及 2K / 4K —— 按消费端通行
//     口径取 QHD 2560x1440、UHD 3840x2160 的短边(1440 / 2160)。
//   - 像素串:"WxH" → min(W, H)。
//
// 存在的理由是编排层要**比较两个尺寸**(客户端要的最终档 vs 生成段实际出的档),
// 而那两种形态都会真实出现在 body["size"] 上。
//
// ⚠️ 档位词→短边这张表另有两份同口径的副本:relay/channel/task/gpustackplus 的
// h3ShortEdgeFromSizeToken(只认档位词、不认像素串,所以不能反过来复用这一份),
// 以及前端 videoPlayground.constants.js 的 videoSizeShortEdge。三处漂移都不报错,
// 只会静默选错起步档 —— 改这里必须同时看那两处。
func SizeShortEdge(size string) int {
	v := strings.ToLower(strings.TrimSpace(size))
	if v == "" {
		return 0
	}
	switch v {
	case "2k":
		return 1440
	case "4k":
		return 2160
	}
	if strings.HasSuffix(v, "p") {
		n, err := strconv.Atoi(strings.TrimSuffix(v, "p"))
		if err != nil || n <= 0 {
			return 0
		}
		return n
	}
	if w, h, ok := DimsFromSize(size); ok {
		if w < h {
			return w
		}
		return h
	}
	return 0
}

// AspectRatioFromSize 把 "WxH" 化简为 "W:H"(约分);无法解析(如 "720P")返回空串。
func AspectRatioFromSize(size string) string {
	m := wxhRe.FindStringSubmatch(normalizeSizeToken(size))
	if m == nil {
		return ""
	}
	w, _ := strconv.Atoi(m[1])
	h, _ := strconv.Atoi(m[2])
	if w <= 0 || h <= 0 {
		return ""
	}
	g := w
	for b := h; b != 0; {
		g, b = b, g%b
	}
	return fmt.Sprintf("%d:%d", w/g, h/g)
}

var aspectRatioRe = regexp.MustCompile(`^(\d+):(\d+)$`)

// NormalizeAspectRatio 去除比例串中的空格，得到规范 "a:b"（如 "16 : 9" → "16:9"）。
// 判断(IsAspectRatio)与向上游转发必须共用它，避免"通过判断的值"与"实际发出的值"不一致。
func NormalizeAspectRatio(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), " ", "")
}

// IsAspectRatio 判断字符串是否为纯 "a:b" 宽高比格式(a、b 为正整数)。
// 用于区分"宽高比"与"精确像素(WxH)"两种尺寸输入。
func IsAspectRatio(s string) bool {
	m := aspectRatioRe.FindStringSubmatch(NormalizeAspectRatio(s))
	if m == nil {
		return false
	}
	return m[1] != "0" && m[2] != "0"
}

// h3NamedAspectRatioValues 是 H3 认的十一个具名宽高比(t2va 只收这十一个,其余引擎直接 400)。
// 与 relay/channel/task/gpustackplus 的 h3NamedAspectRatios 逐项一致 —— 改一处要改两处,
// 那边的测试会比对两份列表,漂移了测试会红。
// 来源:`vllm-omni-pika` 的 `minimax_h3/preprocessing.py:73-85`(与官方 `buckets.yaml` 一致)。
var h3NamedAspectRatioValues = map[string]float64{
	"21:9": 21.0 / 9.0,
	"16:9": 16.0 / 9.0,
	"3:2":  3.0 / 2.0,
	"4:3":  4.0 / 3.0,
	"5:4":  5.0 / 4.0,
	"1:1":  1.0,
	"4:5":  4.0 / 5.0,
	"3:4":  3.0 / 4.0,
	"2:3":  2.0 / 3.0,
	"9:16": 9.0 / 16.0,
	"9:21": 9.0 / 21.0,
}

// H3NamedAspectRatioNames 返回 H3 认的具名宽高比(已排序),供比对引擎侧列表是否漂移。
func H3NamedAspectRatioNames() []string {
	out := make([]string, 0, len(h3NamedAspectRatioValues))
	for name := range h3NamedAspectRatioValues {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// NearestH3AspectRatio 把宽×高映射到最近的 H3 具名宽高比(按宽高比的对数距离比较)。
//
// 只用来补救「客户给了像素串、但生成段的 size 被档位词覆盖掉了」的情况:像素串的宽高比
// 不能原样下发(832x480 约分成 26:15,H3 不认),必须落到具名值上。客户显式给的宽高比
// 不经过这里。宽或高不合法时返回空串。平局按名字排序决定,结果确定。
func NearestH3AspectRatio(w, h int) string {
	if w <= 0 || h <= 0 {
		return ""
	}
	target := math.Log(float64(w) / float64(h))
	best, bestDist := "", math.Inf(1)
	for name, v := range h3NamedAspectRatioValues {
		d := math.Abs(math.Log(v) - target)
		if d < bestDist || (d == bestDist && name < best) {
			best, bestDist = name, d
		}
	}
	return best
}

// ---- 模态归属 ----

// mediaKindKeys 体验区四份配置各自对应的模态。
var mediaKindKeys = []struct {
	key  string
	kind string
}{
	{"ImageModelSizeConfig", "image"},
	{"VideoModelConfig", "video"},
	{"AudioModelConfig", "audio"},
	{"MusicModelConfig", "music"},
}

// MediaModelKinds 返回该模型在体验区配置里出现过的模态(image / video / audio / music),
// 顺序固定;哪儿都没配时返回 nil。
//
// # 为什么需要它
//
// 能力目录要把一个模型归到 generate_image / generate_video / generate_speech /
// generate_music 里的一个。`supported_endpoint_types` 给不出这个信息 —— 语音、音乐、
// 视频这三类在这套部署上**走的是同一条 /v1/videos 任务接口**,端点类型全是同一个,
// 按端点归类会把 tts 模型报成视频模型。运营配置的这四份表才是"这个模型被配来干什么"
// 的事实来源(它们同时决定体验区给哪些模型开哪些 tab)。
//
// 一个模型可以同时出现在多份表里(同一个 checkpoint 既配文生图又配图生图),所以返回集合
// 而不是单个值;调用方按自己的优先级挑。
func MediaModelKinds(modelName string) []string {
	name := strings.TrimSpace(modelName)
	if name == "" {
		return nil
	}
	OptionMapRWMutex.RLock()
	raws := make([]string, len(mediaKindKeys))
	for i, item := range mediaKindKeys {
		raws[i] = OptionMap[item.key]
	}
	OptionMapRWMutex.RUnlock()

	var kinds []string
	for i, item := range mediaKindKeys {
		models := modelsMap(raws[i])
		if models == nil {
			continue
		}
		if _, ok := models[name]; !ok {
			continue
		}
		kinds = append(kinds, item.kind)
	}
	return kinds
}
