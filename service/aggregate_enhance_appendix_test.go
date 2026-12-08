package service

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/QuantumNous/new-api/common"
)

// 附录解析：内置名优先、自定义文本原样、空值不加。
func TestResolvePromptAppendix(t *testing.T) {
	require.Empty(t, resolvePromptAppendix(""))
	require.Empty(t, resolvePromptAppendix("   "))

	design := resolvePromptAppendix("slide_design")
	require.Contains(t, design, "take precedence over the earlier checklist")
	require.Contains(t, design, "do NOT invent values")
	require.Equal(t, design, resolvePromptAppendix("SLIDE_DESIGN"), "内置名应当大小写不敏感")

	cutout := resolvePromptAppendix("slide_cutout")
	require.Contains(t, cutout, "fully transparent")
	require.Contains(t, cutout, "no cast shadow")

	custom := "Only draw red rectangles."
	require.Equal(t, custom, resolvePromptAppendix(custom), "自定义文本原样返回")
}

// 附录必须真的进到发给增强模型的提示里，否则配置项等于没有。
func TestAppendixReachesPromptTemplates(t *testing.T) {
	const marker = "do NOT invent values"

	h3 := buildH3ImagePEMessages("做一页封面", nil, "adaptive", "", marker)
	user := h3[1]["content"].(string)
	require.Contains(t, user, marker, "h3_image_pe 的用户消息里没有附录")
	require.Contains(t, user, "Compliance checklist", "h3_image_pe 的内置清单被附录顶掉了")
	require.Less(t, strings.Index(user, "Compliance checklist"), strings.Index(user, marker),
		"附录必须排在内置清单之后")

	qwen := buildQwenPESystem(0, marker)
	require.Contains(t, qwen, marker, "qwen_pe 的系统提示里没有附录")
	require.Contains(t, qwen, "JSON escaping", "qwen_pe 的转义说明被附录顶掉了")

	plain := buildQwenPESystem(0, "")
	require.NotContains(t, plain, marker)
	require.False(t, strings.HasSuffix(plain, "\n\n"), "无附录时不得凭空添空行")
}

// 两个编辑分支（h3 / qwen）各有一条附录断言：这两条的插入位置是手写排序，
// 只能靠测试钉住，读代码保证不了。
func TestAppendixReachesEditBranches(t *testing.T) {
	const marker = "no cast shadow"
	images := []string{"https://example.test/a.png"}

	h3 := buildH3ImagePEMessages("改这张图", images, "adaptive", "2720x1536", marker)
	require.Len(t, h3, 1)
	parts, ok := h3[0]["content"].([]map[string]any)
	require.True(t, ok)
	finalText, ok := parts[len(parts)-1]["text"].(string)
	require.True(t, ok)
	require.Contains(t, finalText, marker, "h3 编辑分支没有附录")
	require.Contains(t, finalText, "Apply the instructions above", "收尾句被顶掉了")
	require.Less(t, strings.Index(finalText, "User Editing Instruction"), strings.Index(finalText, marker),
		"附录必须排在用户指令之后")

	qwenEdit := buildQwenPESystem(1, marker)
	require.Contains(t, qwenEdit, marker, "qwen 编辑分支没有附录")
	require.Contains(t, qwenEdit, qwenPEEditClosing, "收尾句被顶掉了")
	require.Less(t, strings.Index(qwenEdit, "JSON escaping"), strings.Index(qwenEdit, marker))
	require.Less(t, strings.Index(qwenEdit, marker), strings.Index(qwenEdit, qwenPEEditClosing),
		"附录必须落在转义说明之后、收尾句之前")
}

// 配置里的 appendix 要经 EnhancePrompt 真的送到上游请求体里。
//
// 这条覆盖的是 aggregate_enhance.go 里那行 `in.Appendix = resolvePromptAppendix(cfg.Appendix)`：
// 只测 builder 是不够的 —— 把那一行删掉，builder 测试照样全绿。
func TestEnhancePromptForwardsConfiguredAppendix(t *testing.T) {
	agg := &common.AggregateModel{
		Name: "slide-image", Type: "image",
		PromptEnhance: &common.AggregatePromptEnhance{
			Model:    "qwen3.8-flash-fp8",
			Mode:     common.EnhanceModeH3ImagePE,
			Appendix: AppendixSlideDesign,
		},
	}
	got := withFakeEnhanceEndpoint(t, http.StatusOK,
		`{"choices":[{"message":{"content":"{\"expanded_caption\":\"a page\",\"aspect_ratio\":\"16:9\"}"}}]}`)

	EnhancePrompt(context.Background(), agg, "Bearer sk-test", EnhanceInput{Prompt: "做一页封面"})

	body := string(*got)
	require.Contains(t, body, "do NOT invent values", "配置的附录没有进到上游请求体")
	require.Contains(t, body, "Compliance checklist", "官方清单丢了")
}

