package moderation

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/relay/channel/task/taskcommon"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
)

func TestOutputMediaURL(t *testing.T) {
	ctx := context.Background()
	task := &model.Task{TaskID: "abc123"}

	// **fixture 必须是 BuildProxyURL 真正产出的那个串。**
	//
	// 上一版这里写的是 "/v1/video/proxy/abc123"——相对路径，而且这条路由压根不存在
	// （真实路由是 /v1/videos/:task_id/content）。于是测试绿着，而线上 BuildProxyURL
	// 返回的绝对地址被「上游直链」分支照单全收，upstreamURL 那条回落永远走不到。
	proxy := taskcommon.BuildProxyURL(task.TaskID)
	if !strings.HasPrefix(proxy, "http") {
		t.Fatalf("前提变了：BuildProxyURL 不再返回绝对地址（%q），这条测试的立论要重写", proxy)
	}
	if got := outputMediaURL(ctx, task, proxy); got != "" {
		t.Fatalf("本站取件端点送不进模型，应返回空，得到 %q", got)
	}
	if got := outputMediaURL(ctx, task, ""); got != "" {
		t.Fatalf("空 URL 应返回空，得到 %q", got)
	}

	// 上游直链与 data-url 直接透传，判定模型自己拉。
	up := "https://cdn.example.com/out/a.mp4"
	if got := outputMediaURL(ctx, task, up); got != up {
		t.Fatalf("上游直链应原样返回，得到 %q", got)
	}
	data := "data:image/png;base64,AAAA"
	if got := outputMediaURL(ctx, task, data); got != data {
		t.Fatalf("data-url 应原样返回，得到 %q", got)
	}

	// 别的任务的取件端点不该被当成自己的（TaskID 不同即不同）
	other := taskcommon.BuildProxyURL("other-task")
	if got := outputMediaURL(ctx, task, other); got != other {
		t.Fatalf("只按本任务的取件端点判断，得到 %q", got)
	}

	// obs:// 在存储没启用时签不出来。**绝不能把 obs:// 原样返回**——
	// 那是内部占位符，送给模型必然失败，而失败会被记成审核异常，
	// 让「存储没配」这个配置问题伪装成审核服务故障。
	if got := outputMediaURL(ctx, task, "obs://t2i/2026/09/10/1/x.png"); got != "" {
		t.Fatalf("签不出来时应返回空而不是 obs:// 占位符，得到 %q", got)
	}
}

