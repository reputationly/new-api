package gpustackplus

import (
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
)

// YuE2(引擎族 yue2,GPUStack 部署名通常叫 music2)的请求整形回归测试。
//
// 与 Music3 正好相反,YuE2 与 ACE-Step **共用同一扇音乐门**(task_type t2m/cover →
// kind "music"),所以 task_type 一个都不许改写;它的差异在能力面与参数面:
//
//   - 没有局部重绘:harness 把 src_audio_path 声明出来只为拒掉。让请求一路走到引擎,
//     代价是一句英文 400 + 源音频已写进 NFS 的孤儿输入,这里必须在网关就地拒;
//   - 它自己的 cot / abc / lyrics / seed 必须原样透传到门面(metadata 摊平的产物),
//     任何一个被 legacyInputKeys 之类误剥,都会被引擎当成"没传"而静默走默认分支。

const yue2Config = `{"models":{"music2":{"engine":"yue2","tabs":{"t2m":{},"cover":{}}},` +
	`"ace-step":{"tabs":{"t2m":{},"cover":{},"repaint":{}}},` +
	`"minimax-music3":{"engine":"minimax-music3","tabs":{"t2m":{}}}}}`

// buildYue2Body 跑一遍 BuildRequestBody,取回整份下发给门面的 body。
func buildYue2Body(t *testing.T, model string, req relaycommon.TaskSubmitReq) (map[string]any, error) {
	t.Helper()
	c := newTestGinContext()
	req.Model = model
	c.Set("task_request", req)
	info := &relaycommon.RelayInfo{
		UserId:        1,
		TaskRelayInfo: &relaycommon.TaskRelayInfo{PublicTaskID: "task_test"},
		ChannelMeta:   &relaycommon.ChannelMeta{UpstreamModelName: model},
	}
	info.OriginModelName = model

	a := &TaskAdaptor{}
	reader, err := a.BuildRequestBody(c, info)
	if err != nil {
		return nil, err
	}
	raw, err := io.ReadAll(reader)
	if err != nil {
		t.Fatalf("读请求体失败: %v", err)
	}
	var body map[string]any
	if err := common.Unmarshal(raw, &body); err != nil {
		t.Fatalf("解析请求体失败: %v", err)
	}
	return body, nil
}

// YuE2 的 t2m 必须原样下发 —— 它的引擎就在门面的 /v1/tasks/music/ 上。
// 一旦被误判成 Music3 改写成 tts,请求会打到 /v1/tasks/audio/(YuE2 没有那条路由)。
func TestYue2T2MKeepsTaskType(t *testing.T) {
	setMusicConfig(t, yue2Config)
	body, err := buildYue2Body(t, "music2", relaycommon.TaskSubmitReq{
		Prompt:   "warm acoustic pop, fingerpicked guitar, soft male vocal",
		Metadata: map[string]any{"task_type": "t2m"},
	})
	if err != nil {
		t.Fatalf("BuildRequestBody 失败: %v", err)
	}
	if got, _ := body["task_type"].(string); got != "t2m" {
		t.Fatalf("music2 的 t2m 被改写成 %q", got)
	}
}

// cot / abc / lyrics / seed 是 YuE2 的全部参数面,必须原样到门面。
func TestYue2ParamsPassThrough(t *testing.T) {
	setMusicConfig(t, yue2Config)
	const abc = "X:1\nK:C\n|:C E G c|"
	body, err := buildYue2Body(t, "music2", relaycommon.TaskSubmitReq{
		Prompt: "mandarin pop ballad, piano, intimate female vocal",
		Metadata: map[string]any{
			"task_type": "t2m",
			"lyrics":    "[Verse]\n晚风吹过\n[Chorus]\n我还站在这里",
			"cot":       "melody",
			"abc":       abc,
			"seed":      42,
		},
	})
	if err != nil {
		t.Fatalf("BuildRequestBody 失败: %v", err)
	}
	for key, want := range map[string]any{
		"lyrics": "[Verse]\n晚风吹过\n[Chorus]\n我还站在这里",
		"cot":    "melody",
		"abc":    abc,
		"seed":   42,
	} {
		got, ok := body[key]
		// body 是 JSON 解回来的 map,数字都成了 float64 —— 按字面量比会更稳。
		if !ok || fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("%s 未原样透传,实际 %#v(期望 %#v)", key, got, want)
		}
	}
}

// repaint 必须在网关就地拒:引擎侧只会回一句英文 400,而源音频那时已经落盘。
func TestYue2RejectsRepaintLocally(t *testing.T) {
	setMusicConfig(t, yue2Config)
	_, err := buildYue2Body(t, "music2", relaycommon.TaskSubmitReq{
		Prompt:   "regenerate the second chorus",
		Metadata: map[string]any{"task_type": "repaint", "src_audio": "https://example.com/a.mp3"},
	})
	if err == nil {
		t.Fatal("music2 的 repaint 未被拒 —— YuE2 没有局部重绘")
	}
	if !strings.Contains(err.Error(), "音乐重绘") {
		t.Fatalf("报错没有点明音乐重绘不支持: %v", err)
	}
}

// 反向:同页的 ACE-Step 仍可 repaint(它真有这个能力),引擎族判定不能顺手把它一起拒了。
func TestAceStepRepaintStillAllowed(t *testing.T) {
	if err := musicTaskTypeRejection("acestep", "repaint", "ace-step"); err != nil {
		t.Fatalf("ACE-Step 的 repaint 被误拒: %v", err)
	}
	if err := musicTaskTypeRejection(common.MusicEngineYue2, "repaint", "music2"); err == nil {
		t.Fatal("music2 的 repaint 应当被拒")
	}
	// cover / t2m 是 YuE2 的两个正经玩法,不能被这条闸连带
	for _, tt := range []string{"t2m", "cover", "tts"} {
		if err := musicTaskTypeRejection(common.MusicEngineYue2, tt, "music2"); err != nil {
			t.Fatalf("music2 的 %s 被误拒: %v", tt, err)
		}
	}
}