// 自定义文本（非内置名）同样要送出去。
func TestEnhancePromptForwardsCustomAppendixText(t *testing.T) {
	agg := &common.AggregateModel{
		Name: "slide-cutout", Type: "image",
		PromptEnhance: &common.AggregatePromptEnhance{
			Model:    "qwen3.8-flash-fp8",
			Mode:     common.EnhanceModeQwenPE,
			Appendix: "Always keep the outline 2px.",
		},
	}
	got := withFakeEnhanceEndpoint(t, http.StatusOK,
		`{"choices":[{"message":{"content":"{\"rewritten_prompt\":\"p\",\"wh_ratio\":\"1:1\"}"}}]}`)

	EnhancePrompt(context.Background(), agg, "Bearer sk-test", EnhanceInput{Prompt: "一只猫"})

	require.Contains(t, string(*got), "Always keep the outline 2px.")
}

// 两个幻灯片聚合必须把附录接到各自的官方清单后面。
func TestSlideAggregatesCarryTheirAppendix(t *testing.T) {
	items, err := common.ParseAggregateModelList(common.DefaultAggregateModelConfig)
	require.NoError(t, err)
	want := map[string]string{
		"slide-image":  AppendixSlideDesign,
		"slide-cutout": AppendixSlideCutout,
	}
	seen := 0
	for _, item := range items {
		expected, ok := want[item.Name]
		if !ok {
			continue
		}
		seen++
		require.NotNil(t, item.PromptEnhance, item.Name+" 缺增强段")
		require.Equal(t, expected, item.PromptEnhance.Appendix, item.Name+" 的 appendix 不对")
		require.NotEmpty(t, resolvePromptAppendix(item.PromptEnhance.Appendix))
		// 内置附录必须配在它自己那套协议上，否则改写产物取不到字段。
		_, preset, known := lookupPromptAppendix(expected)
		require.True(t, known)
		require.Equal(t, item.PromptEnhance.EnhanceMode(), preset.mode)
	}
	require.Equal(t, len(want), seen, "出厂配置里缺了幻灯片聚合")
}

// 未识别的名字要能被干跑校验挑出来，而自定义散文不能被误判。
func TestLooksLikeAppendixName(t *testing.T) {
	for _, typo := range []string{"slide-design", "slideDesign", "slide_desgin"} {
		require.True(t, looksLikeAppendixName(typo), typo+" 应当被当成拼错的内置名")
	}
	for _, prose := range []string{
		"Always keep the outline 2px.",
		"不要编造页脚",
		"Keep one visual focus per page",
	} {
		require.False(t, looksLikeAppendixName(prose), prose+" 是自定义文本，不该被当成名字")
	}
}

// 附录文本本身不能自相矛盾：不能一边允许编数、一边禁止。
func TestSlideDesignAppendixResolvesTheInventConflict(t *testing.T) {
	design := strings.ToLower(resolvePromptAppendix(AppendixSlideDesign))
	require.Contains(t, design, "take precedence", "必须显式声明优先级，否则与官方清单冲突时模型无所适从")
	require.Contains(t, design, "do not invent values", "必须点明幻灯片上不编造未给出的数值")
	require.NotContains(t, design, "never override", "旧措辞会把裁决权交给与之冲突的官方条目")
	require.NotContains(t, design, "use 16:9 unless", "画幅由请求决定，附录不能另立一条")
}

// 优先级声明必须**有边界**：只压过来的清单/系统规则，不压客户自己的明确要求，也不许
// 被读成"可以改输出格式"。无限定的 "these win" 会让客户明说的页脚、数值、画幅被静默丢掉。
func TestAppendicesScopeTheirPrecedence(t *testing.T) {
	design := strings.ToLower(resolvePromptAppendix(AppendixSlideDesign))
	cutout := strings.ToLower(resolvePromptAppendix(AppendixSlideCutout))

	for name, doc := range map[string]string{"slide_design": design, "slide_cutout": cutout} {
		require.Contains(t, doc, "required output format",
			"%s 必须声明这些规则不改输出格式，否则无限制的优先级会被读成可以改 JSON 结构", name)
	}
	require.Contains(t, design, "the user's own brief still wins",
		"slide_design 必须保留客户的明确要求，不能让设计纪律把它盖掉")
	require.Contains(t, cutout, "even when the user's brief asks",
		"slide_cutout 的硬性要求要显式写成'即使客户这么要求也不做'，而不是靠无限制的优先级兜")
	// 画幅的可裁决方只有一个：请求。草稿里"客户 brief 仍优先"的清单若把比例也列进去，
	// 就会和第 8 条（按请求画幅构图）互相抵消。
	require.Contains(t, design, "the canvas ratio is not one of those",
		"slide_design 必须把画幅从'客户 brief 优先'的清单里排除")
	require.NotContains(t, design, "(a ratio,",
		"不能把 ratio 列进'客户 brief 仍优先'的括号清单")
}

