package moderation

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/QuantumNous/new-api/types"
)

// withDeadImageEndpoint 配一个必然连不上的图片审核节点，模拟审核服务整体挂掉。
func withDeadImageEndpoint(t *testing.T) {
	t.Helper()
	s := system_setting.GetModerationSettings()
	origMode, origOut, origEndpoints, origFailOpen := s.Mode, s.OutputMode, s.Endpoints, s.FailOpen
	t.Cleanup(func() { s.Mode, s.OutputMode, s.Endpoints, s.FailOpen = origMode, origOut, origEndpoints, origFailOpen })
	s.Endpoints = []system_setting.ModerationEndpoint{{
		Name: "dead", BaseURL: "http://127.0.0.1:1", Model: "x",
		Modality: ModalityImage, TimeoutMS: 200, Enabled: true,
	}}
}

// 产物阶段永远 fail-close：即使开了 fail_open，审核节点挂掉时产物也必须按
// 「未能完成审核」收口（Blocked=true 落库 enforced），由调用方删 OBS 对象后
// 降级或失败退款。OBS 产物不允许未审交付——输入侧放行还有「内容在用户手里、
// 我方只是转发」的辩解，产物可是我方存储直接对外发。
func TestOutputStageErrorIsFailCloseEvenWithFailOpen(t *testing.T) {
	withDeadImageEndpoint(t)
	s := system_setting.GetModerationSettings()
	s.OutputMode = system_setting.ModerationModeBlocking
	s.FailOpen = true

	items := []MediaItem{{URL: testImagePNG, Type: types.FileTypeImage, Field: "result"}}
	req := &Request{UserId: 1, Group: "default", ModelName: "gpt-image-1", Stage: StageOutput}

	ClearAllFreezes()
	closeBefore, openBefore := FailCloseCount(), FailOpenCount()
	got := ModerateMedia(context.Background(), req, items)
	if !got.Blocked {
		t.Fatal("产物阶段即使 fail_open 开启也必须按 fail-close 收口")
	}
	if got.Action != ActionError {
		t.Fatalf("判定本身仍应记为 error（供调用方判 Unavailable），得到 %v", got.Action)
	}
	if got.Reason == "" {
		t.Fatal("fail-close 必须给出面向用户的原因")
	}
	if FailCloseCount() <= closeBefore {
		t.Fatal("产物阶段的审核故障必须计 fail-close")
	}
	if FailOpenCount() != openBefore {
		t.Fatal("产物阶段不能计 fail-open——它没有放行任何东西")
	}
}

// 回归：输入侧媒体在同样的故障下仍按 fail_open 放行——产物侧的 fail-close
// 不能误伤输入链的既定取舍。
func TestInputMediaStageErrorStillHonorsFailOpen(t *testing.T) {
	withDeadImageEndpoint(t)
	s := system_setting.GetModerationSettings()
	s.Mode = system_setting.ModerationModeBlocking
	s.FailOpen = true

	items := []MediaItem{{URL: testImagePNG, Type: types.FileTypeImage, Field: "img"}}
	req := &Request{UserId: 1, Group: "default", ModelName: "gpt-4o", Stage: StageInputMedia}

	ClearAllFreezes()
	openBefore := FailOpenCount()
	got := ModerateMedia(context.Background(), req, items)
	if got.Blocked {
		t.Fatalf("输入侧 fail_open 开启时审核不可用必须放行，得到 reason=%q", got.Reason)
	}
	if got.Action != ActionError {
		t.Fatalf("放行时判定仍应是 error，得到 %v", got.Action)
	}
	if FailOpenCount() <= openBefore {
		t.Fatal("输入侧放行必须计 fail-open")
	}
}

// 同步产物入口：blocking + fail_open 下审核节点异常必须返回 Unavailable
// （不是内容拦截、也不是放行）。
func TestModerateImageOutputUnavailableIgnoresFailOpen(t *testing.T) {
	withDeadImageEndpoint(t)
	s := system_setting.GetModerationSettings()
	s.OutputMode = system_setting.ModerationModeBlocking
	s.FailOpen = true

	ClearAllFreezes()
	res := ModerateImageOutput(context.Background(), &Request{
		UserId: 1, Group: "default", ModelName: "gpt-image-1",
	}, testImagePNG)
	if !res.Unavailable {
		t.Fatalf("审核节点异常应返回 Unavailable，得到 %+v", res)
	}
	if res.Blocked {
		t.Fatal("审核不可用不是内容违规，不能按 Blocked 计费")
	}
}

// 异步产物入口同口径：blocking + fail_open 下审核节点异常返回 Unavailable。
//
// 需要签名能签出来才能走到审核节点——签名是本地 HMAC，配上 endpoint/bucket/AK/SK
// 即可，不会真的访问 OBS（审核节点异常不是 block，不触发取证下载）。
func TestModerateTaskOutputUnavailableIgnoresFailOpen(t *testing.T) {
	withDeadImageEndpoint(t)
	s := system_setting.GetModerationSettings()
	s.OutputMode = system_setting.ModerationModeBlocking
	s.FailOpen = true

	ms := system_setting.GetMediaStorageSettings()
	origMS := *ms
	t.Cleanup(func() { *ms = origMS })
	ms.Enabled = true
	ms.Endpoint = "https://obs.example.com"
	ms.Region = "cn-test-1"
	ms.Bucket = "test-bucket"
	ms.AccessKeyID = "test-ak"
	ms.SecretAccessKey = "test-sk"

	task := &model.Task{TaskID: "out-failclose-1", Action: constant.TaskActionImageGenerate}
	task.Properties.OriginModelName = "gpt-image-1"

	ClearAllFreezes()
	closeBefore := FailCloseCount()
	res := ModerateTaskOutput(context.Background(), task, "obs://t2i/2026/12/20/1/x.png", "")
	if !res.Unavailable {
		t.Fatalf("审核节点异常应返回 Unavailable，得到 %+v", res)
	}
	if res.Blocked {
		t.Fatal("审核不可用不是内容违规，不能按 Blocked 计费")
	}
	// 签名失败也会返回 Unavailable（见 TestOBSOutputWithoutSignedURLIsNotPassed），
	// 光有上面的断言分不清两条路。fail-close 计数 +1 证明确实走到了审核节点、
	// 是节点错误被 fail-close 收口。
	if FailCloseCount() <= closeBefore {
		t.Fatal("fail-close 计数未增——这条用例可能根本没走到审核节点（签名失败了？）")
	}
}
