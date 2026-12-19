package model

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/QuantumNous/new-api/common"

	"github.com/samber/lo"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Ability struct {
	Group     string  `json:"group" gorm:"type:varchar(64);primaryKey;autoIncrement:false"`
	Model     string  `json:"model" gorm:"type:varchar(255);primaryKey;autoIncrement:false"`
	ChannelId int     `json:"channel_id" gorm:"primaryKey;autoIncrement:false;index"`
	Enabled   bool    `json:"enabled"`
	Priority  *int64  `json:"priority" gorm:"bigint;default:0;index"`
	Weight    uint    `json:"weight" gorm:"default:0;index"`
	Tag       *string `json:"tag" gorm:"index"`
}

type AbilityWithChannel struct {
	Ability
	ChannelType int `json:"channel_type"`
}

func GetAllEnableAbilityWithChannels() ([]AbilityWithChannel, error) {
	var abilities []AbilityWithChannel
	err := DB.Table("abilities").
		Select("abilities.*, channels.type as channel_type").
		Joins("left join channels on abilities.channel_id = channels.id").
		Where("abilities.enabled = ?", true).
		Scan(&abilities).Error
	return abilities, err
}

// GetAllAbilityWithChannels 同 GetAllEnableAbilityWithChannels，但不按 enabled 过滤。
//
// 只用于「把模型名展开到元数据」这类**解释性**查询（见 GetResolvedModelMeta）：一个模型
// 可能因为渠道停用而不在任何启用集合里，那时按启用集合展开会漏掉它的名称规则匹配，
// 让诊断页误报"没有元数据行"。路由/定价这些真正参与分发的路径仍用启用集合。
func GetAllAbilityWithChannels() ([]AbilityWithChannel, error) {
	var abilities []AbilityWithChannel
	err := DB.Table("abilities").
		Select("abilities.*, channels.type as channel_type").
		Joins("left join channels on abilities.channel_id = channels.id").
		Scan(&abilities).Error
	return abilities, err
}

func GetGroupEnabledModels(group string) []string {
	var models []string
	// Find distinct models
	DB.Table("abilities").Where(commonGroupCol+" = ? and enabled = ?", group, true).Distinct("model").Pluck("model", &models)
	// abilities 在建表时已经排除了内部名，这里再滤一次是纵深防御：渠道保存异常或
	// 直接改库之后，残留的 ability 不能让本该隐藏的名字重新出现在 /v1/models。
	return FilterHiddenModelNames(models)
}

// LessByDisplayOrder 模型展示顺序的**唯一判据**:优先级降序 → 名字小写后升序。
//
// 模型广场(model/pricing.go 的 updatePricing)与体验区模型下拉
// (GetGroupsEnabledModelsOrdered)共用这一个函数。这两处给用户看的是同一批模型,
// 顺序不一致就是在制造困惑,而"两边各写一份、约定保持一致"已经证明是靠不住的:
// 这条规则前后错了两次(先是让数据库 ORDER BY 排、collation 依环境而变;后是前端另写
// 一份 localeCompare),两次都不报错、只是两页顺序悄悄对不上。
//
// 名字**先转小写再逐字节比**,不用数据库的 ORDER BY:字符串排序依 collation 而定,是
// 环境相关的。拿线上 53 个真实模型名实测,SQLite(BINARY,大写全排小写前)与
// PostgreSQL 的结果差 53 行,加了 LOWER() 仍差 18 行 —— 开发机验过的顺序在线上不成立。
func LessByDisplayOrder(priorityA int64, nameA string, priorityB int64, nameB string) bool {
	if priorityA != priorityB {
		return priorityA > priorityB
	}
	la, lb := strings.ToLower(nameA), strings.ToLower(nameB)
	if la != lb {
		return la < lb
	}
	// 仅大小写不同的同名模型:再按原名定序,否则顺序取决于数据库返回的先后。
	return nameA < nameB
}

