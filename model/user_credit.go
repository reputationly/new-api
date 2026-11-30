package model

import (
	"errors"
	"fmt"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/bytedance/gopkg/util/gopool"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// 信用账户（先用后付）的余额操作。与 Quota / PointsBalance 并列但性质不同：
// 消耗产生应收账款，回款时才确认收入。扣费侧的信用层见 service/（尚未实现）。
//
// 三个字段的关系恒等式，也是每日自洽校验的第三条：
//
//	Σ信用消耗 - Σ回款核销 == CreditUsed
//	可用信用 = CreditLimit - CreditUsed
//	CreditUsed >= CreditLimit 即欠款阻断

var (
	ErrCreditLimitBelowUsed    = errors.New("授信上限不得低于已用未结")
	ErrCreditSettleExceeds     = errors.New("核销额度超过已用未结或已被并发核销")
	ErrLegacyQuotaInsufficient = errors.New("用户额度不足")
)

// SetUserCreditLimit 设置授信上限（绝对值语义：运营填的是「这个客户的额度是多少」）。
//
// 已用包含尚未结转的负余额；行锁保证校验和修改使用同一份余额。
func SetUserCreditLimit(id int, limit int64) error {
	if limit < 0 {
		return errors.New("授信上限不能为负")
	}
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := creditUserForUpdate(tx, id)
		if err != nil {
			return err
		}
		var row User
		if err := user.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("quota", "credit_limit", "credit_used").Take(&row).Error; err != nil {
			return err
		}
		pending := max(0, -int64(row.Quota))
		used := row.CreditUsed
		unsettled := pending
		if limit == 0 && row.CreditLimit > 0 && pending > 0 {
			if err := settleOverdraftToCreditTx(user, pending).Error; err != nil {
				return err
			}
			used += pending
			unsettled = 0
		}
		if limit < used || limit-used < unsettled {
			// 拒绝关闭时回滚结转，仍由在途消费完成结算并记录授信承担额。
			return fmt.Errorf("%w：已用未结 %s，在途透支 %s", ErrCreditLimitBelowUsed,
				logger.FormatQuota(int(row.CreditUsed)), logger.FormatQuota(int(pending)))
		}
		return user.Update("credit_limit", limit).Error
	})
	if err != nil {
		return err
	}
	// 延迟双删：GetUserCache 未命中时读库、再异步回填缓存。若回填前读到的是改前的
	// 行，缓存会带着旧 CreditLimit 活到 TTL——hasCreditLine 据此把授信用户的 quota
	// 写入放进批量队列，结转读到旧 quota 而少结转。1 秒后再删一次清掉这次回填。
	gopool.Go(func() {
		time.Sleep(time.Second)
		if err := invalidateUserCache(id); err != nil {
			common.SysLog(fmt.Sprintf("delayed credit cache invalidation failed: user=%d err=%s", id, err.Error()))
		}
	})
	return invalidateUserCache(id)
}

// SettleUserCredit 回款核销：已用未结减少、累计已核销增加，额度随之恢复。
//
// WHERE credit_used >= ? 保证 credit_used 永不为负：核销额度超过欠款就是记错账，
// 宁可拒绝让运营重填，也不要把应收做成负数——那会让「客户欠平台多少」这个
// 风控指标失真，且无法从流水反推出错在哪一笔。三库兼容、并发安全。
func SettleUserCredit(id int, amount int64) error {
	if amount <= 0 {
		return errors.New("核销额度必须大于 0")
	}
	result := DB.Model(&User{}).
		Where("id = ? AND credit_used >= ?", id, amount).
		Updates(map[string]interface{}{
			"credit_used":    gorm.Expr("credit_used - ?", amount),
			"credit_settled": gorm.Expr("credit_settled + ?", amount),
		})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return ErrCreditSettleExceeds
	}
	return invalidateUserCache(id)
}

// GetUserCreditState 读取信用三元组（DB 权威值，不走缓存）。
// 低频场景：管理员弹窗展示、对账报表。扣费热路径的读取等信用层实现时再做缓存。
func GetUserCreditState(id int) (limit, used, settled int64, err error) {
	var u User
	if err = DB.Select("credit_limit", "credit_used", "credit_settled").
		Where("id = ?", id).First(&u).Error; err != nil {
		return 0, 0, 0, err
	}
	return u.CreditLimit, u.CreditUsed, u.CreditSettled, nil
}

