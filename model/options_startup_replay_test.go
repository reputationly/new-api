package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/system_setting"
	"github.com/stretchr/testify/require"
)

func TestStartupOptionReplayAppliesRuntimeDefaultMismatch(t *testing.T) {
	db := setupOptionTransactionTestDB(t)
	require.NoError(t, db.Create(&Option{Key: "ServerAddress", Value: ""}).Error)
	withOptionMap(t)

	previousServerAddress := system_setting.ServerAddress
	system_setting.ServerAddress = "http://localhost:3000"
	t.Cleanup(func() { system_setting.ServerAddress = previousServerAddress })

	common.OptionMapRWMutex.Lock()
	common.OptionMap["ServerAddress"] = ""
	common.OptionMapRWMutex.Unlock()

	// 占位值与数据库值相同，但运行时变量仍是 Go 默认值。启动首次加载不能跳过，
	// 否则库里显式配置的空 ServerAddress 不会生效。
	loadOptionsFromDatabase(true)
	require.Empty(t, system_setting.ServerAddress)
}
