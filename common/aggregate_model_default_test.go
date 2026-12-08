package common

import (
	"strings"
	"testing"
)

// 出厂配置必须能被自己的解析器吃下去。看着显然,但它是**代码里的字符串字面量**,
// 编译器不校验 JSON 结构 —— 手滑少个逗号要到运行时才发现,那时的表现是
// 「聚合模型全部消失、集成方拿到 404」,日志里只有一行解析失败。
func TestDefaultAggregateModelConfigParses(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatalf("出厂配置解析失败: %v", err)
	}
	if len(items) == 0 {
		t.Fatal("出厂配置解析出 0 条")
	}
	for _, it := range items {
		if it.Name == "" {
			t.Error("有条目缺 name")
		}
		if it.Generate.Model == "" {
			t.Errorf("%s 缺生成段模型", it.Name)
		}
		if it.Type != "image" && it.Type != "video" && it.Type != "music" {
			t.Errorf("%s 的 type 非法: %q", it.Name, it.Type)
		}
	}
}

// 出厂条目不能带增强段:模板继承尚未实现,空模板会让 EnhancePrompt 静默降级 ——
// 配置上写着 enhanced、实际用原始提示词生成、且不报错。这条守的就是
// 「出厂不发一个看着开了实际没开的功能」。
//
// 等模板继承实现后,这条测试应改成「带增强的条目必须有 system_prompt」。
// hasBuiltinEnhanceTemplate 和 service.DefaultEnhanceTemplate 的判据保持一致。
//
// **不能直接 import service** —— 那会造成 common → service 的反向依赖
// （service 已经 import common）。这里只复制"哪些模型有内置模板"这一个
// 事实，而不是复制模板本身；service 那边加了新模型要记得同步这里，
// 不同步的症状是这个测试放过一个会静默降级的配置。
//
// 音乐(MiniMax-Music3)那条在 service 侧还多认一个判据:运营声明的引擎族。这里只能
// 镜像名字这一半 —— common 不能 import service(反向依赖)。副作用是"声明了别的引擎族
// 但名字里带 music3"的模型会被这里放过,而 service 那边判成不是音乐;这种配置在
// service.DryRunAggregateModel 里另有一条 error 兜着(ACE-Step 那条)。
func hasBuiltinEnhanceTemplate(generateModel string) bool {
	m := strings.ToLower(strings.TrimSpace(generateModel))
	return strings.Contains(m, "h3") || strings.Contains(m, "hailuo") ||
		strings.Contains(m, "music3") ||
		// ACE-Step 也已在 service 侧有专属模板（aggregate_enhance_music_acestep.go），
		// 判据是运营声明的引擎族；这里只能镜像名字这一半。
		strings.Contains(m, "ace-step")
}

func TestDefaultAggregateShipsNoEnhanceStageUntilTemplatesInherit(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.PromptEnhance == nil {
			continue
		}
		if !it.PromptEnhance.IsEnabled() {
			continue
		}
		// **空 system_prompt 现在是合法的**：它表示"继承内置默认"
		// （service/aggregate_enhance_template.go，按生成段模型挑）。
		// 这一级以前不存在，空模板只能 degrade，所以那时空 = 静默不增强。
		//
		// 但"能继承"是有前提的：生成段模型必须有对应的内置模板。没有的话
		// 还是会降级 —— 名字叫 enhanced、实际用原始提示词，且不报错。
		// 所以判据从"有没有写模板"改成"拿不拿得到模板"。
		// qwen_pe 自带官方提示词（service/qwenpe/），不读模板，也不回落 text。
		if it.PromptEnhance.EnhanceMode() != EnhanceModeQwenPE &&
			it.PromptEnhance.EnhanceMode() != EnhanceModeH3ImagePE &&
			it.PromptEnhance.SystemPrompt == "" && !hasBuiltinEnhanceTemplate(it.Generate.Model) {
			t.Errorf("%s 启用了增强段，既没写 system_prompt，%s 也没有内置默认模板 —— 会静默降级成不增强",
				it.Name, it.Generate.Model)
		}
		if it.PromptEnhance.Model == "" {
			t.Errorf("%s 启用了增强段却没配增强模型 —— 同样会静默降级", it.Name)
		}
	}
}

