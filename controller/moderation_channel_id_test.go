package controller

import (
	"net/http/httptest"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/gin-gonic/gin"
)

func TestModerationChannelIDForRequestBeforeChannelMetaInit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Set("channel_id", 77)

	// 同步 relay 在审核点还没有 InitChannelMeta；ChannelMeta 为 nil 时必须从 context
	// 取首次选中的渠道，不能读内嵌字段（会 panic），也不能直接返回 0（渠道覆盖失效）。
	if got := moderationChannelIDForRequest(c, &relaycommon.RelayInfo{}); got != 77 {
		t.Fatalf("ChannelMeta 未初始化时应从 context 取 channel id，得到 %d", got)
	}
	info := &relaycommon.RelayInfo{
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 88},
	}
	if got := moderationChannelIDForRequest(c, info); got != 88 {
		t.Fatalf("ChannelMeta 已初始化时应使用 relayInfo 的 channel id，得到 %d", got)
	}
}
