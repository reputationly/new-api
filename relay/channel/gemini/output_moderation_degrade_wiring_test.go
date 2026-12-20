package gemini

import (
	"os"
	"strings"
	"testing"
)

// Gemini inline 图片在产物审核不可用时的降级接线检查。
//
// inlineData(base64) 本身就是非 OBS 交付形态：审核挂了删掉 OBS 留档、退回 b64
// 原样交付即可，犯不着为此拒单。行为侧没法单测——PersistInlineImageToOBS 真的
// 往 OBS PUT 对象，仓库里没有假 OBS 服务端 harness。
func TestGeminiInlineModerationUnavailableFallsBackToB64(t *testing.T) {
	hook, err := os.ReadFile("image_task_hook.go")
	if err != nil {
		t.Fatalf("读取 image_task_hook.go 失败: %v", err)
	}
	src := string(hook)

	unavailIdx := strings.Index(src, "if mr := moderation.ModerateOBSImageOutput(ctx, modReq, key); mr.Unavailable {")
	if unavailIdx < 0 {
		t.Fatal("persistGeminiInlineImages 找不到 Unavailable 分支")
	}
	window := src[unavailIdx:]
	end := strings.Index(window, "} else if mr.Blocked {")
	if end < 0 {
		t.Fatal("Unavailable 分支结构变了，这条测试的立论要重写")
	}
	window = window[:end]
	if !strings.Contains(window, "moderation.DeleteOBSOutputKeys(ctx, writtenKeys)") {
		t.Fatal("降级前必须删掉已落盘的全部 OBS 对象")
	}
	if !strings.Contains(window, "return nil, nil") {
		t.Fatal("审核不可用应返回 (nil, nil) 让调用方退回 b64，而不是返回 error 拒单")
	}
	// key 登记必须攒到循环结束后一次做——中途失败的图不能进任务记录。
	if strings.Contains(window, "AppendSyncImageOBSKeys") {
		t.Fatal("循环内不该再逐张登记 key")
	}
	if !strings.Contains(src, "if len(passedKeys) > 0 {\n\t\trelaycommon.AppendSyncImageOBSKeys(c, passedKeys...)\n\t}") {
		t.Fatal("AppendSyncImageOBSKeys 必须在循环全部通过后一次性执行")
	}

	// 调用方一侧：Unavailable 已经不会再从 persistGeminiInlineImages 返回，
	// relay-gemini.go 不该再有它的 503 分支。
	relay, err := os.ReadFile("relay-gemini.go")
	if err != nil {
		t.Fatalf("读取 relay-gemini.go 失败: %v", err)
	}
	if strings.Contains(string(relay), "modResult.Unavailable") {
		t.Fatal("persistGeminiInlineImages 的 Unavailable 已改为 (nil, nil) 降级，调用方的 503 分支是死代码")
	}
}