// 每一条视频聚合都必须有启用的超分段。没有超分的视频聚合等于"绕一圈还是裸模型",
// 而集成方是冲着"一个模型名拿到 2K"来的。
func TestDefaultAggregateVideoEntriesHaveUpscale(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, it := range items {
		if it.Type != "video" {
			continue
		}
		seen++
		// nil 要先拦下再 continue:IsEnabled 有 nil 接收者保护,下面取 .Model 没有。
		// t.Errorf 不中断,于是这个测试要抓的那个回归(缺超分段)反而会变成
		// 空指针 panic,把整个测试二进制打断、连带掩盖本包其余失败。
		if it.Upscale == nil || !it.Upscale.IsEnabled() {
			t.Errorf("%s 是视频聚合却没有启用的超分段", it.Name)
			continue
		}
		if it.Upscale.Model == "" || it.Upscale.Target == "" {
			t.Errorf("%s 的超分段缺 model 或 target_size", it.Name)
		}
	}
	if seen == 0 {
		t.Fatal("出厂配置里没有视频聚合;那是这份默认值存在的唯一理由")
	}
}

// 有超分段的聚合必须把生成段**钉在中间尺寸**，而且键名必须是 size。
//
// 没有这条 override 的话，客户传的 size=2K（也就是这个聚合模型名承诺的东西）
// 会原样到达生成段 —— 而自建部署的 H3 上限是 768P，请求原地失败。
//
// # 键名踩过坑
//
// 一开始写的是 `resolution`。applyAggregateExpansion 改写的是 Distribute 里
// 那份**统一任务契约**的 body（prompt/model/images/size/…），H3 也从
// body["size"] 取档位词（h3ApplyCanvas → h3ShortEdgeFromSizeToken）。
// `resolution` 在这条路上没人读 —— 覆盖静默落空，不报错。
//
// `resolution` 是官方形状那条 /v2/video_generation 上的字段名，但那条路的
// MiniMaxV2CreateConvert 跑在 Distribute 之前，自己就把它转成 size 了。
func TestDefaultAggregatePinsGenerateStageWithSizeKey(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Upscale == nil || !it.Upscale.IsEnabled() {
			// 这一支由 TestDefaultAggregateVideoEntriesHaveUpscale 守着:
			// 视频聚合必须有启用的超分段。这里不重复表达，但也不能因此
			// 让本用例在"超分段都没了"时变成空转 —— 那个组合正是
			// pipelineCannotDeliver 要防的静默降级。
			continue
		}
		ov := it.Generate.Overrides
		if ov == nil {
			t.Errorf("%s 有超分段却没有 generate.overrides —— 客户传的最终尺寸会直接打到生成段", it.Name)
			continue
		}
		if _, ok := ov["size"]; !ok {
			keys := make([]string, 0, len(ov))
			for k := range ov {
				keys = append(keys, k)
			}
			t.Errorf("%s 的 overrides 里没有 size（有的是 %v）—— 生成段读的是 body[\"size\"]，别的键没人读",
				it.Name, keys)
		}
		if _, wrong := ov["resolution"]; wrong {
			t.Errorf("%s 的 overrides 用了 resolution —— 这条路上没人读它，覆盖会静默落空", it.Name)
		}
	}
}

// **出厂配置必须真的跑编译模式**：视频（H3）是 singlecall，图片（Qwen-Image-2.1）是 qwen_pe。
//
// 这条是钉「默认值本身」的：EnhanceMode() 认不认这个模式、干跑校验放不放行，
// 都有各自的测试；唯独「出厂那几条到底配没配 mode」没人管 —— 把
// "mode" 删掉，其余测试全绿，而线上静默跑回 text 模式。
func TestDefaultConfigUsesSingleCallMode(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	if len(items) == 0 {
		t.Fatal("出厂配置是空的")
	}
	// 按名字钉住的例外。前两条是"同级模型不同协议",最后一条是**刻意不挂增强**:
	// design-layer-2 的官方模型卡写明提示词只描述整图内容、不用于控制单层语义,
	// 给它做改写等于把客户往"拆分指令"上带偏,所以 slide-layers 没有增强段。
	noEnhancement := map[string]bool{"slide-layers": true}
	nameModes := map[string]string{
		"minimax-h3-image-enhanced": EnhanceModeH3ImagePE,
		"slide-image":               EnhanceModeH3ImagePE,
		"slide-cutout":              EnhanceModeQwenPE,
	}
	for _, m := range items {
		if noEnhancement[m.Name] {
			if m.PromptEnhance != nil && m.PromptEnhance.IsEnabled() {
				t.Errorf("%s 被约定为不挂增强,却配了启用的增强段", m.Name)
			}
			continue
		}
		if m.PromptEnhance == nil {
			t.Errorf("%s 没配增强段", m.Name)
			continue
		}
		want := EnhanceModeSingleCall
		switch m.Type {
		case "image":
			// 官方 PE 协议:JSON + 画幅,产物直接决定 size
			want = EnhanceModeQwenPE
		case "music":
			// 三节纯文本 caption,没有画幅、也没有 H3 的编译事实 —— text 就是它的正确模式
			want = EnhanceModeText
		}
		if override, ok := nameModes[m.Name]; ok {
			want = override
		}
		if got := m.PromptEnhance.EnhanceMode(); got != want {
			t.Errorf("%s 的增强模式是 %q，期望 %q —— 少了它线上会静默跑回 text",
				m.Name, got, want)
		}
	}
}