// GetGroupsEnabledModelsOrdered 取若干分组下所有启用的模型,按展示顺序排好
// (判据见 LessByDisplayOrder)。给体验区的模型下拉用。
//
// 一次查询跨全部目标分组,不按分组逐个查再拼:后者的结果是「按分组分块」的,组间顺序
// 由循环决定,全局优先级会被打散(自动分组下就是多个目标分组)。这条 WHERE 走
// abilities 主键 (group, model, channel_id) 的前导列,是索引范围扫。
//
// **优先级不在这里现算,读 GetModelMaxPriorities 那份共享缓存**。两个理由:
//  1. 一致性由构造保证 —— 模型广场排序读的是同一份映射,不再是"两边各算一遍、约定
//     保持一致"(这条规则上已经错过两次)。
//  2. 便宜 —— 自己算要 GROUP BY + 子查询求 MAX,而 abilities 表上 enabled 无索引、
//     model 又是主键第二列当不了前导键,三种数据库都只能全表扫;这个端点是体验区与
//     令牌页每次加载都打的。那份映射本来就随定价缓存每分钟刷一次。
//
// 优先级取的是**全局**最大值(不限于目标分组),理由见 modelMaxPriority 的注释:
// 广场那份数据是包级全局缓存、没有"当前用户"可言,只能全局聚合;这边若按目标分组算,
// 同一个模型把高优先级渠道挂在用户不可用的分组时,两页就会给出不同名次。代价是排序会
// 受用户看不到的分组影响 —— 这是有意的,优先级表达的是运营意图,不该因切分组而变。
func GetGroupsEnabledModelsOrdered(groups []string) []string {
	models := make([]string, 0)
	if len(groups) == 0 {
		return models
	}
	DB.Table("abilities").
		Where(commonGroupCol+" in (?) and enabled = ?", groups, true).
		Distinct("model").
		Pluck("model", &models)
	models = FilterHiddenModelNames(models)
	priorities := GetModelMaxPriorities()
	sort.SliceStable(models, func(i, j int) bool {
		return LessByDisplayOrder(priorities[models[i]], models[i], priorities[models[j]], models[j])
	})
	return models
}

func GetEnabledModels() []string {
	var models []string
	// Find distinct models
	DB.Table("abilities").Where("enabled = ?", true).Distinct("model").Pluck("model", &models)
	return FilterHiddenModelNames(models)
}

// GetEnabledModelNames 同 GetEnabledModels，但把错误带出来。
//
// 体验区管理页拿它折叠「渠道已禁用 / 模型已删除」之后遗留的配置，**必须能区分
// 「确实一个模型都没有」和「查询失败」**：前者可以折叠，后者折叠就等于把运营的配置
// 从页面上藏起来（还看不出来是查询挂了）。GetEnabledModels 把错误吞了，两者返回值
// 一模一样，所以另开一个。
func GetEnabledModelNames() ([]string, error) {
	var models []string
	err := DB.Table("abilities").
		Where("enabled = ?", true).
		Distinct("model").
		Pluck("model", &models).Error
	if err != nil {
		return nil, err
	}
	return FilterHiddenModelNames(models), nil
}

func GetAllEnableAbilities() []Ability {
	var abilities []Ability
	DB.Find(&abilities, "enabled = ?", true)
	return abilities
}

// FindChannelsWithAbilityFor 返回 abilities 表里存在该模型名的渠道。
//
// 用于保存「模型别名」时的一致性检查：把某个名字声明成内部名，会让正在售卖它的渠道
// 在 abilities 重建时丢掉那一行（见 ReconcileHiddenModelAbilities），也就是那个模型
// 从模型广场、/v1/models、体验区和令牌白名单里一起消失 —— 而别名是配在**另一条**渠道
// 上的，出事的渠道页面上没有任何痕迹。真实事故就是这么发生的：A 配了
// `Qwen3.8-Max -> qwen3.8-max`，B 正在卖 `qwen3.8-max`，B 的模型静默消失。
//
// 不看 enabled：禁用的渠道同样会在重建后失去这一行，重新启用也不会回来。
func FindChannelsWithAbilityFor(modelName string) []*Channel {
	name := strings.TrimSpace(modelName)
	if name == "" {
		return nil
	}
	var rows []Ability
	if err := DB.Select("channel_id", "model").Where("model = ?", name).Find(&rows).Error; err != nil {
		common.SysLog("failed to load channels for ability lookup: " + err.Error())
		return nil
	}
	// MySQL 的默认排序规则**不区分大小写**，`model = ?` 会把仅大小写不同的另一个模型
	// 也算进来（它们在本站是两个独立模型）。这里再按精确大小写过滤一遍，三种库行为一致。
	ids := make([]int, 0, len(rows))
	seen := make(map[int]bool, len(rows))
	for _, row := range rows {
		if row.Model != name || seen[row.ChannelId] {
			continue
		}
		seen[row.ChannelId] = true
		ids = append(ids, row.ChannelId)
	}
	if len(ids) == 0 {
		return nil
	}
	channels, err := GetChannelsByIds(ids)
	if err != nil {
		common.SysLog("failed to load channels for ability lookup: " + err.Error())
		return nil
	}
	return channels
}

