package gpustackplus

import (
	"os"
	"strings"
	"testing"
)

// 分层图像在产物审核不可用时的降级接线检查（与单图 503 的口径刻意不同：
// 分层手上有完整 base64，本身就是非 OBS 交付形态，降级交付而不是拒单）。
// 行为侧没法单测——RewriteImageResponseToOBS 真的要往 OBS PUT 对象，
// 仓库里没有假 OBS 服务端 harness。
func TestLayeredModerationUnavailableDegradesToBase64(t *testing.T) {
	b, err := os.ReadFile("adaptor.go")
	if err != nil {
		t.Fatalf("读取 adaptor.go 失败: %v", err)
	}
	src := string(b)

	// 只看 doLayeredImageResponse 的函数体。
	start := strings.Index(src, "func (a *Adaptor) doLayeredImageResponse")
	end := strings.Index(src, "func layeredPlaceholderUsage")
	if start < 0 || end < 0 || end <= start {
		t.Fatal("找不到 doLayeredImageResponse 函数体，这条测试的立论要重写")
	}
	body := src[start:end]

	unavailIdx := strings.Index(body, "if mr.Unavailable {")
	if unavailIdx < 0 {
		t.Fatal("分层路径找不到 mr.Unavailable 分支")
	}
	window := body[unavailIdx:]
	if !strings.Contains(window, "moderation.DeleteOBSOutputKeys(") {
		t.Fatal("降级前必须删掉 OBS 产物")
	}
	if !strings.Contains(window, "service.IOCopyBytesGracefully(c, resp, jsonBytes)") {
		t.Fatal("审核不可用必须降级回原始 base64 交付（与未启用审核的分支同形态）")
	}
	if !strings.Contains(window, "return layeredPlaceholderUsage(), nil") {
		t.Fatal("降级交付不是错误——不能 return error，否则用户拿不到已经烧掉算力的图")
	}
	if strings.Contains(window[:strings.Index(window, "return layeredPlaceholderUsage(), nil")], "StatusServiceUnavailable") {
		t.Fatal("分层路径有 base64 可降级，不该按基础设施失败 503")
	}

	// OBS key 登记必须排在审核循环之后：被拦/降级的产物不能进任务记录。
	modIdx := strings.Index(body, "moderation.ModerateImageOutput(")
	appendIdx := strings.Index(body, "relaycommon.AppendSyncImageOBSKeys(")
	if modIdx < 0 || appendIdx < 0 || appendIdx < modIdx {
		t.Fatal("AppendSyncImageOBSKeys 必须在审核循环通过之后才执行")
	}
}
