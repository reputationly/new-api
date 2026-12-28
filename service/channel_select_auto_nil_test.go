package service

import (
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// auto 分组选路曾因 := 遮蔽外层 channel 变量，分组命中后仍向上返回 nil。
func TestCacheGetRandomSatisfiedChannel_AutoGroupReturnsSelectedChannel(t *testing.T) {
	truncate(t)
	require.NoError(t, model.DB.AutoMigrate(&model.Ability{}))
	require.NoError(t, model.DB.Exec("DELETE FROM abilities").Error)
	t.Cleanup(func() { model.DB.Exec("DELETE FROM abilities") })
	prevMem := common.MemoryCacheEnabled
	common.MemoryCacheEnabled = false
	t.Cleanup(func() { common.MemoryCacheEnabled = prevMem })
	withGroupsForDisableTest(t, `{"default":"默认"}`, ``, `["default"]`)

	priority := int64(0)
	weight := uint(100)
	require.NoError(t, model.DB.Create(&model.Channel{
		Id:       9650,
		Name:     "auto-nil-regression",
		Type:     1,
		Status:   common.ChannelStatusEnabled,
		Group:    "default",
		Models:   "gpt-auto-nil",
		Priority: &priority,
		Weight:   &weight,
	}).Error)
	require.NoError(t, model.DB.Create(&model.Ability{
		Group:     "default",
		Model:     "gpt-auto-nil",
		ChannelId: 9650,
		Enabled:   true,
		Priority:  &priority,
		Weight:    weight,
	}).Error)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	common.SetContextKey(c, constant.ContextKeyUserGroup, "default")
	retry := 0
	ch, _, err := CacheGetRandomSatisfiedChannel(&RetryParam{
		Ctx:        c,
		TokenGroup: "auto",
		ModelName:  "gpt-auto-nil",
		Retry:      &retry,
	})
	require.NoError(t, err)
	require.NotNil(t, ch, "auto 分组选到渠道后必须把这个渠道返回给调用方")
	require.Equal(t, 9650, ch.Id)
}