// 干跑校验必须能挑出两类附录配错：拼错的内置名、以及内置名与模式配串。
func TestDryRunFlagsAppendixMistakes(t *testing.T) {
	run := func(appendix, mode string) *AggregateDryRunResult {
		m := &common.AggregateModel{
			Name: "slide-probe", Type: "image",
			PromptEnhance: &common.AggregatePromptEnhance{
				Model:    "qwen3.8-flash-fp8",
				Mode:     mode,
				Appendix: appendix,
			},
		}
		return DryRunAggregateModel(m, nil)
	}
	findWarn := func(res *AggregateDryRunResult, field string) string {
		for _, c := range res.Checks {
			if c.Key == field && c.Level == AggregateCheckWarn {
				return c.Message
			}
		}
		return ""
	}

	// 拼错的内置名：会被当作自定义文本追加，必须提示。
	if msg := findWarn(run("slide-design", common.EnhanceModeH3ImagePE), "enhance_appendix"); !strings.Contains(msg, "不像内置名") {
		t.Fatalf("拼错的内置名没有被提示，实际 %q", msg)
	}

	// 内置名与协议配串：slide_design 是 H3 协议，配到 qwen_pe 上取不到字段。
	if msg := findWarn(run(AppendixSlideDesign, common.EnhanceModeQwenPE), "enhance_appendix"); !strings.Contains(msg, "是为") {
		t.Fatalf("跨协议配对没有被提示，实际 %q", msg)
	}

	// 配在不会追加附录的模式上：说了也白说。
	if msg := findWarn(run("Always keep the outline 2px.", common.EnhanceModeSingleCall), "enhance_appendix"); !strings.Contains(msg, "忽略") {
		t.Fatalf("模式忽略 appendix 没有被提示，实际 %q", msg)
	}

	// 配对正确时不应有任何附录告警。
	if msg := findWarn(run(AppendixSlideDesign, common.EnhanceModeH3ImagePE), "enhance_appendix"); msg != "" {
		t.Fatalf("正确配置不该有告警，实际 %q", msg)
	}
}

// 内置附录表自身的自洽性：名字、正文、协议模式在同一张表里，不能漂。
//
// 这条钉的是**曾经的真实缺陷形态**：名字表放在 common、正文表放在 service，加第三个
// 内置附录时漏改一边，干跑校验会说"认识、无告警"，而运行时 resolvePromptAppendix 找不到
// 正文、把名字字面量当自定义文本追加进系统提示词。
func TestPromptAppendixPresetsAreSelfConsistent(t *testing.T) {
	require.Len(t, promptAppendixPresets, 2, "内置附录增删时同步更新这里与 slidepe/README.md")

	for name, preset := range promptAppendixPresets {
		require.Equal(t, strings.ToLower(strings.TrimSpace(name)), name, "表键必须是规范小写名")
		require.NotEmpty(t, strings.TrimSpace(preset.text), "%s 的正文是空的", name)
		require.True(t, common.EnhanceModeUsesAppendix(preset.mode),
			"%s 配的协议模式 %q 根本不会追加附录", name, preset.mode)
		// 大小写不敏感的名字必须解析到同一段正文；解析结果不能等于名字本身
		// （等于名字说明它走到了"自定义文本"那条兜底）。
		resolved := resolvePromptAppendix(strings.ToUpper(name))
		require.Equal(t, strings.TrimSpace(preset.text), resolved, "%s 的名字解析与正文不一致", name)
		require.NotEqual(t, strings.ToUpper(name), resolved, "%s 被当成了自定义文本", name)
	}

	for _, name := range []string{AppendixSlideDesign, AppendixSlideCutout} {
		_, _, ok := lookupPromptAppendix(name)
		require.True(t, ok, "常量 %q 不在表里", name)
	}
}