func TestOutputMediaType(t *testing.T) {
	// **fixture 必须用仓库里真实存在的 action 值。**
	//
	// 上一版这条测试喂的是 "i2v" / "t2v" / "generate_video"——三个本仓库从不写入的
	// 取值，于是它绿着，而线上每个视频都被判成图片、抽帧永远不跑。
	// 真实取值见 constant/task.go：视频恒为 generate 系列，图片是 imageGenerate/imageEdit。
	cases := []struct {
		action string
		want   types.FileType
		wantOK bool
	}{
		{constant.TaskActionGenerate, types.FileTypeVideo, true},
		{constant.TaskActionTextGenerate, types.FileTypeVideo, true},
		{constant.TaskActionFirstTailGenerate, types.FileTypeVideo, true},
		{constant.TaskActionReferenceGenerate, types.FileTypeVideo, true},
		{constant.TaskActionRemix, types.FileTypeVideo, true},
		{constant.TaskActionImageGenerate, types.FileTypeImage, true},
		{constant.TaskActionImageEdit, types.FileTypeImage, true},
		// Suno 音乐/歌词是音频，本期明确不审（§2.3）。拿视觉模型判只会误判，
		// 而误判在 blocking 下就是把正常的音乐任务判失败。
		{constant.SunoActionMusic, "", false},
		{constant.SunoActionLyrics, "", false},
		// 未知 action 同样不送审：宁可漏也不能拿视觉模型去判一个不知道是什么的东西。
		{"someNewAction", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		task := &model.Task{Action: c.action}
		got, ok := outputMediaType(task)
		if ok != c.wantOK || got != c.want {
			t.Errorf("action=%q → (%q, %v), want (%q, %v)", c.action, got, ok, c.want, c.wantOK)
		}
	}
}

func TestOBSOutputDeletionKeysCoverWatermarkOriginals(t *testing.T) {
	keys := obsOutputDeletionKeys([]string{"ingest/a.png", "ingest/b.mp4", "ingest/a.png"})
	for _, want := range []string{
		"ingest/a.png",
		"ingest/a.orig.png",
		"ingest/b.mp4",
		"ingest/b.orig.mp4",
	} {
		found := false
		for _, key := range keys {
			if key == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("被拒产物删除集合缺少 %q: %v", want, keys)
		}
	}
	if len(keys) != 4 {
		t.Fatalf("删除集合应去重，得到 %v", keys)
	}
}

func TestOutputModeIsIndependentFromInput(t *testing.T) {
	// 两个开关必须独立。灰度期几乎必然要用「输入拦、产物只观察」这种组合——
	// 共用一个 mode 就做不到，而产物审核的准召比输入侧更没底
	// （它判的是我们自己生成的内容，误杀直接变成交付失败）。
	s := system_setting.GetModerationSettings()
	origMode, origOut, origEndpoints := s.Mode, s.OutputMode, s.Endpoints
	t.Cleanup(func() { s.Mode, s.OutputMode, s.Endpoints = origMode, origOut, origEndpoints })

	s.Endpoints = []system_setting.ModerationEndpoint{{
		Name: "img", BaseURL: "http://x", Model: "m",
		Modality: ModalityImage, Enabled: true,
	}}

	s.Mode = system_setting.ModerationModeBlocking
	s.OutputMode = system_setting.ModerationModeOff
	if !MediaActive("default", "gpt-4o") {
		t.Fatal("输入侧开着时 MediaActive 应为 true")
	}
	if OutputMediaActive("default", "gpt-4o") {
		t.Fatal("产物侧关着时 OutputMediaActive 必须为 false——两个开关不能串")
	}

	// 反向：产物开、输入关
	s.Mode = system_setting.ModerationModeOff
	s.OutputMode = system_setting.ModerationModeBlocking
	if MediaActive("default", "gpt-4o") {
		t.Fatal("输入侧关着时 MediaActive 必须为 false")
	}
	if !OutputMediaActive("default", "gpt-4o") {
		t.Fatal("产物侧开着时 OutputMediaActive 应为 true")
	}

	// OutputMode 零值必须按 off：升级后默认不开，不能有意外行为
	s.OutputMode = ""
	if OutputMediaActive("default", "gpt-4o") {
		t.Fatal("OutputMode 零值必须按关闭处理，否则升级后产物审核会自己开起来")
	}
}

func TestMediaStageDefaultsToInput(t *testing.T) {
	// 第二期的调用方不传 Stage，存量记录也没有这个区分——零值必须落回输入侧，
	// 否则那些记录会被算进产物统计里。
	if got := mediaStage(""); got != StageInputMedia {
		t.Fatalf("零值阶段应按输入侧，得到 %q", got)
	}
	if got := mediaStage(StageOutput); got != StageOutput {
		t.Fatalf("产物阶段应保留，得到 %q", got)
	}
}

// stubOptionMap 临时替换 common.OptionMap 里的若干键，测试结束还原。
//
// 直接改全局 map 而不是走 OptionMapRWMutex 也一样安全（这里没有并发读者），
// 但 configuration 的读取方全是 RWMutex 保护的，照它的姿势写省得下次有人
// 把 -race 打开时这里变成数据竞争。
func stubOptionMap(t *testing.T, kv map[string]string) {
	t.Helper()
	common.OptionMapRWMutex.Lock()
	orig := common.OptionMap
	next := make(map[string]string, len(orig)+len(kv))
	for k, v := range orig {
		next[k] = v
	}
	for k, v := range kv {
		next[k] = v
	}
	common.OptionMap = next
	common.OptionMapRWMutex.Unlock()

	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = orig
		common.OptionMapRWMutex.Unlock()
	})
}

