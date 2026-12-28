package model

// HasPotentialSubscriptionPayment 返回用户的活跃订阅是否可能为 modelName 付款：
// 有老式订阅额度（当前用尽也可能在预扣时重置，按可能有额度处理），或有覆盖该模型、
// 次数未用尽且算力点余额不为 0 的套餐权益。
//
// 供选路阶段判断本次请求是否以钱包/积分为主资金源。按渠道无关的保守口径判断：
// 限定了其他渠道的权益也算「可能被套餐覆盖」，避免为了优先走积分渠道而丢掉套餐权益。
func HasPotentialSubscriptionPayment(userId int, modelName string) (bool, error) {
	if userId <= 0 || modelName == "" {
		return false, nil
	}
	now := GetDBTimestamp()
	var subs []UserSubscription
	if err := DB.Where("user_id = ? AND status = ? AND end_time > ?", userId, "active", now).
		Find(&subs).Error; err != nil {
		return false, err
	}
	if len(subs) == 0 {
		return false, nil
	}
	// 老式额度：总数不为 0 即可能有额度（到期重置也可能补回），
	// 与新式套餐的「0 = 没有老式额度」区分开。命中即可直接返回，省掉下面几查。
	for _, sub := range subs {
		if sub.AmountTotal != 0 {
			return true, nil
		}
	}

	planIds := make([]int, 0, len(subs))
	seenPlan := make(map[int]struct{}, len(subs))
	subIds := make([]int, 0, len(subs))
	for _, sub := range subs {
		subIds = append(subIds, sub.Id)
		if _, ok := seenPlan[sub.PlanId]; ok {
			continue
		}
		seenPlan[sub.PlanId] = struct{}{}
		planIds = append(planIds, sub.PlanId)
	}

	var plans []SubscriptionPlan
	if err := DB.Where("id IN ?", planIds).Find(&plans).Error; err != nil {
		return false, err
	}
	plansById := make(map[int]*SubscriptionPlan, len(plans))
	for i := range plans {
		plansById[plans[i].Id] = &plans[i]
	}

	var entitlements []SubscriptionPlanEntitlement
	if err := DB.Where("plan_id IN ?", planIds).Find(&entitlements).Error; err != nil {
		return false, err
	}
	entitlementsByPlan := make(map[int][]SubscriptionPlanEntitlement, len(planIds))
	for _, ent := range entitlements {
		entitlementsByPlan[ent.PlanId] = append(entitlementsByPlan[ent.PlanId], ent)
	}

	var counters []UserSubscriptionEntitlement
	if err := DB.Where("user_subscription_id IN ?", subIds).Find(&counters).Error; err != nil {
		return false, err
	}
	counterOf := make(map[[2]int]UserSubscriptionEntitlement, len(counters))
	for _, counter := range counters {
		counterOf[[2]int{counter.UserSubscriptionId, counter.PlanEntitlementId}] = counter
	}

	for _, sub := range subs {
		plan := plansById[sub.PlanId]
		if plan == nil {
			continue
		}
		planEntitlements := entitlementsByPlan[sub.PlanId]
		if !noLegacyQuota(sub.AmountTotal, plan, len(planEntitlements) > 0) {
			// AmountTotal == 0 且不是新式套餐：老式「不限额度」。
			return true, nil
		}
		if sub.StartTime > now {
			continue
		}
		var computePointsAvailable int64
		computePointsLoaded := false
		for i := range planEntitlements {
			ent := &planEntitlements[i]
			if !ent.MatchesModel(modelName) {
				continue
			}
			counter, ok := counterOf[[2]int{sub.Id, ent.Id}]
			if !ok {
				continue
			}
			if counter.LimitCount > 0 && counter.UsedCount >= counter.LimitCount {
				continue
			}
			if ent.ConsumePoints {
				if !computePointsLoaded {
					balance, err := GetComputePointBalance(userId)
					if err != nil {
						return false, err
					}
					computePointsAvailable = balance.Available
					computePointsLoaded = true
				}
				if computePointsAvailable <= 0 {
					continue
				}
			}
			return true, nil
		}
	}
	return false, nil
}
