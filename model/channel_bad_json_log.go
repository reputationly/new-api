package model

import (
	"fmt"
	"hash/fnv"
	"sync"

	"github.com/QuantumNous/new-api/common"
)

type channelBadJSONLogKey struct {
	channelID int
	field     string
}

// badChannelJSONLogFingerprints 记录每个渠道每个 JSON 字段最近一次已告警的坏内容指纹。
// 同一份坏内容被请求路径反复读取时只提示一次；内容变化后仍会重新提示。
// 每个渠道最多留下 setting / other_settings 两条记录，规模随渠道数有界。
var badChannelJSONLogFingerprints sync.Map

func logChannelBadJSONOnce(channelID int, field, raw string, parseErr error) {
	hasher := fnv.New64a()
	_, _ = hasher.Write([]byte(raw))
	fingerprint := hasher.Sum64()
	key := channelBadJSONLogKey{channelID: channelID, field: field}
	if previous, loaded := badChannelJSONLogFingerprints.LoadOrStore(key, fingerprint); loaded {
		if previous.(uint64) == fingerprint {
			return
		}
		badChannelJSONLogFingerprints.Store(key, fingerprint)
	}
	common.SysLog(fmt.Sprintf("failed to unmarshal setting: channel_id=%d, error=%v", channelID, parseErr))
}