func getPriority(group string, model string, retry int) (int, error) {

	var priorities []int
	err := DB.Model(&Ability{}).
		Select("DISTINCT(priority)").
		Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true).
		Order("priority DESC").              // 按优先级降序排序
		Pluck("priority", &priorities).Error // Pluck用于将查询的结果直接扫描到一个切片中

	if err != nil {
		// 处理错误
		return 0, err
	}

	if len(priorities) == 0 {
		// 如果没有查询到优先级，则返回错误
		return 0, errors.New("数据库一致性被破坏")
	}

	// 确定要使用的优先级
	var priorityToUse int
	if retry >= len(priorities) {
		// 如果重试次数大于优先级数，则使用最小的优先级
		priorityToUse = priorities[len(priorities)-1]
	} else {
		priorityToUse = priorities[retry]
	}
	return priorityToUse, nil
}

func getChannelQuery(group string, model string, retry int) (*gorm.DB, error) {
	maxPrioritySubQuery := DB.Model(&Ability{}).Select("MAX(priority)").Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true)
	channelQuery := DB.Where(commonGroupCol+" = ? and model = ? and enabled = ? and priority = (?)", group, model, true, maxPrioritySubQuery)
	if retry != 0 {
		priority, err := getPriority(group, model, retry)
		if err != nil {
			return nil, err
		} else {
			channelQuery = DB.Where(commonGroupCol+" = ? and model = ? and enabled = ? and priority = ?", group, model, true, priority)
		}
	}

	return channelQuery, nil
}

func GetChannel(group string, model string, retry int) (*Channel, error) {
	return GetChannelFiltered(group, model, retry, nil)
}

// GetChannelFiltered DB 路径的过滤变体：查出 abilities 后按渠道过滤再加权随机。
// 与内存路径同一语义——被滤掉的渠道不参与选择。
// 过滤器存在时先过滤再分层：否则高优先级层被过滤干净后，retry 语义会落回
// 未过滤的优先级表，低优先级层里唯一符合 scope 的托管渠道永远选不中。
func GetChannelFiltered(group string, model string, retry int, filter func(*Channel) bool) (*Channel, error) {
	channel, _, err := GetChannelFilteredWithPreference(group, model, retry, filter, 0)
	return channel, err
}

// GetChannelFilteredWithPreference 在数据库选路路径实现与内存路径相同的偏好语义：
// 只有候选位于选中的优先级层内才优先返回，返回 bool 表示是否因偏好选中。
func GetChannelFilteredWithPreference(group string, model string, retry int, filter func(*Channel) bool, preferredChannelID int) (*Channel, bool, error) {
	if filter != nil {
		return getChannelFilteredLayered(group, model, retry, filter, preferredChannelID)
	}
	var abilities []Ability

	var err error = nil
	channelQuery, err := getChannelQuery(group, model, retry)
	if err != nil {
		return nil, false, err
	}
	err = channelQuery.Order("weight DESC").Find(&abilities).Error
	if err != nil {
		return nil, false, err
	}
	return pickChannelByWeight(abilities, preferredChannelID)
}

