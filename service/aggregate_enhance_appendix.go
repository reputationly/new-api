package service

// 聚合增强的**可插拔附录**：官方提示词逐字不动，项目自己的清单以附录形式追加。
//
// 现在有两种内置清单（见 slidepe/README.md）：
//
//	slide_design  幻灯片页面纪律（禁编造文案、限版式、按请求画幅）
//	slide_cutout  透明素材（单主体、纯透明底、无投影、1:1）
//
// 配置里 `prompt_enhance.appendix` 既可以是这两个名字之一，也可以直接写一段自定义
// 文本 —— 运营想临时加一条约束时不必发版。

import (
	_ "embed"
	"strings"

	"github.com/QuantumNous/new-api/common"
)

//go:embed slidepe/design_appendix.txt
var slideDesignAppendix string

//go:embed slidepe/cutout_appendix.txt
var slideCutoutAppendix string

// 内置附录名字。
const (
	AppendixSlideDesign = "slide_design"
	AppendixSlideCutout = "slide_cutout"
)

// slideAppendixPreset 一份内置附录：正文 + 它按哪套协议写。
//
// 两份附录的产物字段不同（H3 要 expanded_caption，Qwen 要 rewritten_prompt /
// wh_ratio），配串了会让改写产物取不到字段、重修两轮后静默降级。所以**名字、正文、
// 模式必须是同一张表**：拆成两张表的话，加第三个内置附录时漏改一边，运行时会走到
// "不是内置名 → 当自定义文本原样追加"，把名字字面量塞进系统提示词。
type slideAppendixPreset struct {
	mode string
	text string
}

// promptAppendixPresets 名字 → 内置附录。名字是小写比较，避免运营写 Slide_Design 就落空。
var promptAppendixPresets = map[string]slideAppendixPreset{
	AppendixSlideDesign: {mode: common.EnhanceModeH3ImagePE, text: slideDesignAppendix},
	AppendixSlideCutout: {mode: common.EnhanceModeQwenPE, text: slideCutoutAppendix},
}

// lookupPromptAppendix 按名字查内置附录（大小写不敏感），返回规范名、正文与模式。
func lookupPromptAppendix(raw string) (string, slideAppendixPreset, bool) {
	name := strings.ToLower(strings.TrimSpace(raw))
	preset, ok := promptAppendixPresets[name]
	return name, preset, ok
}

// looksLikeAppendixName 这个取值像不像"想引用内置名"（拼错了）。
//
// 判据刻意保守：短、没有空格/换行、只由字母数字和 - _ 组成（camelCase 也算，
// slideDesign 正是要提醒的那类拼错）。运营写一段
// 自定义约束时几乎必然带空格或标点，因此不会被误判；
// 而 slide-design / slideDesign 这种会命中，正好是需要提醒的那类拼错。
func looksLikeAppendixName(raw string) bool {
	value := strings.TrimSpace(raw)
	if value == "" || len(value) > 32 {
		return false
	}
	if strings.ContainsAny(value, " \n\t.。,，:：;；\"'()（）") {
		return false
	}
	for _, r := range value {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

// resolvePromptAppendix 把配置值解析成要追加的文本。
//
// 内置名优先；不是内置名就当作自定义文本原样使用。空值返回空串 —— 调用方据此完全
// 不加附录，保持与没有这个字段时逐字一致。
func resolvePromptAppendix(raw string) string {
	value := strings.TrimSpace(raw)
	if value == "" {
		return ""
	}
	if _, preset, ok := lookupPromptAppendix(value); ok {
		return strings.TrimSpace(preset.text)
	}
	return value
}

// appendPromptAppendix 在已有清单后面接上附录；附录为空时原样返回，不做无意义的空行。
func appendPromptAppendix(existing, appendix string) string {
	appendix = strings.TrimSpace(appendix)
	if appendix == "" {
		return existing
	}
	return strings.TrimSpace(existing) + "\n\n" + appendix
}
