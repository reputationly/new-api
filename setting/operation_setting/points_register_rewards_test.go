package operation_setting

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/require"
)

func TestCheckRegisterPointsRewards(t *testing.T) {
	require.NoError(t, CheckRegisterPointsRewards("[]"))
	require.NoError(t, CheckRegisterPointsRewards(
		`[{"method":"password","enabled":true,"points":100,"expire_days":30},
		  {"method":"custom:12","enabled":false,"points":0,"expire_days":0}]`))

	bad := []struct {
		name string
		raw  string
		want string
	}{
		{"blank config", "", "不能为空"},
		{"whitespace config", "   ", "不能为空"},
		{"missing method", `[{"method":"","enabled":true,"points":10}]`, "缺少注册方式"},
		{"unknown builtin", `[{"method":"telegram","enabled":true,"points":10}]`, "未知的注册方式"},
		{"malformed custom", `[{"method":"custom:abc","enabled":true,"points":10}]`, "未知的注册方式"},
		{"zero custom id", `[{"method":"custom:0","enabled":true,"points":10}]`, "未知的注册方式"},
		{"non canonical custom", `[{"method":"custom:012","enabled":true,"points":10}]`, "未知的注册方式"},
		{"duplicate method", `[{"method":"password","enabled":true,"points":10},
			{"method":"password","enabled":false,"points":0}]`, "多条奖励规则"},
		{"enabled with zero points", `[{"method":"github","enabled":true,"points":0}]`, "积分必须大于 0"},
		{"negative points", `[{"method":"github","enabled":false,"points":-1}]`, "不能为负"},
		{"negative expire", `[{"method":"github","enabled":true,"points":1,"expire_days":-1}]`, "有效期"},
		{"expire too large", `[{"method":"github","enabled":true,"points":1,"expire_days":3651}]`, "有效期"},
		{"invalid json", `{`, ""},
	}
	for _, tc := range bad {
		err := CheckRegisterPointsRewards(tc.raw)
		require.Error(t, err, tc.name)
		if tc.want != "" {
			require.Contains(t, err.Error(), tc.want, tc.name)
		}
	}

	// 边界值：关闭时 points=0 合法；expire_days 0 与上限合法
	require.NoError(t, CheckRegisterPointsRewards(
		`[{"method":"github","enabled":false,"points":0,"expire_days":`+
			itoaForPointsTest(MaxPointsExpireDays)+`}]`))
}

func itoaForPointsTest(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

func TestGetRegisterPointsReward_ReturnsStoredRuleEvenWhenDisabled(t *testing.T) {
	withPoints(t, func(ps *PointsSetting) {
		ps.RegisterRewards = []RegisterPointsReward{
			{Method: RegisterMethodPassword, Enabled: true, Points: 50, ExpireDays: 7},
			{Method: CustomRegisterMethod(3), Enabled: false, Points: 20, ExpireDays: 0},
		}
	})

	rule, ok := GetRegisterPointsReward("password")
	require.True(t, ok)
	require.True(t, rule.Enabled)
	require.Equal(t, 50, rule.Points)
	require.Equal(t, 7, rule.ExpireDays)

	rule, ok = GetRegisterPointsReward("custom:3")
	require.True(t, ok)
	require.False(t, rule.Enabled, "停用规则也算存在，调用方不能回落旧全局配置")

	_, ok = GetRegisterPointsReward("custom:99")
	require.False(t, ok)
	_, ok = GetRegisterPointsReward("")
	require.False(t, ok)
}

func TestRegisterPointsReward_JSONRoundTrip(t *testing.T) {
	raw, err := common.Marshal([]RegisterPointsReward{
		{Method: CustomRegisterMethod(12), Enabled: true, Points: 100, ExpireDays: 30},
	})
	require.NoError(t, err)
	require.Contains(t, string(raw), `"expire_days":30`)

	var rules []RegisterPointsReward
	require.NoError(t, common.Unmarshal(raw, &rules))
	require.Len(t, rules, 1)
	require.Equal(t, "custom:12", rules[0].Method)
	require.True(t, rules[0].Enabled)
	require.Equal(t, 100, rules[0].Points)
	require.Equal(t, 30, rules[0].ExpireDays)

	var ps PointsSetting
	require.NoError(t, common.Unmarshal(
		[]byte(`{"enabled":true,"register_rewards":[{"method":"github","enabled":true,"points":9,"expire_days":2}]}`), &ps))
	require.Len(t, ps.RegisterRewards, 1)
	require.Equal(t, RegisterMethodGitHub, ps.RegisterRewards[0].Method)
}

func TestRegisterMethodHelpers(t *testing.T) {
	require.Equal(t, "custom:12", CustomRegisterMethod(12))
	id, ok := ParseCustomRegisterMethod("custom:12")
	require.True(t, ok)
	require.Equal(t, 12, id)
	_, ok = ParseCustomRegisterMethod("custom:0")
	require.False(t, ok)
	_, ok = ParseCustomRegisterMethod("custom:012")
	require.False(t, ok)
	_, ok = ParseCustomRegisterMethod("github")
	require.False(t, ok)

	require.True(t, IsBuiltinRegisterMethod("password"))
	require.True(t, IsBuiltinRegisterMethod("wechat"))
	require.False(t, IsBuiltinRegisterMethod("telegram"))
	require.True(t, IsKnownRegisterMethod("custom:1"))
	require.False(t, IsKnownRegisterMethod("custom:1x"))

	methods := BuiltinRegisterMethods()
	require.Len(t, methods, 6)
	require.Equal(t, RegisterMethodPassword, methods[0].Method)
	require.Equal(t, RegisterMethodWeChat, methods[5].Method)
	// 返回副本，调用方修改不影响全局顺序表
	methods[0].Method = "tampered"
	require.Equal(t, RegisterMethodPassword, BuiltinRegisterMethods()[0].Method)
}