func TestIsAudioProduct(t *testing.T) {
	// 语音合成与音乐生成跟视频共用同一条任务门面（/pg/videos + task_type=tts/t2m），
	// gpustackplus 把它们的 action 也写成 generate，于是 outputMediaType 会把它们
	// 判成视频、真去抽帧。纯音频文件一个视频帧都抽不出来（ffmpeg: Output file does
	// not contain any stream），三帧全空，最后每个音频任务都落一条「审核异常」——
	// 把「音频本期不审」这条既定取舍伪装成了故障。
	stubOptionMap(t, map[string]string{
		"AudioModelConfig": `{"models":{"indextts-2.5":{"engine":"indextts2.5"},"hybrid-model":{}}}`,
		"MusicModelConfig": `{"models":{"minimax-music3":{"engine":"minimax-music3"},"hybrid-model":{}}}`,
		"VideoModelConfig": `{"models":{"minimax-h3-fl2va":{},"hybrid-model":{}}}`,
	})

	cases := []struct {
		name  string
		model string
		url   string
		want  bool
	}{
		// 模型登记的模态是主判据，但**明确是视频的产物一律照常审**：
		// 真正的音频模型不会产出 .mp4，而把视频当音频跳过是静默漏审。
		{"语音合成模型 + .mp3 产物", "indextts-2.5", "https://cdn.example.com/out/a.mp3", true},
		{"语音合成模型 + .mp4 产物仍按视频审", "indextts-2.5", "https://cdn.example.com/out/a.mp4", false},
		{"音乐模型", "minimax-music3", "https://cdn.example.com/out/a.mp3", true},
		// 没登记在体验区的模型（API 直连的 tts）按产物扩展名兜底。
		{"未登记模型 + .wav 产物", "breeze-tts-2", "https://cdn.example.com/out/a.wav", true},
		{"签名 URL 要先剥掉 query 再取扩展名", "breeze-tts-2", "https://cdn.example.com/a.wav?X-Amz-Signature=deadbeef", true},
		// 线上真实形态：obs://tts-indextts-2.5/…/x.wav 签出来是
		// https://<bucket>.<endpoint>/<key>.wav?AccessKeyId=…&Expires=…&Signature=…
		// 扩展名在 query 之前（见 mediastore/native_sign.go），剥 query 后仍取得 wav。
		{
			"OBS 签名 URL（线上原始形态）", "breeze-tts-2",
			"https://bucket.obs.cn-south-1.myhuaweicloud.com/tts-indextts-2.5/2026/10/25/1/a21ec3cc.wav?AccessKeyId=AK&Expires=1792971253&Signature=abc%2Fdef",
			true,
		},
		{"data-url 按 MIME 判", "breeze-tts-2", "data:audio/wav;base64,AAAA", true},
		// 反例：视频不能被这条误伤。
		{"未登记模型 + .mp4 产物仍按视频审", "breeze-tts-2", "https://cdn.example.com/out/a.mp4", false},
		{"视频模型", "minimax-h3-fl2va", "https://cdn.example.com/out/a.mp4", false},
		// 同一模型既配视频又配音频：.mp4 按视频审，.wav 仍按音频跳过。
		{"双模态模型 + .mp4 按视频审", "hybrid-model", "https://cdn.example.com/out/a.mp4", false},
		{"双模态模型 + .wav 按音频跳过", "hybrid-model", "https://cdn.example.com/out/a.wav", true},
		{"data-url 但不是音频", "breeze-tts-2", "data:video/mp4;base64,AAAA", false},
		{"语音合成模型 + data:video 仍按视频审", "indextts-2.5", "data:video/mp4;base64,AAAA", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task := &model.Task{}
			task.Properties.OriginModelName = c.model
			if got := isAudioProduct(task, c.url); got != c.want {
				t.Fatalf("model=%q url=%q → %v, want %v", c.model, c.url, got, c.want)
			}
		})
	}
}

func TestModerateTaskOutputSkipsAudioProduct(t *testing.T) {
	// 非 OBS 产物直接交付，不进产物审核——旧实现会透过 upstreamURL 回落到
	// 上游直链 / data:，把本不在我方存储里的内容也送去审，甚至按「产物被拦」
	// 判失败。现在音频直链在 OBS 判断处就会提前返回，不消耗审核预算、也不计
	// 「音频跳过」（那个计数只统计确实在 OBS 审核入口被摘掉的音频）。
	stubOptionMap(t, map[string]string{
		"AudioModelConfig": `{"models":{"indextts-2.5":{}}}`,
	})

	s := system_setting.GetModerationSettings()
	origOut, origEndpoints := s.OutputMode, s.Endpoints
	t.Cleanup(func() { s.OutputMode, s.Endpoints = origOut, origEndpoints })
	// observe 就够了：这条路径与 mode 无关，只要有图片节点、产物审核不是 off。
	s.OutputMode = system_setting.ModerationModeObserve
	s.Endpoints = []system_setting.ModerationEndpoint{{
		Name: "img", BaseURL: "http://127.0.0.1:1", Model: "m",
		Modality: ModalityImage, Enabled: true,
	}}

	task := &model.Task{TaskID: "task_tts_1", Action: constant.TaskActionGenerate}
	task.Properties.OriginModelName = "indextts-2.5"

	before := AudioProductSkippedCount()
	res := ModerateTaskOutput(context.Background(), task, "https://audio.invalid/x.wav", "")
	if res.Blocked {
		t.Fatal("音频产物不该被拦截")
	}
	if got := AudioProductSkippedCount(); got != before {
		t.Fatalf("非 OBS 产物不该进入音频跳过计数，计数 %d → %d", before, got)
	}
	// 音频不进视觉模型的约束仍由 isAudioProduct 的用例覆盖。
}

// TestDeleteOBSOutputKeysSurvivesClientDisconnect 客户端断开后被拒产物仍要删掉。
//
// 调用方传的是请求 ctx，断开即取消；照用会让删除请求根本发不出去，
// 违规产物就留在主桶里。
func TestDeleteOBSOutputKeysSurvivesClientDisconnect(t *testing.T) {
	var deletes atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Query().Has("delete") {
			deletes.Add(1)
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><DeleteResult></DeleteResult>`))
	}))
	defer srv.Close()

	t.Setenv("OBS_AK", "test-ak")
	t.Setenv("OBS_SK", "test-sk")
	s := system_setting.GetMediaStorageSettings()
	saved := *s
	defer func() { *s = saved }()
	s.Endpoint, s.Bucket, s.Region = srv.URL, "test-bucket", "test-region"

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	DeleteOBSOutputKeys(ctx, []string{"images/a.png"})
	if got := deletes.Load(); got != 1 {
		t.Fatalf("请求已取消时仍应发出 1 次删除，得到 %d", got)
	}
}
