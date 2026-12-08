package setting

import (
	"bytes"
	"encoding/json"
	"slices"
	"testing"

	"github.com/QuantumNous/new-api/dto"
)

// 目录里每个 backend 都必须在官方枚举里。
//
// **写错一个名字的后果是整份目录被拒**（官方 gateway 的 zod 校验），
// 表现是客户端一个模型都没有 —— 而不是少一个模型。这个差别很要命：
// 前者看起来像"功能坏了"，后者才是"少配了一个"。
func TestDefaultCatalogBackendsAreAllOfficial(t *testing.T) {
	c := defaultHiloCatalog()
	for _, group := range [][]HiloCatalogEntry{c.Image, c.Video, c.Audio} {
		for _, e := range group {
			if !dto.HiloBackends[e.Model.Backend] {
				t.Fatalf("%s 的 backend %q 不在官方枚举里，整份目录会被拒",
					e.Model.ID, e.Model.Backend)
			}
		}
	}
}

// 每个 select 参数的默认值必须在它自己的选项里。
//
// 不在的话客户端打开就是"选中了一个不存在的项"，不报错、也选不回来。
func TestEveryDefaultIsOneOfItsOptions(t *testing.T) {
	c := defaultHiloCatalog()
	for _, group := range [][]HiloCatalogEntry{c.Image, c.Video, c.Audio} {
		for _, e := range group {
			for name, p := range e.Model.Params {
				if p.Type != "select" {
					continue
				}
				found := false
				for _, o := range p.Options {
					if o == p.Default {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("%s 的 %s 默认值 %q 不在 options %v 里",
						e.Model.ID, name, p.Default, p.Options)
				}
			}
		}
	}
}

// 参数互斥规则引用的参数必须真的存在。
//
// 引用了一个不存在的参数名，规则静默失效 —— 首尾帧驱动时比例照样能选，
// 而平台会把 size 反推成 `32:57` 然后拒掉整个任务。
func TestParamConstraintsReferenceRealParams(t *testing.T) {
	c := defaultHiloCatalog()
	for _, group := range [][]HiloCatalogEntry{c.Image, c.Video, c.Audio} {
		for _, e := range group {
			for _, pc := range e.Model.ParamConstraints {
				if _, ok := e.Model.Params[pc.If.Param]; !ok {
					t.Fatalf("%s 的约束条件引用了不存在的参数 %q", e.Model.ID, pc.If.Param)
				}
				if _, ok := e.Model.Params[pc.Disable.Param]; !ok {
					t.Fatalf("%s 的约束要禁用不存在的参数 %q", e.Model.ID, pc.Disable.Param)
				}
			}
		}
	}
}

// 序列化出来的字段名必须和官方一致。
//
// 官方**驼峰和下划线混用**（`max_refs` 和 `promptMaxLength` 在同一层），
// 这不是笔误，是他们的历史包袱。Go 的 json tag 写错一个，那个字段就等于
// 没传 —— 而必填字段缺失会让整份目录被拒。
func TestJSONKeysMatchOfficial(t *testing.T) {
	m := dto.HiloMediaModel{
		ID: "x", Name: "x", Backend: "qwen", Type: "image",
		DisplayName: "x", ToolNames: []string{}, Params: map[string]dto.HiloModelParam{},
		PricingID: "p", PromptMaxLength: 1, PromptLabel: "text",
		SupportsLastFrameOnly: true,
		// 出厂目录目前**没有任何条目**用这个字段（幻灯片三条聚合刻意不进目录，见
		// service/slidepe/ROLLOUT.md）。这里点亮它只是为了钉住 tag 本身：该字段在
		// omitempty 下只有为 true 时才出现在 JSON 里，不点亮就等于没钉，
		// 而键名写错会让官方 gateway 的 zod 把**整份目录**拒掉（一个模型都不剩）。
		HideInModelPicker: true,
		InputMediaLimits:  &dto.HiloInputMediaLimits{ImageMinWidth: 1},
		ParamConstraints:  []dto.HiloParamConstraint{{}},
	}
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	// 取自官方真实响应（reference/hilo/models-config-3.0.14.json）。
	for _, key := range []string{
		"id", "name", "backend", "max_refs", "params", "type",
		"display_name", "description", "tool_names", "visibility",
		"icon_url", "hot",
		"pricingId", "promptMaxLength", "promptLabel",
		"supportsLastFrameOnly", "inputMediaLimits", "paramConstraints",
		// 驼峰。写字下划线版本会被 zod 当成未知键。
		"hideInModelPicker",
	} {
		if _, ok := got[key]; !ok {
			t.Errorf("缺少官方字段 %q", key)
		}
	}
	// 这几个一定不能出现 —— 说明 tag 写成了下划线版本。
	for _, wrong := range []string{
		"pricing_id", "prompt_max_length", "prompt_label",
		"supports_last_frame_only", "input_media_limits", "param_constraints",
		"hide_in_model_picker",
	} {
		if _, ok := got[wrong]; ok {
			t.Errorf("出现了错误的字段名 %q（官方用驼峰）", wrong)
		}
	}
}

// 四个数组即使为空也必须是 `[]` 而不是 `null`。
//
// zod 要的是数组，`null` 会让整份目录被判 invalid schema。Go 里
// `var x []T` 序列化出来正是 `null` —— 必须 `make`。
func TestEmptyCatalogSerializesAsArraysNotNull(t *testing.T) {
	out := dto.HiloModelsConfig{
		ImageModels: make([]dto.HiloMediaModel, 0),
		VideoModels: make([]dto.HiloMediaModel, 0),
		AudioModels: make([]dto.HiloMediaModel, 0),
		TextModels:  make([]dto.HiloTextModel, 0),
	}
	raw, _ := json.Marshal(out)
	if string(raw) != `{"imageModels":[],"videoModels":[],"audioModels":[],"textModels":[]}` {
		t.Fatalf("空目录序列化不对：%s", raw)
	}
}

// 保存时就要拦下坏配置，而不是等客户端那头整份拒绝。
//
// 客户端 zod 的失败粒度是**整份目录** —— 一条漏写 `params`，所有模型
// 一起消失。管理员看到的是"保存成功但客户端什么都没有"，隔着一次重启,
// 根本联系不起来。
func TestSaveTimeValidationCatchesBrokenEntries(t *testing.T) {
	cases := []struct {
		name string
		json string
	}{
		{"backend 不在枚举里", `{"image":[{"platform_model":"m","model":{"id":"x","backend":"qwn","params":{}}}]}`},
		{"缺 id", `{"image":[{"platform_model":"m","model":{"backend":"qwen","params":{}}}]}`},
		{"缺 platform_model", `{"image":[{"model":{"id":"x","backend":"qwen","params":{}}}]}`},
		{"下拉框默认值不在选项里", `{"image":[{"platform_model":"m","model":{"id":"x","backend":"qwen",` +
			`"params":{"r":{"type":"select","label":"r","default":"4K","options":["1K","2K"]}}}}]}`},
		{"约束引用了不存在的参数", `{"image":[{"platform_model":"m","model":{"id":"x","backend":"qwen",` +
			`"params":{},"paramConstraints":[{"if":{"param":"nope","eq":"a"},"disable":{"param":"nope"}}]}}]}`},
	}
	for _, c := range cases {
		if err := UpdateHiloCatalogByJsonString(c.json); err == nil {
			t.Errorf("%s：应该保存失败，却通过了", c.name)
		}
	}
}

// nil 的 params / tool_names 要补成空对象和空数组。
//
// Go 把 nil map/slice 序列化成 `null`，而 zod 要的是 `z.record(...)`
// 和 `z.array(...)` —— `null` 会让整份目录被拒。管理员写 JSON 时省略
// 这两个键是很自然的事，不该因此报错，补上就行。
func TestNilMapsAreNormalizedNotRejected(t *testing.T) {
	const j = `{"image":[{"platform_model":"m","model":{"id":"x","name":"x","backend":"qwen","type":"image","display_name":"x"}}]}`
	if err := UpdateHiloCatalogByJsonString(j); err != nil {
		t.Fatalf("省略 params/tool_names 不该报错：%v", err)
	}
	got := GetHiloCatalog().Image[0].Model
	if got.Params == nil {
		t.Error("params 没补成空对象，序列化会是 null")
	}
	if got.ToolNames == nil {
		t.Error("tool_names 没补成空数组，序列化会是 null")
	}
	raw, _ := json.Marshal(got)
	if bytes.Contains(raw, []byte(`"params":null`)) || bytes.Contains(raw, []byte(`"tool_names":null`)) {
		t.Errorf("序列化里还有 null：%s", raw)
	}
	// 恢复默认，别影响同包里其他测试。
	_ = UpdateHiloCatalogByJsonString("")
}

// 出厂目录里的 H3 要指向**聚合模型**，不是裸模型。
//
// 我们这套部署的裸 H3 上限是 768P（relay/minimaxv2 的 resolveResolution
// 明说），2K 依赖闭源的 H3-Regenerate-2K。画质要追平官方，只能靠
// AggregateModelConfig 里那条「生成 → SwiftVR 超分」的流水线。
//
// 改回裸模型的话不会报错 —— 只是客户端选了 2K 拿到 400，或者悄悄降成
// 768P。所以钉住它。
func TestVideoCatalogPointsAtTheAggregatePipeline(t *testing.T) {
	c := defaultHiloCatalog()
	if len(c.Video) == 0 {
		t.Fatal("视频目录是空的")
	}
	h3 := c.Video[0]
	if h3.PlatformModel != "minimax-h3-2k" {
		t.Errorf("H3 指向 %q，期望聚合模型 minimax-h3-2k —— 裸模型出不了 2K",
			h3.PlatformModel)
	}
	res, ok := h3.Model.Params["resolution"]
	if !ok {
		t.Fatal("H3 没有 resolution 参数")
	}
	if !slices.Contains(res.Options, "2K") || !slices.Contains(res.Options, "768P") {
		t.Errorf("分辨率档位 %v 应同时有 768P 和 2K", res.Options)
	}
	// 1080P / 480P 对不上这条流水线：生成段是 768P，超分目标是 2K。
	for _, tier := range []string{"1080P", "480P"} {
		if slices.Contains(res.Options, tier) {
			t.Errorf("%s 不在生成段或超分目标里，不该出现在档位里", tier)
		}
	}
	dur := h3.Model.Params["duration"]
	if !slices.Contains(dur.Options, "4") || !slices.Contains(dur.Options, "15") {
		t.Errorf("时长档位 %v 应覆盖引擎的 [4, 15]", dur.Options)
	}
}

// 表格里那几个键要和存储格式对得上。
//
// 设置页按 image / video / audio 分组渲染，键名对不上的话表格是空的，
// 而配置其实好好地存着 —— 看起来像"配置丢了"。
func TestStorageKeysMatchWhatTheSettingsPageReads(t *testing.T) {
	raw, err := json.Marshal(defaultHiloCatalog())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]json.RawMessage
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"image", "video", "audio"} {
		if _, ok := got[k]; !ok {
			t.Errorf("存储格式里没有 %q，设置页那一组会是空的", k)
		}
	}
	// 单条的两个键同理 —— 表格一列读 platform_model，一列读 model.*。
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(got["image"], &entries); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"platform_model", "model"} {
		if _, ok := entries[0][k]; !ok {
			t.Errorf("条目里没有 %q", k)
		}
	}
}