// SettleOverdraftToCredit 把透支的负余额结转为信用欠款，返回本次结转额。
//
// 这是「授信接入扣费链路」的核心一步，也是唯一一步。扣费侧一行未改——照常扣
// User.Quota、照常允许短暂透支为负（DecreaseUserQuota 本就是无条件递减）；结算完成后
// 由本函数在剩余授信内把负余额挪进 CreditUsed，超出的部分留在 quota。
//
// 为什么不在扣费时按「先现金后信用」分流：那需要在扣费热路径上做两步条件更新，
// 且要改 HybridFunding 里那段被多轮 review 打磨过的分支。而结转方案同时避开了
// 「负余额即欠款」的两个坑——十余处无条件递减不会绕过授信上限（它们只在透支窗口内
// 有效，结转时统一归拢），User.Quota 对其余几十处读取方仍是「预付余额」而非净额。
//
// 透支窗口只存在于「扣费完成 → 结算结转」之间，且 quota 短暂为负在现有代码里本就允许。
//
// 用事务内「行锁读 + 条件更新」而非单条 UPDATE：单条语句写得出
// （SET credit_used = credit_used - quota, quota = 0）但拿不到结转额，
// 而日志要记 CreditConsumed。PG/MySQL 下 FOR UPDATE 让并发结算排队，条件更新必然命中——
// 纯乐观锁在单用户高 QPS 下会三次重试耗尽、整笔漏结转。SQLite 在读之前取得写锁。
//
// 读到的 quota 必须是最新值：授信用户的 quota 写入不走批量队列（见 hasCreditLine），
// 否则队列里未落库的补扣会让这里读到旧值而少结转。
// maxAmount 封顶本次结转额，取本次请求的实际消费额。
//
// 不封顶会导致并发归因错乱：同一客户两个请求都透支、都还没结算时，先结算的那个
// 会把两笔透支一起扫进自己的 CreditConsumed（日志记 2000 而它只消费了 1000），
// 后结算的记 0，于是前者的 CashConsumed = Quota − Points − Credit 变成负数。
// 聚合总额仍然对，但单条日志和按用户/模型的下钻会出现负值。
// 封顶后每个请求只认领自己那部分，剩下的留给对应请求的结算去结转。
func SettleOverdraftToCredit(id int, maxAmount int64) (settled int64, err error) {
	if maxAmount <= 0 {
		return 0, nil
	}
	// 无锁预检：每个钱包/混扣请求都会走到这里，未开授信或没有透支的（绝大多数）
	// 不该为此开事务、拿行锁——行锁会挡住同一用户并发的预扣 UPDATE。
	type overdraft struct {
		Quota       int
		CreditLimit int64
		CreditUsed  int64
	}
	var probe overdraft
	if err = DB.Model(&User{}).Where("id = ?", id).
		Select("quota", "credit_limit", "credit_used").Scan(&probe).Error; err != nil {
		return 0, err
	}
	if probe.CreditLimit <= 0 || probe.CreditLimit <= probe.CreditUsed || probe.Quota >= 0 {
		return 0, nil
	}
	for attempt := 0; attempt < 3; attempt++ {
		var done bool
		err = DB.Transaction(func(tx *gorm.DB) error {
			user, err := creditUserForUpdate(tx, id)
			if err != nil {
				return err
			}
			var row overdraft
			if err := user.Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("quota", "credit_limit", "credit_used").Scan(&row).Error; err != nil {
				return err
			}
			// 未开授信的用户不结转。他们的负余额来自结算补扣（服务已交付、允许欠费，
			// 见 WalletFunding.Settle），是预估不准造成的系统性透支，不是授信——
			// 把它记成应收账款没有依据，还会让「授信敞口」= limit − used 变成负数。
			// 保持为负 quota 即改动前的既有语义：下次充值自然填平，现金账照样自洽
			// （那笔超支已计入现金消耗，期初 − 消耗 == 负余额，等式成立）。
			amount := min(max(0, -int64(row.Quota)), maxAmount, max(0, row.CreditLimit-row.CreditUsed))
			if row.CreditLimit <= 0 || amount == 0 {
				done = true
				return nil
			}
			res := settleOverdraftToCreditTx(user.Where("quota = ?", row.Quota), amount)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 1 {
				settled = amount
				done = true
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
		if !done {
			continue
		}
		if settled > 0 {
			// 缓存失效失败**不能**让结转结果丢失：DB 里 credit_used 已经加上了，
			// 调用方若因这个错误把 settled 当成 0，消费日志就会记 CreditConsumed=0，
			// 而欠款真实存在——每日自洽校验会对信用账报假不平。
			// 缓存陈旧是可自愈的小问题（有 TTL、下次写入也会失效），只记日志。
			if cerr := invalidateUserCache(id); cerr != nil {
				common.SysLog(fmt.Sprintf(
					"credit settled but cache invalidation failed: user=%d amount=%d err=%s",
					id, settled, cerr.Error()))
			}
		}
		return settled, nil
	}
	common.SysLog(fmt.Sprintf("overdraft settle gave up after retries (user=%d); quota stays negative", id))
	return 0, nil
}

func settleOverdraftToCreditTx(user *gorm.DB, amount int64) *gorm.DB {
	return user.Updates(map[string]interface{}{
		"credit_used": gorm.Expr("credit_used + ?", amount),
		// 加而非置 0：封顶后可能只结转了一部分，余下由对应请求结算。
		"quota": gorm.Expr("quota + ?", amount),
	})
}

// ChargeLegacyWallet records only the overdraft created by this charge.
func ChargeLegacyWallet(id, amount int) (int, error) {
	return chargeLegacyWallet(id, amount, false)
}

func ChargeLegacyWalletForced(id, amount int) (int, error) {
	return chargeLegacyWallet(id, amount, true)
}

func GetLegacyWalletAvailableQuota(id int) (int64, error) {
	if !hasCreditLine(id) {
		quota, err := GetUserQuota(id, false)
		return int64(quota), err
	}
	user, err := GetUserCache(id)
	if err != nil {
		return 0, err
	}
	return int64(user.Quota) + max(0, user.CreditLimit-user.CreditUsed), nil
}

func chargeLegacyWallet(id, amount int, force bool) (int, error) {
	if amount <= 0 {
		return 0, nil
	}
	if !hasCreditLine(id) {
		return 0, DecreaseUserQuota(id, amount, false)
	}
	var credit int
	var walletOnly bool
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := creditUserForUpdate(tx, id)
		if err != nil {
			return err
		}
		var row User
		if err := user.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("quota", "credit_limit", "credit_used").Take(&row).Error; err != nil {
			return err
		}
		if row.CreditLimit <= 0 {
			walletOnly = true
			return nil
		}
		pending := max(0, -int64(row.Quota))
		remaining := row.CreditLimit - row.CreditUsed
		if !force && int64(row.Quota)-int64(amount) < -remaining {
			return ErrLegacyQuotaInsufficient
		}
		overdraft := int64(amount - min(amount, max(0, row.Quota)))
		credit = int(min(overdraft, max(0, remaining-pending)))
		if err := user.Update("quota", gorm.Expr("quota - ?", amount)).Error; err != nil {
			return err
		}
		if credit > 0 {
			return settleOverdraftToCreditTx(user, int64(credit)).Error
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if walletOnly {
		return 0, DecreaseUserQuota(id, amount, false)
	}
	if err := invalidateUserCache(id); err != nil {
		common.SysLog(fmt.Sprintf("legacy wallet charged but cache invalidation failed: user=%d err=%s", id, err))
	}
	return credit, nil
}

func creditUserForUpdate(tx *gorm.DB, id int) (*gorm.DB, error) {
	user := tx.Model(&User{}).Where("id = ?", id).Session(&gorm.Session{})
	// SQLite 不支持 FOR UPDATE，先用空操作 UPDATE 取得写锁，避免读后升级锁失败。
	if tx.Dialector.Name() == common.DatabaseTypeSQLite {
		if err := user.UpdateColumn("credit_used", gorm.Expr("credit_used")).Error; err != nil {
			return nil, err
		}
	}
	return user, nil
}

// ReduceUserCreditUsed 冲销欠款（退款原路返回授信，不是回款核销）。
//
// 与 SettleUserCredit 的区别：那个是客户真的付了钱、要计营收并累加 CreditSettled；
// 这个是服务没交付所以欠款本就不该存在，只减 CreditUsed、不动 CreditSettled、不计营收。
// 混用会让「累计已回款」虚高，对账时看到一笔并不存在的回款。
//
// 加锁后按最新欠款计算，返回事务实际冲销额。
func ReduceUserCreditUsed(id int, amount int64) (int64, error) {
	if amount <= 0 {
		return 0, nil
	}
	var reduced int64
	err := DB.Transaction(func(tx *gorm.DB) error {
		user, err := creditUserForUpdate(tx, id)
		if err != nil {
			return err
		}
		var row struct{ CreditUsed int64 }
		if err := user.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("credit_used").Scan(&row).Error; err != nil {
			return err
		}
		reduced = min(amount, max(row.CreditUsed, 0))
		if reduced == 0 {
			return nil
		}
		return user.Update("credit_used", gorm.Expr("credit_used - ?", reduced)).Error
	})
	if err != nil {
		return 0, err
	}
	if reduced > 0 {
		if err := invalidateUserCache(id); err != nil {
			common.SysLog(fmt.Sprintf("credit reduced but cache invalidation failed: user=%d amount=%d err=%s", id, reduced, err))
		}
	}
	return reduced, nil
}

// TryDecreaseUserQuotaWithinCredit 条件扣减：允许透支，但透支后的负余额不得超过
// 可用授信（credit_limit − credit_used）。未开授信的用户等价于原来的「余额必须充足」。
//
// 给混扣路径用。HybridFunding 的预扣走 TryDecreaseUserQuota（要求余额充足、绝不透支），
// 那道门对授信客户是关死的：可用额检查把授信算进去放行了，预扣却因为钱包不足而
// 403——持有营销积分的授信客户会被完全挡在门外。
//
// 条件写在 WHERE 里，三库通吃且并发安全：两个请求同时扣时，第二个会因为
// credit_used 已被第一个推高而自动落在上限内或失败，不会双双越过授信上限。
func TryDecreaseUserQuotaWithinCredit(id int, amount int) (ok bool, err error) {
	if amount <= 0 {
		return true, nil
	}
	result := DB.Model(&User{}).
		Where("id = ? AND quota - ? >= -(credit_limit - credit_used)", id, amount).
		Update("quota", gorm.Expr("quota - ?", amount))
	if result.Error != nil {
		return false, result.Error
	}
	if result.RowsAffected == 0 {
		return false, nil
	}
	if cerr := cacheDecrUserQuota(id, int64(amount)); cerr != nil {
		common.SysLog("failed to sync quota cache after credit-aware decrease: " + cerr.Error())
	}
	return true, nil
}