func TestDefaultH3ImagePEAggregate(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if item.Name != "minimax-h3-image-enhanced" {
			continue
		}
		if item.Type != "image" || item.Generate.Model != "minimax-h3-image" {
			t.Fatalf("H3-Image PE 聚合配置不匹配: %+v", item)
		}
		if item.PromptEnhance.EnhanceMode() != EnhanceModeH3ImagePE ||
			item.PromptEnhance.Model != "qwen3.8-flash-fp8" ||
			item.PromptEnhance.ReasoningEffort != "low" {
			t.Fatalf("H3-Image PE 增强配置不匹配: %+v", item.PromptEnhance)
		}
		return
	}
	t.Fatal("缺少 minimax-h3-image-enhanced 出厂配置")
}

// 出厂的聚合配置必须用**线上真正在跑的**超分模型。
// `swiftvr` 已下线（渠道没了，只是 `/v1/models` 还挂着旧能力），出厂值留着它的话，
// 所有没在后台保存过聚合配置的部署，超分段都会失败。
func TestDefaultAggregateConfigUsesLiveUpscaler(t *testing.T) {
	if strings.Contains(DefaultAggregateModelConfig, "swiftvr") {
		t.Fatalf("出厂聚合配置里还有 swiftvr")
	}
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatalf("出厂聚合配置解析失败: %v", err)
	}
	for _, item := range items {
		if item.Upscale == nil {
			continue // 没有超分段的条目不在本条用例范围内
		}
		if item.Upscale.Model != "relayvsr" {
			t.Errorf("%s 的超分模型是 %q，期望 relayvsr", item.Name, item.Upscale.Model)
		}
		// RelayVSR_X2 只接受 sr_ratio=2，漏配就按 4.0 下发：子任务失败、整单降级成
		// 768P 的生成段成品，而接口不报错。出厂值必须把它配上。
		if item.Upscale.SRRatio == nil || *item.Upscale.SRRatio != 2 {
			t.Errorf("%s 的 sr_ratio 是 %v，期望 2", item.Name, item.Upscale.SRRatio)
		}
		// H3 生成段 768P（短边 768）× 2 = 1536，≥ 2K 的短边 1440，所以计费档位写 2K。
		// 写错了就是错账：它必须与引擎实际出片的档位对齐。
		if item.Upscale.DeliveredSize != "2K" {
			t.Errorf("%s 的 delivered_size 是 %q，期望 2K", item.Name, item.Upscale.DeliveredSize)
		}
	}
}

// 出厂的三条 H3 聚合必须**按玩法分派**，且分派表覆盖全五个玩法。
//
// 不覆盖的玩法会回落到 generate.model —— 若那个模型不在对应分区（参考族就是
// 另一个部署），引擎会 400，而客户端看到的是一句与它无关的分区错误。
func TestDefaultH3AggregatesDispatchEveryTaskType(t *testing.T) {
	items, err := ParseAggregateModelList(DefaultAggregateModelConfig)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, it := range items {
		names[it.Name] = true
	}
	for _, name := range []string{"MiniMax-H3", "minimax-h3-2k", "minimax-h3-ref-2k"} {
		if !names[name] {
			t.Fatalf("出厂配置缺 %s：官方那个名字必须能直接用，两个 -2k 是迁移期的别名", name)
		}
	}

	aggregates := map[string]bool{}
	for _, it := range items {
		aggregates[it.Name] = true
	}
	for _, it := range items {
		if it.Type != "video" || len(it.Generate.TaskModels) == 0 {
			continue
		}
		for _, key := range FacadeTaskTypeKeys() {
			value := it.Generate.TaskModels[key]
			if value == "" {
				t.Errorf("%s 的 task_models 缺 %s：该玩法会回落到 %s", it.Name, key, it.Generate.Model)
				continue
			}
			if aggregates[value] {
				t.Errorf("%s 的 task_models[%s]=%q 是聚合模型：聚合名没有渠道 ability", it.Name, key, value)
			}
		}
	}
}
