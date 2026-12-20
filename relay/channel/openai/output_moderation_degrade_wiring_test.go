package openai

import (
	"os"
	"strings"
	"testing"
)

// 同步图片产物审核不可用时的降级接线检查。
//
// 行为侧没法单测：RewriteImageResponseToOBS 真的往 OBS PUT 对象，没有假 OBS
// 服务端 harness。但「审核挂了不该拒单、该降级回原始响应交付」这个决定一旦
// 被改回 503，用户侧就是全站生图失败——用源码断言钉住降级路径的关键步骤。
func TestSyncImageModerationUnavailableDegrades(t *testing.T) {
	b, err := os.ReadFile("relay-openai.go")
	if err != nil {
		t.Fatalf("读取 relay-openai.go 失败: %v", err)
	}
	src := string(b)

	// 落 OBS 之前必须留一份原始响应，否则降级没有东西可交付。
	if !strings.Contains(src, "originalBody := responseBody") {
		t.Fatal("落 OBS 前没有保存原始响应——审核不可用时无东西可降级交付")
	}
	// Unavailable 分支：删除 OBS 产物、恢复原始响应、不报错返回。
	unavailIdx := strings.Index(src, "if mr.Unavailable {")
	if unavailIdx < 0 {
		t.Fatal("找不到 mr.Unavailable 分支")
	}
	window := src[unavailIdx:strings.Index(src[unavailIdx:], "\n\t\t\t\t\tif mr.Blocked {")+unavailIdx]
	if !strings.Contains(window, "moderation.DeleteOBSOutputKeys(") {
		t.Fatal("降级前必须删掉 OBS 产物——不能把未审对象留在桶里")
	}
	if !strings.Contains(window, "responseBody = originalBody") {
		t.Fatal("审核不可用必须降级回原始响应（上游 url / b64 不经过我方 OBS）")
	}
	if strings.Contains(window, "StatusServiceUnavailable") || strings.Contains(window, "return &usageResp") {
		t.Fatal("审核不可用不该拒单——有非 OBS 交付形态时应降级交付而不是 503")
	}
	// OBS key 只有在全部通过审核后才登记为同步任务结果。
	if !strings.Contains(src, "if allPassed {\n\t\t\t\t\trelaycommon.AppendSyncImageOBSKeys(c, obsKeys...)\n\t\t\t\t}") {
		t.Fatal("AppendSyncImageOBSKeys 必须只在全部审核通过后执行——被降级/拦截的产物不该进任务记录")
	}
}
