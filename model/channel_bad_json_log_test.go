package model

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func clearBadChannelJSONLogForTest(channelID int) {
	badChannelJSONLogFingerprints.Range(func(key, _ any) bool {
		if typed, ok := key.(channelBadJSONLogKey); ok && typed.channelID == channelID {
			badChannelJSONLogFingerprints.Delete(key)
		}
		return true
	})
}

func TestChannelBadJSONLogsDeduplicatedByContent(t *testing.T) {
	const channelID = 990001
	clearBadChannelJSONLogForTest(channelID)
	t.Cleanup(func() { clearBadChannelJSONLogForTest(channelID) })

	var output bytes.Buffer
	common.LogWriterMu.Lock()
	previousWriter := gin.DefaultWriter
	gin.DefaultWriter = &output
	common.LogWriterMu.Unlock()
	t.Cleanup(func() {
		common.LogWriterMu.Lock()
		gin.DefaultWriter = previousWriter
		common.LogWriterMu.Unlock()
	})

	badSetting := `{bad-setting`
	channel := &Channel{Id: channelID, Setting: &badSetting, OtherSettings: `{bad-other-settings`}
	countLogs := func() int {
		return strings.Count(output.String(), fmt.Sprintf("failed to unmarshal setting: channel_id=%d", channelID))
	}

	channel.GetSetting()
	channel.GetSetting()
	require.Equal(t, 1, countLogs(), "同一渠道同一字段的相同坏 JSON 只应告警一次")

	changedSetting := `{bad-setting-changed`
	channel.Setting = &changedSetting
	channel.GetSetting()
	require.Equal(t, 2, countLogs(), "坏内容变化后应重新告警")

	channel.GetOtherSettings()
	channel.GetOtherSettings()
	require.Equal(t, 3, countLogs(), "OtherSettings 与 Setting 独立计数，同样内容只告警一次")
}
