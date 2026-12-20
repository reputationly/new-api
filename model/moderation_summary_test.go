package model

import (
	"fmt"
	"testing"
	"time"
)

func TestGetModerationLogSummaryAndStageFilters(t *testing.T) {
	if err := DB.AutoMigrate(&ModerationLog{}); err != nil {
		t.Fatalf("建表失败: %v", err)
	}
	rid := fmt.Sprintf("summary-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_ = DB.Where("request_id = ?", rid).Delete(&ModerationLog{}).Error
	})

	rows := []ModerationLog{
		{RequestId: rid, Action: ModerationActionBlock, Enforced: true, Stage: "prompt", Provider: "L1", CreatedAt: time.Now().Unix()},
		{RequestId: rid, Action: ModerationActionBlock, Enforced: false, Stage: "input_media", Provider: "L2", CreatedAt: time.Now().Unix()},
		{RequestId: rid, Action: ModerationActionError, Enforced: false, Stage: "output", Provider: "L2", CreatedAt: time.Now().Unix()},
		{RequestId: rid, Action: ModerationActionPass, Enforced: false, Stage: "prompt", Provider: "L0", CreatedAt: time.Now().Unix()},
		{RequestId: rid, Action: ModerationActionReview, Enforced: false, Stage: "prompt", Provider: "L1", CreatedAt: time.Now().Unix()},
	}
	if err := DB.Create(&rows).Error; err != nil {
		t.Fatalf("造数据失败: %v", err)
	}

	sum, err := GetModerationLogSummary(ModerationLogQuery{RequestId: rid})
	if err != nil {
		t.Fatalf("GetModerationLogSummary: %v", err)
	}
	if sum.Total != 5 || sum.Blocked != 1 || sum.ObserveHit != 1 ||
		sum.Errors != 1 || sum.Pass != 1 || sum.Review != 1 {
		t.Fatalf("摘要错误: %+v", sum)
	}

	// stage / provider 筛选必须和列表口径一致。
	logs, total, err := GetModerationLogs(ModerationLogQuery{RequestId: rid, Stage: "output", Provider: "L2", PageSize: 10})
	if err != nil {
		t.Fatalf("GetModerationLogs stage/provider: %v", err)
	}
	if total != 1 || len(logs) != 1 || logs[0].Action != ModerationActionError {
		t.Fatalf("stage/provider 筛选错误: total=%d logs=%+v", total, logs)
	}
	sub, err := GetModerationLogSummary(ModerationLogQuery{RequestId: rid, Stage: "output", Provider: "L2"})
	if err != nil {
		t.Fatalf("GetModerationLogSummary stage/provider: %v", err)
	}
	if sub.Total != 1 || sub.Errors != 1 {
		t.Fatalf("stage/provider 摘要错误: %+v", sub)
	}

	// enforced 只筛选「真拦截 / 未执行」，不能把 observe 的 block 塞进 blocked。
	yes := true
	logs, total, err = GetModerationLogs(ModerationLogQuery{RequestId: rid, Enforced: &yes, PageSize: 10})
	if err != nil {
		t.Fatalf("GetModerationLogs enforced: %v", err)
	}
	if total != 1 || len(logs) != 1 || !logs[0].Enforced {
		t.Fatalf("enforced=true 筛选错误: total=%d logs=%+v", total, logs)
	}
	no := false
	sub, err = GetModerationLogSummary(ModerationLogQuery{RequestId: rid, Enforced: &no})
	if err != nil {
		t.Fatalf("GetModerationLogSummary enforced: %v", err)
	}
	if sub.Total != 4 {
		t.Fatalf("enforced=false 应剩 4 条，得到 %+v", sub)
	}
}
