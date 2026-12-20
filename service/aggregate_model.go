package service

import (
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

// 聚合模型的「干跑校验」(dry-run):不真的生成,只把配置放到当前站点的模型/分组/能力
// 现状里对一遍。
//
// 为什么需要它,以及为什么它不与体验区重叠 —— 体验区能验证的是**效果**(模板写得好不好、
// 出来的片子行不行),验证不了**配置**:三段模型名能不能路由、分组继承出来是谁、超分模型
// 到底有没有超分能力、图片类型误配了超分段。这些恰恰是这套配置最容易错的地方,而且
// **全都不报错** —— 错了只会在真实调用时失败,或者更糟:静默少跑一段、默默出差档。
//
// 所以这里只做零成本的静态校验(不消耗 GPU、不计费、秒回),效果验证交给体验区。

// AggregateCheckLevel 单项校验结论。
const (
	AggregateCheckOK    = "ok"
	AggregateCheckWarn  = "warn"
	AggregateCheckError = "error"
)

// srCapability 视频超分能力标签。
//
// **是中文字面量,不是 "sr"**:能力标签在 VideoModelConfig 里就是以中文存的
// (web/classic/src/constants/videoPlayground.constants.js 的 VIDEO_SR_CAPABILITY,
// sr 只是体验区 tab 的键名)。写成 "sr" 会让校验对任何模型都报「不支持超分」,
// 而且是那种"看起来在工作"的错误。
const srCapability = "视频超分"

// trimNonEmpty 逐项去空白并丢掉空串。运营手工编辑 JSON 时的多余空格不该变成校验失败。
func trimNonEmpty(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// AggregateCheck 一条校验结果。
type AggregateCheck struct {
	Key     string `json:"key"`
	Level   string `json:"level"`
	Message string `json:"message"`
}

// AggregateDryRunResult 一个聚合模型的完整校验结论。
type AggregateDryRunResult struct {
	Name string `json:"name"`
	// Groups 该聚合模型最终生效的可用分组(已把"留空继承"解析成具体值),
	// 让运营看到继承结果而不是一片空白。
	Groups    []string         `json:"groups"`
	Inherited bool             `json:"groups_inherited"`
	Checks    []AggregateCheck `json:"checks"`
	// Billable 本流水线会产生几笔计费。分段计费下客户账单会出现这些模型名,
	// 运营配置时就该知道,而不是等客户来问。
	Billable []string `json:"billable_models"`
	Passed   bool     `json:"passed"`
}

// modelFacts 从定价缓存取一个模型的现状(是否可路由、可用分组、能力标签)。
// GetPricing 的数据源是 abilities,所以"在里面"等价于"当前有启用的渠道能接它"。
func modelFacts(name string) (exists bool, groups []string, caps []string) {
	name = strings.TrimSpace(name)
	if name == "" {
		return false, nil, nil
	}
	for _, p := range model.GetPricing() {
		if p.ModelName == name {
			return true, p.EnableGroup, p.CapabilityTags
		}
	}
	return false, nil, nil
}

// 测试接缝:model.GetPricing 是包级函数,没有真实 DB 时无法构造"模型存在"的场景,
// 而恰恰是存在时的那些校验(超分能力、分组继承、分组不一致)最有价值。
// 手法与 relay/task_media_offload.go 的 defaultUploader 一致。
var (
	currentModelFacts = modelFacts
	pricingLoaded     = func() bool { return len(model.GetPricing()) > 0 }
)

// unknownLevel 决定「查不到这个模型」该报成什么级别。
//
// 定价缓存为空时(DB 不可达 / abilities 查询失败 / 站点确实一个模型都没配),
// **查不到 ≠ 不存在** —— 此时把每一段都判成"没有可用渠道"会给运营一屏红色误报,
// 让人去改一份本来没问题的配置。降级为 warn 并说明"无法校验",比自信地报错有用。
func unknownLevel() string {
	if pricingLoaded() {
		return AggregateCheckError
	}
	return AggregateCheckWarn
}

// unknownSuffix 缓存不可用时追加的说明,避免运营把"没校验成"当成"配错了"。
func unknownSuffix() string {
	if pricingLoaded() {
		return ""
	}
	return "(注意:当前定价缓存为空,无法确认模型是否真的不可用,请稍后重试)"
}

// modeUsesMaxOutputTokens 这些模式读 max_output_tokens(显式发输出上限)。
//
// h3_image_pe 不读:它的产物是一份短 JSON,官方 PE 提示词里也没给输出预算的余地。
func modeUsesMaxOutputTokens(mode string) bool {
	switch mode {
	case common.EnhanceModeSingleCall, common.EnhanceModeQwenPE, common.EnhanceModeText:
		return true
	}
	return false
}

// knownReasoningEffort 上游认得的思考档位。只用来提示拼错，不作为拒绝依据 ——
// 值本身原样透传,上游将来加了新档位不该被我们的白名单挡住。
var knownReasoningEffort = map[string]bool{"none": true, "low": true, "medium": true, "high": true}

// DryRunAggregateModel 校验单个聚合模型配置。peers 为同一份配置里的其它模型名,用于查重。
func DryRunAggregateModel(m *common.AggregateModel, peers map[string]int) *AggregateDryRunResult {
	res := &AggregateDryRunResult{Name: strings.TrimSpace(m.Name)}
	add := func(key, level, format string, args ...any) {
		res.Checks = append(res.Checks, AggregateCheck{
			Key: key, Level: level, Message: fmt.Sprintf(format, args...),
		})
	}

	// —— 1. 基本形态 ——
	if res.Name == "" {
		add("name", AggregateCheckError, "模型名不能为空")
	} else if peers[res.Name] > 1 {
		add("name", AggregateCheckError, "配置里存在同名聚合模型 %q", res.Name)
	} else if exists, _, _ := currentModelFacts(res.Name); exists {
		// 与真实模型重名会造成路由歧义:同一个名字既指向渠道又指向流水线。
		add("name", AggregateCheckError,
			"模型名 %q 与已有的真实模型重名,会造成路由歧义,请换一个名字", res.Name)
	} else {
		add("name", AggregateCheckOK, "模型名可用")
	}

	switch m.Type {
	case "image", "video", "music":
	default:
		add("type", AggregateCheckError, "type 必须是 image / video / music,当前为 %q", m.Type)
	}
	// 音乐聚合支持 vLLM-Omni 音乐族(MiniMax-Music3 / ACE-Music)与 ACE-Step。
	//
	// 同一个「文生音乐」能力标签下挂着两种引擎,它们在统一任务契约里的字段语义正好相反:
	//   MiniMax-Music3 : 顶层 prompt = 歌词,metadata.instructions = 曲风描述
	//   ACE-Step       : 顶层 prompt = 曲风描述,metadata.lyrics = 歌词
	// 增强按引擎族决定改写哪个字段、用哪份模板。指错引擎时增强会写进对方不读的字段,
	// 花掉一次 LLM 调用、描述一个字没动,全程不报错 —— 所以这里必须拦住。
	if m.Type == "music" {
		family := common.MusicEngineFamilyForModel(m.Generate.Model)
		switch {
		case family == "":
			// 未声明不等于错:运行时按模型名兜底(service.IsVllmOmniMusicGeneratingModel 等),
			// 而出厂配置里的 minimax-music3 在刚部署的站点上通常还没声明过 ——
			// 把它报成 error 会让每条出厂配置在面板上是红的。
			add("generate", AggregateCheckWarn,
				"音乐聚合的生成段模型 %q 未在「音乐模型配置」里声明引擎族:运行时只能按"+
					"模型名猜是 MiniMax-Music3、ACE-Music 还是 ACE-Step;建议声明上(engine 写 "+
					"minimax-music3、ace-music 或 acestep),避免换了对外名之后判错 —— 各引擎的字段"+
					"语义相反(描述与歌词互换),判错的表现是增强写进引擎不读的字段,且不报错",
				strings.TrimSpace(m.Generate.Model))
		case !common.IsVllmOmniMusicFamily(family) && !isAceStepEngineFamily(family):
			add("generate", AggregateCheckError,
				"音乐聚合目前只支持 MiniMax-Music3 / ACE-Music 与 ACE-Step,生成段模型 %q 声明的引擎族是 %q:"+
					"前者的描述在 metadata.instructions、歌词在 prompt,后者的描述在 prompt、"+
					"歌词在 metadata.lyrics,两者相反,接错增强会写到引擎不读的字段(且不报错)",
				strings.TrimSpace(m.Generate.Model), family)
		}
		if m.Upscale != nil {
			add("upscale", AggregateCheckError, "音乐类型不支持超分段,请删除该段")
		}
		for _, key := range []string{"prompt", "instructions", "metadata"} {
			if _, has := m.Generate.Overrides[key]; has {
				add("generate", AggregateCheckError,
					"音乐聚合的 generate.overrides 不允许覆盖 %q:它是增强要读写的字段,"+
						"覆盖之后增强与生成段看到的不是同一份内容", key)
			}
		}
	}

	// prompt_optimizer 由**客户请求**控制(见 middleware.takePromptOptimizer):
	// 写进 overrides 会被当成客户传值吞掉,还会让 enhance_source 记成 client ——
	// 配置的人以为自己在设默认值,实际什么都没发生。与类型无关,所以放在类型分支之外。
	if _, has := m.Generate.Overrides["prompt_optimizer"]; has {
		add("generate", AggregateCheckWarn,
			"generate.overrides 里的 prompt_optimizer 不会生效:该字段由客户请求控制,"+
				"写在 overrides 会被当成客户传值;要固定行为请用 prompt_enhance.enabled + lock_enabled")
	}
	// —— 2. 生成段 ——
	genModel := strings.TrimSpace(m.Generate.Model)
	genExists, genGroups, _ := currentModelFacts(genModel)
	if genModel == "" {
		add("generate", AggregateCheckError, "必须指定生成段模型")
	} else if !genExists {
		add("generate", unknownLevel(),
			"生成段模型 %q 当前没有可用渠道(不在启用的 abilities 里),调用会失败%s",
			genModel, unknownSuffix())
	} else {
		add("generate", AggregateCheckOK, "生成段模型 %q 可路由", genModel)
		res.Billable = append(res.Billable, genModel)
	}
	genFacts := []generateModelFact{{Model: genModel, Exists: genExists, Groups: genGroups}}

	// —— 2b. 按玩法分派(generate.task_models) ——
	//
	// 每个 value 都要过一遍和「生成段」**同一套**检查:能不能路由、要不要计入 Billable。
	// 少查一个的后果是配置页一路绿灯,而客户切到那个玩法才失败 —— 而且失败信息来自
	// 渠道层,说不清是"这个玩法没部署"还是"你没权限"。
	if len(m.Generate.TaskModels) > 0 {
		covered := make(map[string]bool, len(m.Generate.TaskModels))
		// 两个玩法落到同一个模型时，Billable 只记一次 —— 客户的账单上是一笔，
		// 配置页上也就该是一行。
		billed := map[string]bool{genModel: true}
		for _, rawKey := range sortedKeys(m.Generate.TaskModels) {
			value := strings.TrimSpace(m.Generate.TaskModels[rawKey])
			// **严格五个 key，别名不算。** 运行时的 key 是"归一后的门面玩法"，
			// 写 `r2v` 这个同义写法不会命中任何一个请求，而且不报错 ——
			// 正是这套校验要消灭的那类静默失效。
			key := strings.ToLower(strings.TrimSpace(rawKey))
			if !common.IsFacadeTaskTypeKey(key) {
				// key 拼错时**运行时静默不命中**(每个请求都回落默认段),而配置页上
				// 看不出来。必须报错,不是提示。
				add("task_models", AggregateCheckError,
					"task_models 的 key %q 不是门面 task_type(只支持 %s),这个玩法永远不会命中,请求会回落到 generate.model %q",
					rawKey, strings.Join(common.FacadeTaskTypeKeys(), " / "), genModel)
				continue
			}
			if covered[key] {
				add("task_models", AggregateCheckWarn,
					"task_models 里 %q 与另一个写法归一后都是 %s,只会生效一个", rawKey, key)
			}
			covered[key] = true
			switch {
			case value == "":
				add("task_models", AggregateCheckError,
					"task_models[%s] 为空:这个玩法会回落到 generate.model %q,若它不在对应分区,引擎会拒", key, genModel)
			case peers[value] > 0:
				// 聚合名没有渠道 ability,原样发给上游等于发一个不存在的模型。
				add("task_models", AggregateCheckError,
					"task_models[%s]=%q 是同一份配置里的聚合模型:聚合名没有渠道 ability,不能当生成段,请填具体的模型名",
					key, value)
			case value == genModel:
				// 与默认段相同:已经查过、也已经在 Billable 里了。
			default:
				exists, groups, _ := currentModelFacts(value)
				if !exists {
					add("task_models", unknownLevel(),
						"task_models[%s]=%q 当前没有可用渠道(不在启用的 abilities 里),这个玩法的调用会失败%s",
						key, value, unknownSuffix())
					continue
				}
				add("task_models", AggregateCheckOK, "玩法 %s → %s 可路由", key, value)
				if !billed[value] {
					billed[value] = true
					res.Billable = append(res.Billable, value)
				}
				genFacts = append(genFacts, generateModelFact{Model: value, TaskType: key, Exists: true, Groups: groups})
			}
		}
		// 覆盖不全不是错(回落默认段是合法配置),但**必须说出来**:没覆盖的玩法会落到
		// generate.model 上,而那个模型未必在对应分区。
		var uncovered []string
		for _, key := range common.FacadeTaskTypeKeys() {
			if !covered[key] {
				uncovered = append(uncovered, key)
			}
		}
		if len(uncovered) > 0 {
			add("task_models", AggregateCheckWarn,
				"task_models 未覆盖 %s:这些玩法会回落到 generate.model %q,若它不在对应分区,引擎会拒",
				strings.Join(uncovered, " / "), genModel)
		}
	}

	// —— 3. 分组:留空继承**全部生成段**的分组交集 ——
	// 逐项 trim,与本函数对其它运营输入(Name / 三个 Model / Target)的处理一致。
	// 配置目前仍是手工编辑的 JSON,`["default "]` 这样的多余空格会让比对失配,
	// 报出一条 error 级别的"该分组无可用渠道" —— 而空格在渲染后的消息里看不见,
	// 运营只会照着错误的方向去查渠道配置。
	res.Groups = trimNonEmpty(m.Groups)
	if len(res.Groups) == 0 {
		res.Inherited = true
		if !pricingLoaded() {
			// 缓存为空时 genGroups 必然是 nil,此时"每个分组都不可用"不是一个发现,
			// 而是"我们什么都不知道"。照常判定会把每个显式配了分组的模型都标红,
			// 正是 unknownLevel() 要避免的那种误报 —— 只不过这条判定不经过它,
			// 所以必须在这里单独挡一次(见 TestDryRunGroupCheckDegradesWhenPricingUnavailable)。
			add("groups", AggregateCheckWarn,
				"当前定价缓存为空,无法校验分组与生成段模型的一致性,请稍后重试")
		} else if inherited, constrained := intersectGroupSets(genFacts); len(inherited) > 0 {
			res.Groups = inherited
			add("groups", AggregateCheckOK, "未指定分组,继承生成段模型的可用分组:%s",
				strings.Join(res.Groups, ", "))
		} else if !constrained {
			// 每个生成段的可用分组都查不到（缓存里没有 EnableGroup）。这不是"交集为空"，
			// 而是"没有依据"—— 和上面缓存为空那条同一个口径：没有依据就什么都不判。
		} else {
			// **交集为空必须报错。** 留空 groups 在运行时等价于"不额外限制"
			// (AllowsGroups 对空列表直接放行),若不在这里拦下,配置页会显示一份
			// 人畜无害的配置,而按玩法分派到的那几个 checkpoint 根本没有共同分组 ——
			// 客户能调进来,某个玩法必然失败,且错误来自渠道层。
			add("groups", AggregateCheckError,
				"留空 groups 时按「全部生成段都有渠道的分组」继承,而这几个模型没有共同分组(%s):客户会在某些玩法上必然失败。请显式配置 groups,或让它们在同一个分组里都有渠道",
				describeModelGroups(genFacts))
		}
	} else if !pricingLoaded() {
		add("groups", AggregateCheckWarn,
			"当前定价缓存为空,无法校验分组与生成段模型的一致性,请稍后重试")
	} else {
		// 聚合模型开放的分组必须是**每一个**生成段模型都能用的,否则客户能调进来、
		// 内部某一段却没渠道。按玩法分派之后这条更容易踩:帧族在 default、参考族在
		// ref 的站点上,一个两边都开放的分组等于有一半玩法跑不通。
		var problems []string
		for _, fact := range genFacts {
			if !fact.Exists {
				continue
			}
			var missing []string
			for _, g := range res.Groups {
				if !common.StringsContains(fact.Groups, g) {
					missing = append(missing, g)
				}
			}
			if len(missing) > 0 {
				problems = append(problems, fmt.Sprintf("分组 %s 下生成段模型 %q%s 无可用渠道",
					strings.Join(missing, ", "), fact.Model, fact.Label()))
			}
		}
		if len(problems) > 0 {
			add("groups", AggregateCheckError, "%s,这些分组的客户调用会失败",
				strings.Join(problems, ";"))
		} else {
			add("groups", AggregateCheckOK, "分组配置与生成段模型一致")
		}
	}

	// —— 4. 提示词增强段 ——
	if !m.PromptEnhance.IsEnabled() {
		// 关掉不是错,但要明确告诉运营"这段不会跑":否则配了 model/mode 却看不到增强效果,
		// 会当成 bug 去查增强模型。
		if m.PromptEnhance == nil {
			// 整段没配:别把"没配"说成"锁了",运营会去翻 lock_enabled 而找不到问题。
			add("prompt_enhance", AggregateCheckOK, "未配置提示词增强段:客户原始输入直接进生成段")
		} else {
			msg := "提示词增强默认关闭:客户原始输入直接进生成段,不调用增强模型,也不产生额外延迟与费用"
			if m.PromptEnhance.AllowsClientOverride() {
				msg += ";客户仍可在请求体顶层传 prompt_optimizer:true 打开(与 MiniMax 官方同名字段)"
			} else {
				msg += ";已锁定(lock_enabled),客户传 prompt_optimizer 也不会生效"
			}
			add("prompt_enhance", AggregateCheckOK, "%s", msg)
		}
	}
	if m.PromptEnhance.IsEnabled() {
		enhModel := strings.TrimSpace(m.PromptEnhance.Model)

		// mode 拼错时运行时**静默退回 text**(EnhanceMode 的取值规则)。
		// 那是安全的一侧,但配置的人要的是 singlecall —— 他看不到任何异常,
		// 只会觉得"增强好像没起作用"。这里必须把它说出来。
		//
		// 已删除的 "ir" 也会落进这一支:那正是我们想要的 —— 存量配置里
		// 写着 ir 的,应该被明确告知它已经不存在了,而不是静默跑 text。
		if rawMode := strings.TrimSpace(m.PromptEnhance.Mode); rawMode != "" &&
			!strings.EqualFold(rawMode, common.EnhanceModeText) &&
			!strings.EqualFold(rawMode, common.EnhanceModeSingleCall) &&
			!strings.EqualFold(rawMode, common.EnhanceModeQwenPE) &&
			!strings.EqualFold(rawMode, common.EnhanceModeH3ImagePE) {
			add("enhance_mode", AggregateCheckWarn,
				"增强模式 %q 不认识(只支持 %q / %q / %q / %q),运行时会按 %q 处理"+
					"(\"ir\" 模式已删除:上游废弃了那套架构,见 service/h3v20/README.md)",
				rawMode, common.EnhanceModeText,
				common.EnhanceModeSingleCall, common.EnhanceModeQwenPE,
				common.EnhanceModeH3ImagePE, common.EnhanceModeText)
		}
		// 认这两个模式：h3_image_pe（图片官方 PE）与 singlecall（H3 视频 Context-IR）。
		// 视频那条同样是「档位决定效果」的模式 —— 关思考时首帧只写
		// "as shown in <Picture 1>"，开思考才会逐个元素清点。出厂默认就给它配了 low，
		// 这里若还按「只有 h3_image_pe 能用」报警，运营每配一次就看到一条假的忽略提示。
		// reasoning_effort 四个模式都认(2026-11-21 扩到 text / qwen_pe):text 走音乐
		// caption、qwen_pe 走图片编辑 PE,两条都改成"档位优先于布尔 thinking"。所以这里
		// 不再有"当前模式会忽略"这一支 —— 只剩"拼错了"要提示。
		if effort := strings.TrimSpace(m.PromptEnhance.ReasoningEffort); effort != "" {
			if !knownReasoningEffort[strings.ToLower(effort)] {
				// 档位是**原样透传**给上游的，拼错不会被我们拦下 —— 上游要么报错、
				// 要么当默认处理，两种都看不出是配置写错了。
				add("reasoning_effort", AggregateCheckWarn,
					"reasoning_effort=%q 不是已知档位（none / low / medium / high），会原样透传给上游，请确认上游认识它",
					effort)
			}
		}
		// 附录是**自由字符串**：内置名拼错（slide-design / slideDesign / slide_desgin）
		// 会把字面量当自定义附录塞进系统提示词，不报错、也不打日志 —— 模型于是连着
		// 一段无意义的英文跑完，看起来像"增强没生效"。这里把两种拼错分开说：
		// 一眼像名字的（短、无空格、字母数字与 - _）当作内置名拼错；其余当自定义文本放行。
		if raw := strings.TrimSpace(m.PromptEnhance.Appendix); raw != "" {
			_, preset, known := lookupPromptAppendix(raw)
			switch {
			case !known && looksLikeAppendixName(raw):
				add("enhance_appendix", AggregateCheckWarn,
					"appendix=%q 不像内置名（可用 %q / %q），会按自定义文本原样追加进系统提示词；"+
						"若是想引用内置清单，名字写错了",
					raw, AppendixSlideDesign, AppendixSlideCutout)
			case known:
				if want := preset.mode; want != m.PromptEnhance.EnhanceMode() {
					add("enhance_appendix", AggregateCheckWarn,
						"appendix=%q 是为 %q 写的，当前模式是 %q：两种协议要求不同（H3 要 expanded_caption，"+
							"Qwen 要 rewritten_prompt/wh_ratio），配错会让改写产物取不到字段、两轮重修后静默降级",
						raw, want, m.PromptEnhance.EnhanceMode())
				}
			}
		}
		// 附录只在两个官方 PE 模式里被拼进提示词；text / singlecall 读了也不生效。
		if strings.TrimSpace(m.PromptEnhance.Appendix) != "" && !common.EnhanceModeUsesAppendix(m.PromptEnhance.EnhanceMode()) {
			add("enhance_appendix", AggregateCheckWarn,
				"只有 h3_image_pe / qwen_pe 会追加 appendix，当前模式 %q 会忽略它",
				m.PromptEnhance.EnhanceMode())
		}
		// 输出上限**只有 singlecall 读**：别的模式配了也不生效，先说出来再谈数值 ——
		// 否则运营会为一个根本不生效的字段调半天（h3_image_pe 填 1024 会收到
		// "建议至少 8192"，可那个值压根不会发出去）。
		if n := m.PromptEnhance.MaxOutputTokens; n != 0 {
			if !modeUsesMaxOutputTokens(m.PromptEnhance.EnhanceMode()) {
				add("max_output_tokens", AggregateCheckWarn,
					"只有 singlecall / qwen_pe / text 使用 max_output_tokens，当前模式会忽略")
			} else if n < 0 {
				// 负数会被当成"未配置"（用内置默认 8192），这个静默行为要说出来。
				add("max_output_tokens", AggregateCheckWarn,
					"max_output_tokens=%d 为负数，按未配置处理（用内置默认 %d）", n, singleCallMaxOutputTokens)
			} else if n < 2048 {
				add("max_output_tokens", AggregateCheckWarn,
					"max_output_tokens=%d 偏小：思考 token 也算在这个上限里，长篇分镜会被截断；建议至少 8192", n)
			}
		}
		if m.PromptEnhance.EnhanceMode() == common.EnhanceModeQwenPE ||
			m.PromptEnhance.EnhanceMode() == common.EnhanceModeH3ImagePE {
			mode := m.PromptEnhance.EnhanceMode()
			// PE 模式使用内置提示词,不读 system_prompt;产物(改写 + 画幅)只对图片有意义。
			if strings.TrimSpace(m.PromptEnhance.SystemPrompt) != "" {
				add("enhance_mode", AggregateCheckWarn,
					"mode=%s 时不使用 system_prompt(使用内置 PE 提示词)", mode)
			}
			if m.Type != "image" {
				add("enhance_mode", AggregateCheckError,
					"mode=%s 只适用于图片聚合(type=image),当前 type=%q", mode, m.Type)
			}
			if mode == common.EnhanceModeH3ImagePE &&
				m.PromptEnhance.TimeoutSeconds > 0 && m.PromptEnhance.TimeoutSeconds < 60 {
				add("enhance_timeout", AggregateCheckWarn,
					"timeout_seconds=%d 偏小,h3_image_pe 很可能重修前超时;建议至少 60 秒,默认 120 秒",
					m.PromptEnhance.TimeoutSeconds)
			}
		}
		if m.PromptEnhance.EnhanceMode() == common.EnhanceModeSingleCall &&
			strings.TrimSpace(m.PromptEnhance.SystemPrompt) != "" {
			// singlecall 用的是移植自上游的内置编译器提示词
			// (service/h3v20/),不读 system_prompt。配了却不生效而不说,
			// 运营会对着一份一个字都没被用到的模板调半天。
			add("enhance_mode", AggregateCheckWarn,
				"mode=singlecall 时不使用 system_prompt(用内置的 v20 编译器提示词);"+
					"它只在编译失败、回落 text 改写时才会被用到")
		}
		if m.PromptEnhance.EnhanceMode() == common.EnhanceModeSingleCall {
			// 预算配小了是**静默**失败:每次超时、每次回落 text,看起来像
			// "singlecall 没什么效果",实际一次都没跑成。这条判据原先只写
			// 在 ir 那一支里 —— 而 singlecall 现在是出厂默认,漏掉它等于
			// 这套"必须把静默失败说出来"的规矩只覆盖了已废弃的那条路。
			if sec := m.PromptEnhance.TimeoutSeconds; sec > 0 && sec < singleCallMinTimeoutSeconds {
				add("enhance_timeout", AggregateCheckWarn,
					"timeout_seconds=%d 偏小,singlecall 很可能每次超时并静默回落 text 改写"+
						"(看起来像「增强没效果」);预算要按「编译 + 一轮重修」留,内置默认是 %d 秒",
					sec, int(singleCallTimeout.Seconds()))
			}
		}
		if m.Type == "music" {
			// 音乐只有一个改写产物(三节 caption),没有画幅、也没有 H3 的编译事实,
			// 所以它只需要 text。选别的模式不会更糟(会回退),但也不会有任何收益,
			// 而运营会以为"我开了更强的模式"。
			if mode := m.PromptEnhance.EnhanceMode(); mode != common.EnhanceModeText {
				add("enhance_mode", AggregateCheckWarn,
					"音乐聚合只用 text 改写,%q 是为 H3 视频编译 / qwen 画幅协议设计的:"+
						"运行时它会回退到 text,不会报错,但也不会带来任何提升", mode)
			}
			if sec := m.PromptEnhance.TimeoutSeconds; sec > 0 && sec < 20 {
				// 音乐的预算上限是 30s(music3EnhanceTimeout),而 caption 的输出长度
				// 比图文改写大一个量级;配到 20s 以下很容易每次超时并静默降级。
				add("enhance_timeout", AggregateCheckWarn,
					"timeout_seconds=%d 对音乐 caption 改写偏小(250~450 词的输出),很可能每次超时并静默降级为原始描述;建议留空(默认 30 秒)", sec)
			}
		}
		// 模板：配置里写了就用配置的，没写则回落到**按生成段模型挑的内置默认**
		// (service/aggregate_enhance_template.go)。运行时的继承链就是这样,
		// 这里必须用同一个判据 —— 否则出厂配置(刻意不写 system_prompt、
		// 靠继承)会在校验页上报一个假错误。
		//
		// 这段注释以前写的是「后端读不到内置默认模板」,那在补上那一级之前
		// 是事实,现在不是了。
		// qwen_pe 自带提示词、失败也不回落 text,模板与它无关。
		if m.PromptEnhance.EnhanceMode() != common.EnhanceModeQwenPE &&
			m.PromptEnhance.EnhanceMode() != common.EnhanceModeH3ImagePE &&
			strings.TrimSpace(m.PromptEnhance.SystemPrompt) == "" &&
			DefaultEnhanceTemplate(m.Generate.Model) == "" {
			// singlecall **自带**编译器提示词(service/h3v20/),不读
			// system_prompt。缺模板时缺的只是**回落那一级** —— 编译失败时
			// 无处可退,只能用原始提示词。说成"等于增强没生效"在这里是错的,
			// 而且后果不只是措辞:报 error 会让 Passed=false,一份能正常
			// 工作的配置在面板上变红,运营最可能的动作是把 mode 改回 text。
			if mode := m.PromptEnhance.EnhanceMode(); mode == common.EnhanceModeSingleCall {
				add("enhance_template", AggregateCheckWarn,
					"未配置模板(system_prompt)且生成段模型 %s 没有内置默认模板:"+
						"mode=%s 编译成功时不受影响,但一旦编译失败就无处回落,只能用原始提示词",
					strings.TrimSpace(m.Generate.Model), mode)
			} else {
				add("enhance_template", AggregateCheckError,
					"启用了提示词增强但未配置模板(system_prompt),且生成段模型 %s "+
						"没有内置默认模板:运行时会降级为使用原始提示词,等于增强没生效",
					strings.TrimSpace(m.Generate.Model))
			}
		}
		if enhModel == "" {
			add("prompt_enhance", AggregateCheckError, "启用了提示词增强但未指定增强模型")
		} else if exists, _, _ := currentModelFacts(enhModel); !exists {
			add("prompt_enhance", unknownLevel(),
				"增强模型 %q 当前没有可用渠道,增强会失败(将降级为使用原始提示词)%s",
				enhModel, unknownSuffix())
		} else {
			add("prompt_enhance", AggregateCheckOK, "增强模型 %q 可路由", enhModel)
			if m.PromptEnhance.AllowsClientOverride() {
				add("enhance_override", AggregateCheckOK, "客户可在请求体顶层传 prompt_optimizer:false 跳过增强(与 MiniMax 官方同名);不传则按默认开启")
			} else {
				add("enhance_override", AggregateCheckOK, "已锁定增强(lock_enabled:true):客户传 prompt_optimizer 会被忽略")
			}
			res.Billable = append(res.Billable, enhModel)
			// 增强以客户身份自调用一次 /v1/chat/completions,会过令牌的模型白名单。
			// 客户令牌若开了白名单却没放行这个模型,增强每次都吃 403 并降级 ——
			// 不报错、只是增强静默失效,是最难察觉的那类失败。
			add("enhance_token_whitelist", AggregateCheckWarn,
				"增强以客户身份调用 %q:若集成方的令牌开启了模型白名单,需把该模型一并加入,否则增强会被拒并降级",
				enhModel)
		}
		// 传图两问只对图像/视频有意义:音乐没有图片输入,对音乐聚合报出来的是噪音
		// (运营会去找"怎么关掉传图",而这件事在音乐上根本不发生)。
		if m.Type != "music" {
			if !m.PromptEnhance.IsSendInputImages() {
				// 不是错误,但后果隐蔽到必须警告一次。
				add("send_input_images", AggregateCheckWarn,
					"已关闭「把输入图发给增强模型」:图生图场景下增强模型看不到底图,"+
						"会凭文字臆造描述并与底图打架(产出对着干,不是效果打折)")
			} else if enhModel != "" {
				// 开着传图就必须配一个**支持视觉**的模型。
				//
				// 这里只能提示、不能校验:全站没有任何一处声明过"某个 LLM 支不支持视觉"
				// —— CapabilityTags 是媒体玩法能力(图生视频那类),Tags 是运营手写的自由
				// 文本,都不表达多模态。硬猜模型名(带 vision/4o 就算)只会在改名换代时误判。
				//
				// 配错的表现极不显眼:多数纯文本模型收到 image_url 要么报错、要么直接忽略
				// 图片照常回一段文字 —— 后者会让增强"看起来在工作",实际退化成没有底图的
				// 纯文字臆造,正是上面那条警告描述的坏结果。
				add("enhance_vision", AggregateCheckWarn,
					"增强模型 %q 会收到输入图,请确认它**支持视觉输入**;"+
						"纯文本模型可能直接忽略图片并照常返回文字,增强会静默退化成凭空臆造",
					enhModel)
			}
		}
	}

	// —— 5. 超分段 ——
	switch {
	case m.Upscale == nil:
		if m.Type == "video" {
			add("upscale", AggregateCheckOK, "未配置超分段,产物为生成段原始分辨率")
		}
	case m.Type == "image":
		add("upscale", AggregateCheckError, "图片类型不支持超分段,请删除该段")
	case !m.Upscale.IsEnabled():
		add("upscale", AggregateCheckWarn, "超分段已停用,客户拿到的是生成段原始分辨率")
	default:
		srModel := strings.TrimSpace(m.Upscale.Model)
		exists, srGroups, caps := currentModelFacts(srModel)
		switch {
		case srModel == "":
			add("upscale", AggregateCheckError, "启用超分段但未指定超分模型")
		case !exists:
			add("upscale", unknownLevel(),
				"超分模型 %q 当前没有可用渠道,超分段会失败%s", srModel, unknownSuffix())
		case !common.StringsContains(caps, srCapability):
			add("upscale", AggregateCheckError,
				"模型 %q 没有「%s」能力,不能用作超分段", srModel, srCapability)
		default:
			add("upscale", AggregateCheckOK, "超分模型 %q 可路由且具备超分能力", srModel)
			res.Billable = append(res.Billable, srModel)
			// 内部段由我们代为调用,但仍要落到某个有渠道的分组上。
			if len(res.Groups) > 0 {
				var unreachable []string
				for _, g := range res.Groups {
					if !common.StringsContains(srGroups, g) {
						unreachable = append(unreachable, g)
					}
				}
				if len(unreachable) > 0 {
					add("upscale_groups", AggregateCheckWarn,
						"分组 %s 下超分模型 %q 无可用渠道,这些分组的超分段会失败(生成段仍会计费)",
						strings.Join(unreachable, ", "), srModel)
				}
			}
		}

		// 倍率:配了就是「固定倍率引擎」,交付短边算得出来,也就校验得出来。
		//
		// 不按模型名分叉 —— 名字推断只在没有配置的地方兜底(见 gpustackplus 的
		// inferTaskType),配置层只认字段。这几条要防的都是同一类失败:**配错了不报错**。
		// 倍率漏配或配错时,超分段提交失败,父任务降级成交付生成段成品,客户按 2K
		// 付钱拿 768P,接口一路正常。
		switch {
		case m.Upscale.SRRatio == nil:
			add("upscale_sr_ratio", AggregateCheckOK,
				"超分倍率按 4.0 下发(未配置 sr_ratio)。固定倍率引擎(如 RelayVSR_X2 只接受 2)"+
					"必须显式配置,否则超分段会失败、整单降级为生成段成品")
		case *m.Upscale.SRRatio <= 0:
			add("upscale_sr_ratio", AggregateCheckError,
				"sr_ratio 必须为正数,当前为 %g", *m.Upscale.SRRatio)
		default:
			// 生成段的尺寸来自 overrides(中间产物档位)。没配就说明它由客户请求决定,
			// 交付短边在这层算不出来 —— 不猜,直接不判。
			generateEdge := 0
			if s, ok := m.Generate.Overrides["size"].(string); ok {
				generateEdge = common.SizeShortEdge(s)
			}
			if generateEdge <= 0 {
				break
			}
			deliverable := int(float64(generateEdge) * *m.Upscale.SRRatio)
			if targetEdge := common.SizeShortEdge(m.Upscale.Target); targetEdge > deliverable {
				add("upscale_sr_ratio", AggregateCheckWarn,
					"target_size=%s(短边 %d)兑现不了:按 sr_ratio=%g、生成段短边 %d 计算,"+
						"最高交付短边 %d,客户拿到的会低于这里写的档位",
					strings.TrimSpace(m.Upscale.Target), targetEdge, *m.Upscale.SRRatio,
					generateEdge, deliverable)
			} else {
				add("upscale_sr_ratio", AggregateCheckOK,
					"固定倍率:交付短边 = 生成段短边 × sr_ratio = %d × %g = %d",
					generateEdge, *m.Upscale.SRRatio, deliverable)
			}
		}
	}

	// && 短路:Upscale 为 nil 时 IsEnabled() 已返回 false,不会解引用 Target。
	if m.Upscale.IsEnabled() && strings.TrimSpace(m.Upscale.Target) == "" {
		add("upscale_target", AggregateCheckWarn, "未指定超分目标尺寸")
	}

	res.Passed = true
	for _, ch := range res.Checks {
		if ch.Level == AggregateCheckError {
			res.Passed = false
			break
		}
	}
	return res
}

// DryRunAggregateConfig 校验整份配置(逐个模型),并做跨条目查重。
func DryRunAggregateConfig(models []*common.AggregateModel) []*AggregateDryRunResult {
	peers := make(map[string]int, len(models))
	for _, m := range models {
		if m != nil {
			peers[strings.TrimSpace(m.Name)]++
		}
	}
	out := make([]*AggregateDryRunResult, 0, len(models))
	for _, m := range models {
		if m == nil {
			continue
		}
		out = append(out, DryRunAggregateModel(m, peers))
	}
	return out
}

// generateModelFact 一条「生成段模型」的现状：谁、由哪个玩法分派到、有没有渠道、能在哪些分组用。
type generateModelFact struct {
	Model string
	// TaskType 非空表示它是 task_models 分派出来的（空 = generate.model 默认段）。
	TaskType string
	Exists   bool
	Groups   []string
}

// Label 校验消息里指认这条生成段的方式。默认段不带玩法后缀 —— 否则每条消息都拖着
// 一句"默认段"，而配置里最显眼的那个字段本来就是 generate.model。
func (f generateModelFact) Label() string {
	if f.TaskType == "" {
		return ""
	}
	return fmt.Sprintf("(task_models[%s])", f.TaskType)
}

// intersectGroupSets 所有生成段都有渠道的分组交集，顺序跟第一个模型走（稳定可读）。
//
// 第二个返回值表示"到底有没有可用的依据"：所有模型都查不到可用分组时返回 false，
// 调用方据此**不判定**（"没有依据"≠"交集为空"）。把它俩混起来会在定价缓存半可用
// 的站点上刷出一屏假的"没有共同分组"。
func intersectGroupSets(facts []generateModelFact) ([]string, bool) {
	var out []string
	seeded := false
	for _, fact := range facts {
		// 查不到 / 查不到可用分组的模型不参与交集：前者已由 unknownLevel() 单独报过，
		// 后者没有依据。让它们清空交集只会追加一条误报。
		if !fact.Exists || len(fact.Groups) == 0 {
			// 查不到的模型不参与交集：它已经由 unknownLevel() 那条单独报过了，
			// 再让它清空交集会追加一条"没有共同分组"的误报。
			continue
		}
		if !seeded {
			seeded = true
			seen := make(map[string]bool, len(fact.Groups))
			for _, g := range fact.Groups {
				if g == "" || seen[g] {
					continue
				}
				seen[g] = true
				out = append(out, g)
			}
			continue
		}
		kept := make([]string, 0, len(out))
		for _, g := range out {
			if common.StringsContains(fact.Groups, g) {
				kept = append(kept, g)
			}
		}
		out = kept
	}
	return out, seeded
}

// describeModelGroups 「模型名 → 可用分组」的可读清单，用于交集为空时的报错。
func describeModelGroups(facts []generateModelFact) string {
	parts := make([]string, 0, len(facts))
	for _, fact := range facts {
		if !fact.Exists {
			continue
		}
		groups := "无"
		if len(fact.Groups) > 0 {
			groups = strings.Join(fact.Groups, ", ")
		}
		parts = append(parts, fmt.Sprintf("%s%s: %s", fact.Model, fact.Label(), groups))
	}
	return strings.Join(parts, "; ")
}

// sortedKeys map[string]string 的 key 排序视图 —— 校验消息的顺序必须稳定，
// 否则同一份配置每次保存报出的顺序都不一样，运营会以为是新问题。
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