// getChannelFilteredLayered 过滤路径：取 group+model+enabled 全部 abilities →
// 加载渠道 → 过滤 → 在剩余渠道里按优先级分层、按 retry 选层（超出取最后一层，
// 与 getPriority 语义一致）→ 层内按权重随机。
func getChannelFilteredLayered(group string, model string, retry int, filter func(*Channel) bool, preferredChannelID int) (*Channel, bool, error) {
	var abilities []Ability
	err := DB.Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true).
		Order("weight DESC").Find(&abilities).Error
	if err != nil {
		return nil, false, err
	}
	if len(abilities) == 0 {
		return nil, false, nil
	}
	ids := make([]int, 0, len(abilities))
	for _, ability_ := range abilities {
		ids = append(ids, ability_.ChannelId)
	}
	var candidates []Channel
	if err := DB.Where("id IN ?", ids).Find(&candidates).Error; err != nil {
		return nil, false, err
	}
	allowed := make(map[int]bool, len(candidates))
	for i := range candidates {
		if filter(&candidates[i]) {
			allowed[candidates[i].Id] = true
		}
	}
	kept := make([]Ability, 0, len(abilities))
	for _, ability_ := range abilities {
		if allowed[ability_.ChannelId] {
			kept = append(kept, ability_)
		}
	}
	if len(kept) == 0 {
		return nil, false, nil
	}
	// 按优先级降序分层（去重保序）。
	prioritySeen := make(map[int64]bool)
	var priorities []int64
	byPriority := make(map[int64][]Ability)
	for _, ability_ := range kept {
		var p int64
		if ability_.Priority != nil {
			p = *ability_.Priority
		}
		byPriority[p] = append(byPriority[p], ability_)
		if !prioritySeen[p] {
			prioritySeen[p] = true
			priorities = append(priorities, p)
		}
	}
	sort.Slice(priorities, func(i, j int) bool { return priorities[i] > priorities[j] })
	idx := retry
	if idx >= len(priorities) {
		idx = len(priorities) - 1
	}
	if idx < 0 {
		idx = 0
	}
	return pickChannelByWeight(byPriority[priorities[idx]], preferredChannelID)
}

// pickChannelByWeight 层内加权随机并加载渠道行。
func pickChannelByWeight(abilities []Ability, preferredChannelID int) (*Channel, bool, error) {
	channel := Channel{}
	if len(abilities) == 0 {
		return nil, false, nil
	}
	if preferredChannelID > 0 {
		for _, ability := range abilities {
			if ability.ChannelId != preferredChannelID {
				continue
			}
			err := DB.First(&channel, "id = ?", ability.ChannelId).Error
			return &channel, err == nil, err
		}
	}
	// Randomly choose one
	weightSum := uint(0)
	for _, ability_ := range abilities {
		weightSum += ability_.Weight + 10
	}
	// Randomly choose one
	weight := common.GetRandomInt(int(weightSum))
	for _, ability_ := range abilities {
		weight -= int(ability_.Weight) + 10
		//log.Printf("weight: %d, ability weight: %d", weight, *ability_.Weight)
		if weight <= 0 {
			channel.Id = ability_.ChannelId
			break
		}
	}
	if channel.Id == 0 {
		channel.Id = abilities[len(abilities)-1].ChannelId
	}
	err := DB.First(&channel, "id = ?", channel.Id).Error
	return &channel, false, err
}

