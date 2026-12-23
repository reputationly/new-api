package model

import (
	"testing"

	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// 日志库可以和主库是不同类型：日志查询必须用 logGroupCol，不能借用主库的
// commonGroupCol。这里按最明显的错配场景（主库反引号、日志库 PG 双引号）验证。
func TestPlatformOverviewLogQueriesUseLogGroupColumn(t *testing.T) {
	origLogGroupCol := logGroupCol
	origCommonGroupCol := commonGroupCol
	t.Cleanup(func() {
		logGroupCol = origLogGroupCol
		commonGroupCol = origCommonGroupCol
	})
	logGroupCol = `"group"`
	commonGroupCol = "`group`"

	db, err := gorm.Open(postgres.Open("postgres://u:p@127.0.0.1:1/none?sslmode=disable"), &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
	})
	require.NoError(t, err)

	queries := map[string]func(*gorm.DB) *gorm.DB{
		"分组小时": func(tx *gorm.DB) *gorm.DB {
			return platformGroupHourUsageQuery(tx, 1000, 2000).Scan(&[]platformGroupHourRow{})
		},
		"分组模型": func(tx *gorm.DB) *gorm.DB {
			return platformGroupModelUsageQuery(tx, 1000, 2000).Scan(&[]platformGroupHourRow{})
		},
	}
	for name, build := range queries {
		t.Run(name, func(t *testing.T) {
			sql := db.ToSQL(func(tx *gorm.DB) *gorm.DB {
				return build(tx)
			})
			require.Contains(t, sql, `COALESCE("group", '')`)
			require.NotContains(t, sql, "COALESCE(`group`, '')")
		})
	}
}
