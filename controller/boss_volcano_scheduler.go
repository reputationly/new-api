package controller

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

const bossVolcanoDailySyncHour = 8

var bossVolcanoDailySyncLocation = time.FixedZone("Asia/Shanghai", 8*3600)

var bossVolcanoDailySyncOnce sync.Once

// bossVolcanoDailySyncTime 返回 now 所在北京时间自然日的 08:00。
func bossVolcanoDailySyncTime(now time.Time) time.Time {
	t := now.In(bossVolcanoDailySyncLocation)
	return time.Date(t.Year(), t.Month(), t.Day(), bossVolcanoDailySyncHour, 0, 0, 0, bossVolcanoDailySyncLocation)
}

// nextBossVolcanoDailySyncDelay 返回距离下一个北京时间 08:00 的时长。
func nextBossVolcanoDailySyncDelay(now time.Time) time.Duration {
	target := bossVolcanoDailySyncTime(now)
	if !target.After(now) {
		target = target.AddDate(0, 0, 1)
	}
	return target.Sub(now)
}

// bossVolcanoAccountsNeedCatchUp 判断主节点启动时是否需要补跑今天 08:00 的同步。
// 已经完成今天 08:00 之后同步的账户不需要重复请求上游；未启用账户不参与判断。
func bossVolcanoAccountsNeedCatchUp(accounts []model.BossVolcanoAccount, now time.Time) bool {
	scheduled := bossVolcanoDailySyncTime(now)
	if now.Before(scheduled) {
		return false
	}
	cutoff := scheduled.Unix()
	for i := range accounts {
		if !accounts[i].Enabled {
			continue
		}
		if accounts[i].IdentityPending ||
			accounts[i].UsageSyncedAt < cutoff ||
			accounts[i].BillSyncedAt < cutoff {
			return true
		}
	}
	return false
}

// futureBossVolcanoRetryTimes 返回今天剩余的定时重试时间（08:15、09:00）。
// 已经过去的时间不再补跑；主同步本身已经刚刚执行过一次。
func futureBossVolcanoRetryTimes(now time.Time) []time.Time {
	today := now.In(bossVolcanoDailySyncLocation)
	candidates := []struct {
		hour   int
		minute int
	}{{8, 15}, {9, 0}}
	out := make([]time.Time, 0, len(candidates))
	for _, candidate := range candidates {
		target := time.Date(today.Year(), today.Month(), today.Day(),
			candidate.hour, candidate.minute, 0, 0, bossVolcanoDailySyncLocation)
		if target.After(now) {
			out = append(out, target)
		}
	}
	return out
}

func retryBossVolcanoDailySyncFailures(failedIDs []int) {
	if len(failedIDs) == 0 {
		return
	}
	pending := append([]int(nil), failedIDs...)
	for _, target := range futureBossVolcanoRetryTimes(time.Now()) {
		time.Sleep(time.Until(target))
		if len(pending) == 0 {
			return
		}
		onlyIDs := make(map[int]struct{}, len(pending))
		for _, id := range pending {
			onlyIDs[id] = struct{}{}
		}
		reason := target.In(bossVolcanoDailySyncLocation).Format("15:04") + " 重试"
		result, err := runBossVolcanoDailySync(reason, onlyIDs)
		if err != nil {
			common.SysError(fmt.Sprintf("全局看板火山每日重试（%s）提前结束：%v", reason, err))
			return
		}
		pending = result.failedIDs
	}
}

// StartBossVolcanoDailySyncTask 启动火山引擎每日同步（仅主节点）。
//
// 正常在每天北京时间 08:00 同步所有启用账户；主节点在 08:00 后重启时，
// 如果仍有启用账户没有完成当天 08:00 之后的同步，会补跑一次。
// 这里不做整点轮询：平时是一个 sleep 到下一个 08:00 的长定时器。
func StartBossVolcanoDailySyncTask() {
	bossVolcanoDailySyncOnce.Do(func() {
		if !common.IsMasterNode {
			return
		}
		go func() {
			common.SysLog("全局看板：火山引擎每日同步任务已启动（每天北京时间 08:00）")

			accounts, err := model.ListBossVolcanoAccounts()
			if err != nil {
				common.SysError("全局看板：火山每日同步启动补跑检查失败：" + err.Error())
			} else if bossVolcanoAccountsNeedCatchUp(accounts, time.Now()) {
				result, runErr := runBossVolcanoDailySync("启动补跑", nil)
				if runErr == nil {
					retryBossVolcanoDailySyncFailures(result.failedIDs)
				}
			}

			for {
				time.Sleep(nextBossVolcanoDailySyncDelay(time.Now()))
				result, runErr := runBossVolcanoDailySync("08:00", nil)
				if runErr == nil {
					retryBossVolcanoDailySyncFailures(result.failedIDs)
				}
			}
		}()
	})
}

func runBossVolcanoDailySync(reason string, onlyIDs map[int]struct{}) (bossVolcanoSyncResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	result, err := syncEnabledBossVolcanoAccounts(ctx, onlyIDs)
	if err != nil {
		common.SysError(fmt.Sprintf("全局看板火山每日同步（%s）加载账户失败：%v", reason, err))
		return result, err
	}
	if len(result.failures) > 0 {
		message := strings.Join(result.failures, "；")
		if len(message) > 2000 {
			message = message[:2000] + "…"
		}
		common.SysError(fmt.Sprintf(
			"全局看板火山每日同步（%s）：成功 %d，失败 %d：%s",
			reason, result.successes, len(result.failures), message))
		return result, nil
	}
	if result.successes == 0 {
		common.SysLog(fmt.Sprintf("全局看板火山每日同步（%s）：没有启用账户，跳过", reason))
		return result, nil
	}
	common.SysLog(fmt.Sprintf("全局看板火山每日同步（%s）完成：成功 %d 个账户", reason, result.successes))
	return result, nil
}