// 配置解析失败时**保持原样**，不清空。
//
// 管理员手滑写坏一个逗号就让所有客户端的模型选择器变空，代价太大。
func TestBadJSONKeepsPreviousCatalog(t *testing.T) {
	before := len(GetHiloCatalog().Video)
	if err := UpdateHiloCatalogByJsonString("{ 这不是 json"); err == nil {
		t.Fatal("坏 JSON 应该报错")
	}
	if got := len(GetHiloCatalog().Video); got != before {
		t.Fatalf("解析失败后目录被改了：%d → %d", before, got)
	}
}

// H3 的比例下拉必须是引擎支持的 11 个(含 adaptive 共 12 项)。
//
// 少一个的表现是静默的:下拉里没有它,客户端就选不到,用户永远看不到引擎其实支持的
// 3:2 / 5:4 / 4:5 / 2:3 / 9:21。多一个更糟 —— 选中后引擎 400,而界面上它是个正常选项。
// 顺序也钉住:与官方 buckets.yaml 一致(超宽 → 横版 → 方形 → 竖版 → 超窄)。
func TestVideoRatiosCoverEngineBuckets(t *testing.T) {
	c := defaultHiloCatalog()
	if len(c.Video) == 0 {
		t.Fatal("视频目录是空的")
	}
	p, ok := c.Video[0].Model.Params["ratio"]
	if !ok {
		t.Fatal("H3 没有 ratio 参数")
	}
	want := []string{"adaptive", "21:9", "16:9", "3:2", "4:3", "5:4", "1:1",
		"4:5", "3:4", "2:3", "9:16", "9:21"}
	if !slices.Equal(p.Options, want) {
		t.Fatalf("比例选项 = %v,期望 %v", p.Options, want)
	}
	if p.Default != "adaptive" {
		t.Errorf("默认值 = %q,期望 adaptive(跟随素材/引擎缺省画幅)", p.Default)
	}
}