func (channel *Channel) AddAbilities(tx *gorm.DB) error {
	models_ := strings.Split(channel.Models, ",")
	groups_ := strings.Split(channel.Group, ",")
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		// 内部名（模型别名的右侧）不是可路由的模型名。即使运营还把它留在「模型」
		// 列表里（历史配置），也不能为它生成 ability —— 否则这个本该隐藏的名字
		// 会重新出现在模型广场、/v1/models、体验区与令牌的模型选择里，并且能按名
		// 调用。见 model/model_alias.go 顶部的说明。
		if IsHiddenModelName(strings.TrimSpace(model)) {
			continue
		}
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled,
				Priority:  channel.Priority,
				Weight:    uint(channel.GetWeight()),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}
	if len(abilities) == 0 {
		return nil
	}
	// choose DB or provided tx
	useDB := DB
	if tx != nil {
		useDB = tx
	}
	for _, chunk := range lo.Chunk(abilities, 50) {
		err := useDB.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func (channel *Channel) DeleteAbilities() error {
	return DB.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
}

// UpdateAbilities updates abilities of this channel.
// Make sure the channel is completed before calling this function.
func (channel *Channel) UpdateAbilities(tx *gorm.DB) error {
	isNewTx := false
	// 如果没有传入事务，创建新的事务
	if tx == nil {
		tx = DB.Begin()
		if tx.Error != nil {
			return tx.Error
		}
		isNewTx = true
		defer func() {
			if r := recover(); r != nil {
				tx.Rollback()
			}
		}()
	}

	// First delete all abilities of this channel
	err := tx.Where("channel_id = ?", channel.Id).Delete(&Ability{}).Error
	if err != nil {
		if isNewTx {
			tx.Rollback()
		}
		return err
	}

	// Then add new abilities
	models_ := strings.Split(channel.Models, ",")
	groups_ := strings.Split(channel.Group, ",")
	abilitySet := make(map[string]struct{})
	abilities := make([]Ability, 0, len(models_))
	for _, model := range models_ {
		// 内部名（模型别名的右侧）不是可路由的模型名。即使运营还把它留在「模型」
		// 列表里（历史配置），也不能为它生成 ability —— 否则这个本该隐藏的名字
		// 会重新出现在模型广场、/v1/models、体验区与令牌的模型选择里，并且能按名
		// 调用。见 model/model_alias.go 顶部的说明。
		if IsHiddenModelName(strings.TrimSpace(model)) {
			continue
		}
		for _, group := range groups_ {
			key := group + "|" + model
			if _, exists := abilitySet[key]; exists {
				continue
			}
			abilitySet[key] = struct{}{}
			ability := Ability{
				Group:     group,
				Model:     model,
				ChannelId: channel.Id,
				Enabled:   channel.Status == common.ChannelStatusEnabled,
				Priority:  channel.Priority,
				Weight:    uint(channel.GetWeight()),
				Tag:       channel.Tag,
			}
			abilities = append(abilities, ability)
		}
	}

	if len(abilities) > 0 {
		for _, chunk := range lo.Chunk(abilities, 50) {
			err = tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&chunk).Error
			if err != nil {
				if isNewTx {
					tx.Rollback()
				}
				return err
			}
		}
	}

	// 如果是新创建的事务，需要提交
	if isNewTx {
		return tx.Commit().Error
	}

	return nil
}

func UpdateAbilityStatus(channelId int, status bool) error {
	return DB.Model(&Ability{}).Where("channel_id = ?", channelId).Select("enabled").Update("enabled", status).Error
}

func UpdateAbilityStatusByTag(tag string, status bool) error {
	return DB.Model(&Ability{}).Where("tag = ?", tag).Select("enabled").Update("enabled", status).Error
}

func UpdateAbilityByTag(tag string, newTag *string, priority *int64, weight *uint) error {
	ability := Ability{}
	if newTag != nil {
		ability.Tag = newTag
	}
	if priority != nil {
		ability.Priority = priority
	}
	if weight != nil {
		ability.Weight = *weight
	}
	return DB.Model(&Ability{}).Where("tag = ?", tag).Updates(ability).Error
}

var fixLock = sync.Mutex{}

func FixAbility() (int, int, error) {
	lock := fixLock.TryLock()
	if !lock {
		return 0, 0, errors.New("已经有一个修复任务在运行中，请稍后再试")
	}
	defer fixLock.Unlock()

	// truncate abilities table
	if common.UsingSQLite {
		err := DB.Exec("DELETE FROM abilities").Error
		if err != nil {
			common.SysLog(fmt.Sprintf("Delete abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	} else {
		err := DB.Exec("TRUNCATE TABLE abilities").Error
		if err != nil {
			common.SysLog(fmt.Sprintf("Truncate abilities failed: %s", err.Error()))
			return 0, 0, err
		}
	}
	var channels []*Channel
	// Find all channels
	err := DB.Model(&Channel{}).Find(&channels).Error
	if err != nil {
		return 0, 0, err
	}
	if len(channels) == 0 {
		return 0, 0, nil
	}
	successCount := 0
	failCount := 0
	for _, chunk := range lo.Chunk(channels, 50) {
		ids := lo.Map(chunk, func(c *Channel, _ int) int { return c.Id })
		// Delete all abilities of this channel
		err = DB.Where("channel_id IN ?", ids).Delete(&Ability{}).Error
		if err != nil {
			common.SysLog(fmt.Sprintf("Delete abilities failed: %s", err.Error()))
			failCount += len(chunk)
			continue
		}
		// Then add new abilities
		for _, channel := range chunk {
			err = channel.AddAbilities(nil)
			if err != nil {
				common.SysLog(fmt.Sprintf("Add abilities for channel %d failed: %s", channel.Id, err.Error()))
				failCount++
			} else {
				successCount++
			}
		}
	}
	RefreshChannelCache()
	return successCount, failCount, nil
}
