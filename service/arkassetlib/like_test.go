package arkassetlib

import (
	"testing"

	"github.com/QuantumNous/new-api/model"
)

// 修复项 6：LIKE 转义跨库一致（SQLite 无默认转义符）——名称含 _ 与 % 的模糊查询
// 必须按字面匹配，且不误伤其他行。
func TestEscapeLikeSqliteSemantics(t *testing.T) {
	fx := setupActionTest(t)
	env := fx.env(t, fx.userA)
	seed := []string{"100%done", "100Xdone", "a_b", "axb", "plain"}
	for i, n := range seed {
		row := model.ArkAssetGroup{
			UserId: fx.userA, ScopeHash: env.ScopeHash, UpstreamGroupId: "lk-" + n + "-" + string(rune('a'+i)),
			GroupType: model.ArkAssetGroupTypeAIGC, Source: model.ArkAssetSourceApi, Name: n,
		}
		if err := fx.db.Create(&row).Error; err != nil {
			t.Fatalf("seed %s: %v", n, err)
		}
	}

	matches := func(kw string) []string {
		var names []string
		fx.db.Model(&model.ArkAssetGroup{}).
			Where("name LIKE ? ESCAPE '!'", "%"+EscapeLike(kw)+"%").
			Order("name").Pluck("name", &names)
		return names
	}

	// 字面值 %：只命中真含 % 的，不命中 100Xdone。
	got := matches("100%")
	if len(got) != 1 || got[0] != "100%done" {
		t.Fatalf("%% must be literal, got %v", got)
	}
	// 字面值 _：只命中 a_b，不命中 axb。
	got = matches("a_b")
	if len(got) != 1 || got[0] != "a_b" {
		t.Fatalf("_ must be literal, got %v", got)
	}
	// 普通子串照常模糊。
	got = matches("done")
	if len(got) != 2 {
		t.Fatalf("plain substring must match both, got %v", got)
	}
}