// H3 出厂目录的时长窗口与玩法必须与引擎/网关的真实能力一致：
//   - 1–20 秒（引擎 2026-11-19 放宽；交付按 17n+5 栅格吸附）
//   - 四种玩法（reference / first-last-frame / text-to-video / video-extension），
//     少一个客户端就选不到，能力目录也不会报出对应 mode
func TestH3CatalogCoversWidenedWindowAndEveryMode(t *testing.T) {
	catalog := defaultHiloCatalog()
	var h3 HiloCatalogEntry
	for _, entry := range catalog.Video {
		if entry.PlatformModel == "minimax-h3-2k" {
			h3 = entry
			break
		}
	}
	if h3.PlatformModel == "" {
		t.Fatal("出厂目录缺少 minimax-h3-2k")
	}

	// 面板跟引擎一致，放开到 1–20（比官方公开文档的 4–15 更宽，是本部署的真实能力）。
	dur := h3.Model.Params["duration"].Options
	for _, want := range []string{"1", "2", "3", "4", "15", "16", "20"} {
		if !slices.Contains(dur, want) {
			t.Errorf("时长档位缺少 %s：%v", want, dur)
		}
	}
	if len(dur) != 20 {
		t.Errorf("时长应有 20 档（1–20），实际 %d", len(dur))
	}

	for _, mode := range []string{"reference", "first-last-frame", "text-to-video", "video-extension"} {
		want, ok := h3.ModeModels[mode]
		if !ok || want == "" {
			t.Errorf("mode_models 缺少玩法 %s", mode)
		}
		if !slices.Contains(h3.Model.Params["image_mode"].Options, mode) {
			t.Errorf("image_mode 缺少玩法 %s", mode)
		}
	}
}
