package model

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/QuantumNous/new-api/types"
)

type Pricing struct {
	ModelName            string   `json:"model_name"`
	Description          string   `json:"description,omitempty"`
	Icon                 string   `json:"icon,omitempty"`
	Tags                 string   `json:"tags,omitempty"`
	CapabilityTags       []string `json:"capability_tags,omitempty"`
	VendorID             int      `json:"vendor_id,omitempty"`
	QuotaType            int      `json:"quota_type"`
	ModelRatio           float64  `json:"model_ratio"`
	ModelPrice           float64  `json:"model_price"`
	OwnerBy              string   `json:"owner_by"`
	CompletionRatio      float64  `json:"completion_ratio"`
	CacheRatio           *float64 `json:"cache_ratio,omitempty"`
	CreateCacheRatio     *float64 `json:"create_cache_ratio,omitempty"`
	ImageRatio           *float64 `json:"image_ratio,omitempty"`
	AudioRatio           *float64 `json:"audio_ratio,omitempty"`
	AudioCompletionRatio *float64 `json:"audio_completion_ratio,omitempty"`
	EnableGroup          []string `json:"enable_groups"`
	// DisplayPriority 展示优先级:该模型在**任一**启用分组下能落到的最高渠道优先级
	// (abilities.priority 的 MAX,而它是渠道 priority 的副本)。模型广场据此把自建
	// 算力承载的模型排到前面。语义与取 MAX 的理由见 GetGroupsEnabledModelsOrdered。
	//
	// **`json:"-"` 不下发**:排序在后端做完(见下面 pricingMap 排序处),前端只按数组
	// 顺序渲染、并不显示这个数字。而 /api/pricing 挂的是 TryUserAuth
	// (router/api-router.go),匿名可访问 —— 没必要把内部路由优先级顺带公开出去。
	DisplayPriority        int64                   `json:"-"`
	SupportedEndpointTypes []constant.EndpointType `json:"supported_endpoint_types"`
	BillingMode            string                  `json:"billing_mode,omitempty"`
	BillingExpr            string                  `json:"billing_expr,omitempty"`
	// SourceRate 是该模型的源货币汇率。表达式引用 fx 时，系数写的是美元目录价，
	// 前端展示必须乘上它才能与实扣一致（未引用 fx 的老表达式不看这个字段）。
	SourceRate       float64 `json:"source_rate,omitempty"`
	PricingCurrency  string  `json:"pricing_currency,omitempty"`
	PriceUnavailable bool    `json:"price_unavailable,omitempty"`
	// VideoPricing 视频计费矩阵（docs/video-billing-matrix-design.md §2.6 接入点 3）。
	// 不透出的话定价页只能展示 ModelRatio——那是预扣锚点，不是真实单价，
	// 对用户是误导（480p 实际 ¥46 却显示 ¥51，还多出一个无意义的「补全价格」）。
	VideoPricing   *ratio_setting.VideoPriceEntry `json:"video_pricing,omitempty"`
	PricingVersion string                         `json:"pricing_version,omitempty"`
}

type PricingVendor struct {
	ID          int    `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
}

var (
	pricingMap           []Pricing
	vendorsList          []PricingVendor
	supportedEndpointMap map[string]common.EndpointInfo
	lastGetPricingTime   time.Time
	// pricingRefreshBlockedUntil 是回源失败后的短冷却截止时间。数据库故障时继续让每个请求
	// 串行查库既拖慢请求，也起不到恢复作用；冷却期内直接返回上一份完整快照。
	pricingRefreshBlockedUntil time.Time
	updatePricingLock          sync.RWMutex

	// 缓存映射：模型名 -> 启用分组 / 计费类型 / 提供它的渠道
	modelEnableGroups = make(map[string][]string)
	modelQuotaTypeMap = make(map[string]int)
	// modelEnableChannels 供积分渠道白名单的**展示侧**判断：模型广场要标出哪些模型
	// 能用积分抵扣。计费侧不读它——那边直接拿本次请求选中的 ChannelId 判，是精确的。
	modelEnableChannels = make(map[string][]int)
	// modelMaxPriority 模型名 -> 该模型在**任一**启用分组下能落到的最高渠道优先级。
	// 展示顺序的唯一数据源:模型广场(pricingMap 的排序)与体验区模型下拉
	// (GetGroupsEnabledModelsOrdered)都读它,两处的顺序因此由**构造**保证一致,
	// 而不是靠"两边各算一遍、约定保持一致"—— 后者这条规则上已经错过两次。
	//
	// 顺带省掉了体验区那边的一次聚合查询:原先它自己 GROUP BY + 子查询算 MAX,
	// 而 abilities 表上 enabled 无索引、model 又是主键第二列当不了前导键,三种数据库
	// 都只能全表扫,且挂在 /api/user/models 上每次加载都打。这份映射本来就在
	// updatePricing 里算好、随定价缓存每分钟刷一次,直接复用即可。
	modelMaxPriority      = make(map[string]int64)
	modelEnableGroupsLock = sync.RWMutex{}
)

var (
	modelSupportEndpointTypes = make(map[string][]constant.EndpointType)
	modelSupportEndpointsLock = sync.RWMutex{}
)

const pricingRefreshRetryDelay = 5 * time.Second

// pricingRefreshDueLocked 判断是否需要回源重建定价缓存，调用方必须持有 updatePricingLock。
func pricingRefreshDueLocked(now time.Time) bool {
	if len(pricingMap) > 0 && now.Sub(lastGetPricingTime) <= time.Minute {
		return false
	}
	if !pricingRefreshBlockedUntil.IsZero() && now.Before(pricingRefreshBlockedUntil) {
		return false
	}
	return true
}

// markPricingRefreshFailedLocked 记录回源失败，调用方必须持有 updatePricingLock。
// 失败时不清空旧数据，只降低下一次自动重试频率。
func markPricingRefreshFailedLocked() {
	pricingRefreshBlockedUntil = time.Now().Add(pricingRefreshRetryDelay)
}

func GetPricing() []Pricing {
	defer LockPricingRead()()
	updatePricingLock.RLock()
	if !pricingRefreshDueLocked(time.Now()) {
		current := pricingMap
		updatePricingLock.RUnlock()
		return current
	}
	updatePricingLock.RUnlock()

	// 先在持锁之前快照运营配置，避免在持有 updatePricingLock 时再取
	// OptionMapRWMutex，与 updateOptionMap(持 OptionMap 写锁)->InvalidatePricingCache
	// 形成锁序反转死锁。
	imgRaw, vidRaw, audRaw, musRaw := snapshotMediaConfigs()
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()
	// Double check after acquiring the lock
	if pricingRefreshDueLocked(time.Now()) {
		modelSupportEndpointsLock.Lock()
		defer modelSupportEndpointsLock.Unlock()
		updatePricing(imgRaw, vidRaw, audRaw, musRaw)
	}
	return pricingMap
}

// snapshotMediaConfigs 快照图片/视频/音频/音乐模型配置的原始 JSON 串。
// 必须在获取 updatePricingLock 之前调用，以避免锁序反转（见 GetPricing 注释）。
func snapshotMediaConfigs() (imgRaw, vidRaw, audRaw, musRaw string) {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap["ImageModelSizeConfig"],
		common.OptionMap["VideoModelConfig"],
		common.OptionMap["AudioModelConfig"],
		common.OptionMap["MusicModelConfig"]
}

func InvalidatePricingCache() {
	updatePricingLock.Lock()
	defer updatePricingLock.Unlock()

	// 只标记过期，不丢弃可回退的旧快照。数据库暂时不可用时，定价页宁可展示上一份
	// 完整数据，也不应变成空白；下一次成功刷新会整体替换快照。
	lastGetPricingTime = time.Time{}
	pricingRefreshBlockedUntil = time.Time{}
}

// GetVendors 返回当前定价接口使用到的供应商信息
func GetVendors() []PricingVendor {
	// 先确保当前定价快照存在；GetPricing 内部会按 TTL 决定是否重建。
	_ = GetPricing()
	updatePricingLock.RLock()
	defer updatePricingLock.RUnlock()
	return append([]PricingVendor(nil), vendorsList...)
}

func GetModelSupportEndpointTypes(model string) []constant.EndpointType {
	if model == "" {
		return make([]constant.EndpointType, 0)
	}
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	if endpoints, ok := modelSupportEndpointTypes[model]; ok {
		return endpoints
	}
	return make([]constant.EndpointType, 0)
}

// getConfiguredModelCapabilities 从运营设置的图片/视频模型配置解析
// model -> 能力标签（中文）。配置形如：
//
//	{ "models": { "<model>": { "capabilities": ["文生图", ...] } } }
//
// 图片旧形态 models[name] 可能是尺寸数组（无 capabilities），解析失败即跳过。
// 入参为两个配置的原始 JSON 串（由调用方在持 updatePricingLock 前快照，避免锁序反转）。
func getConfiguredModelCapabilities(imgRaw, vidRaw, audRaw, musRaw string) map[string][]string {
	result := make(map[string][]string)

	parseOne := func(raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		var cfg struct {
			Models map[string]json.RawMessage `json:"models"`
		}
		if err := common.UnmarshalJsonStr(raw, &cfg); err != nil {
			return
		}
		for modelName, entry := range cfg.Models {
			var m struct {
				Capabilities []string `json:"capabilities"`
			}
			if err := common.Unmarshal(entry, &m); err != nil {
				// 旧形态（尺寸数组）无法解析为对象，忽略
				continue
			}
			for _, capName := range m.Capabilities {
				capName = strings.TrimSpace(capName)
				if capName == "" {
					continue
				}
				if !common.StringsContains(result[modelName], capName) {
					result[modelName] = append(result[modelName], capName)
				}
			}
		}
	}

	parseOne(imgRaw)
	parseOne(vidRaw)
	parseOne(audRaw)
	parseOne(musRaw)
	return result
}

// BuildModelMetaMap 把模型元数据按 NameRule 展开成「实际模型名 -> 元数据行」。
//
// 精确规则优先，其余按 前缀 / 后缀 / 包含 的顺序补齐，先到先得（已存在的键不覆盖）。
//
// 导出并抽成独立函数，是因为模型可见性缓存（model/model_visibility.go）必须用
// **同一套**展开规则：运营在一条前缀规则上配了可见范围，却因为两处匹配逻辑不同而
// 静默不生效，是这类权限功能最典型的失效方式——页面上配好了，实际没拦住。
func BuildModelMetaMap(allMeta []Model, enableAbilities []AbilityWithChannel) map[string]*Model {
	metaMap := make(map[string]*Model)
	prefixList := make([]*Model, 0)
	suffixList := make([]*Model, 0)
	containsList := make([]*Model, 0)
	for i := range allMeta {
		m := &allMeta[i]
		if m.NameRule == NameRuleExact {
			metaMap[m.ModelName] = m
		} else {
			switch m.NameRule {
			case NameRulePrefix:
				prefixList = append(prefixList, m)
			case NameRuleSuffix:
				suffixList = append(suffixList, m)
			case NameRuleContains:
				containsList = append(containsList, m)
			}
		}
	}

	// 将非精确规则模型匹配到 metaMap
	for _, m := range prefixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasPrefix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range suffixList {
		for _, pricingModel := range enableAbilities {
			if strings.HasSuffix(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	for _, m := range containsList {
		for _, pricingModel := range enableAbilities {
			if strings.Contains(pricingModel.Model, m.ModelName) {
				if _, exists := metaMap[pricingModel.Model]; !exists {
					metaMap[pricingModel.Model] = m
				}
			}
		}
	}
	return metaMap
}

// updatePricing 重建定价相关快照。调用方必须持有 updatePricingLock 与
// modelSupportEndpointsLock；只有全部查询成功后才统一替换全局快照，
// 任一查询失败都保留上一份完整数据并进入冷却。
func updatePricing(imgRaw, vidRaw, audRaw, musRaw string) {
	//modelRatios := common.GetModelRatios()
	enableAbilities, err := GetAllEnableAbilityWithChannels()
	if err != nil {
		common.SysLog(fmt.Sprintf("GetAllEnableAbilityWithChannels error: %v", err))
		markPricingRefreshFailedLocked()
		return
	}
	// 预加载模型元数据与供应商一次，避免循环查询
	var allMeta []Model
	if err := DB.Find(&allMeta).Error; err != nil {
		common.SysLog(fmt.Sprintf("updatePricing load models error: %v", err))
		markPricingRefreshFailedLocked()
		return
	}
	metaMap := BuildModelMetaMap(allMeta, enableAbilities)

	// 预加载供应商
	var vendors []Vendor
	if err := DB.Find(&vendors).Error; err != nil {
		common.SysLog(fmt.Sprintf("updatePricing load vendors error: %v", err))
		markPricingRefreshFailedLocked()
		return
	}
	vendorMap := make(map[int]*Vendor)
	for i := range vendors {
		vendorMap[vendors[i].Id] = &vendors[i]
	}

	// 初始化默认供应商映射
	initDefaultVendorMapping(metaMap, vendorMap, enableAbilities)

	// 构建对前端友好的供应商列表
	nextVendorsList := make([]PricingVendor, 0, len(vendorMap))
	for _, v := range vendorMap {
		nextVendorsList = append(nextVendorsList, PricingVendor{
			ID:          v.Id,
			Name:        v.Name,
			Description: v.Description,
			Icon:        v.Icon,
		})
	}

	modelGroupsMap := make(map[string]*types.Set[string])

	// 展示优先级:跨全部启用分组取 MAX。搭在既有循环里,不额外查库 ——
	// enableAbilities 本来就为了填端点类型而全量加载过了。
	maxPriorityByModel := make(map[string]int64)
	for _, ability := range enableAbilities {
		groups, ok := modelGroupsMap[ability.Model]
		if !ok {
			groups = types.NewSet[string]()
			modelGroupsMap[ability.Model] = groups
		}
		groups.Add(ability.Group)
		// priority 可空,空按 0 计 —— 与 SQL 侧的 COALESCE(MAX(priority), 0) 同一口径,
		// 两处必须一致,否则模型广场与体验区会给出不同的顺序。
		var p int64
		if ability.Priority != nil {
			p = *ability.Priority
		}
		if cur, seen := maxPriorityByModel[ability.Model]; !seen || p > cur {
			maxPriorityByModel[ability.Model] = p
		}
	}

	//这里使用切片而不是Set，因为一个模型可能支持多个端点类型，并且第一个端点是优先使用端点
	modelSupportEndpointsStr := make(map[string][]string)

	// 先根据已有能力填充原生端点
	for _, ability := range enableAbilities {
		endpoints := modelSupportEndpointsStr[ability.Model]
		channelTypes := common.GetEndpointTypesByChannelType(ability.ChannelType, ability.Model)
		for _, channelType := range channelTypes {
			if !common.StringsContains(endpoints, string(channelType)) {
				endpoints = append(endpoints, string(channelType))
			}
		}
		modelSupportEndpointsStr[ability.Model] = endpoints
	}

	// 再补充模型自定义端点：若配置有效则替换默认端点，不做合并
	for modelName, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			endpoints := make([]string, 0, len(raw))
			for k, v := range raw {
				switch v.(type) {
				case string, map[string]interface{}:
					if !common.StringsContains(endpoints, k) {
						endpoints = append(endpoints, k)
					}
				}
			}
			if len(endpoints) > 0 {
				modelSupportEndpointsStr[modelName] = endpoints
			}
		}
	}

	nextModelSupportEndpointTypes := make(map[string][]constant.EndpointType)
	for model, endpoints := range modelSupportEndpointsStr {
		supportedEndpoints := make([]constant.EndpointType, 0)
		for _, endpointStr := range endpoints {
			endpointType := constant.EndpointType(endpointStr)
			supportedEndpoints = append(supportedEndpoints, endpointType)
		}
		nextModelSupportEndpointTypes[model] = supportedEndpoints
	}

	// 构建全局 supportedEndpointMap（默认 + 自定义覆盖）
	nextSupportedEndpointMap := make(map[string]common.EndpointInfo)
	// 1. 默认端点
	for _, endpoints := range nextModelSupportEndpointTypes {
		for _, et := range endpoints {
			if info, ok := common.GetDefaultEndpointInfo(et); ok {
				if _, exists := nextSupportedEndpointMap[string(et)]; !exists {
					nextSupportedEndpointMap[string(et)] = info
				}
			}
		}
	}
	// 2. 自定义端点（models 表）覆盖默认
	for _, meta := range metaMap {
		if strings.TrimSpace(meta.Endpoints) == "" {
			continue
		}
		var raw map[string]interface{}
		if err := json.Unmarshal([]byte(meta.Endpoints), &raw); err == nil {
			for k, v := range raw {
				switch val := v.(type) {
				case string:
					nextSupportedEndpointMap[k] = common.EndpointInfo{Path: val, Method: "POST"}
				case map[string]interface{}:
					ep := common.EndpointInfo{Method: "POST"}
					if p, ok := val["path"].(string); ok {
						ep.Path = p
					}
					if m, ok := val["method"].(string); ok {
						ep.Method = strings.ToUpper(m)
					}
					nextSupportedEndpointMap[k] = ep
				default:
					// ignore unsupported types
				}
			}
		}
	}

	// 运营设置里逐模型声明的能力标签（模型广场展示用）
	configuredCaps := getConfiguredModelCapabilities(imgRaw, vidRaw, audRaw, musRaw)

	nextPricingMap := make([]Pricing, 0)
	for model, groups := range modelGroupsMap {
		// 内部名（模型别名的右侧）不进模型广场：它是渠道的私有实现细节
		// （见 model/model_alias.go），漏出来等于把上游真实模型名贴在价目表上。
		if IsHiddenModelName(model) {
			continue
		}
		pricing := Pricing{
			ModelName:              model,
			EnableGroup:            groups.Items(),
			SupportedEndpointTypes: nextModelSupportEndpointTypes[model],
			DisplayPriority:        maxPriorityByModel[model],
		}

		// 补充模型元数据（描述、标签、供应商、状态）
		if meta, ok := metaMap[model]; ok {
			// 若模型被禁用(status!=1)，则直接跳过，不返回给前端
			if meta.Status != 1 {
				continue
			}
			pricing.Description = meta.Description
			pricing.Icon = meta.Icon
			pricing.Tags = meta.Tags
			pricing.VendorID = meta.VendorID
		}

		// 能力标签（模型广场，classic 主题）：运营设置声明的能力 ∪ 手工标签中命中能力词表的词，
		// 去重后叠加输出到 CapabilityTags。Tags 保持原样（default 主题、搜索、计数仍读 Tags）；
		// classic 渲染层再按 CapabilityTags 去重，避免同词重复展示。
		// 注意：仅读 /api/pricing 输出，model_meta.tags(DB) 不变。
		{
			capTags := make([]string, 0)
			for _, c := range configuredCaps[model] {
				if !common.StringsContains(capTags, c) {
					capTags = append(capTags, c)
				}
			}
			if strings.TrimSpace(pricing.Tags) != "" {
				// 与前端一致按 , ; | 切分，避免分号/竖线分隔的能力词漏判。
				for _, tg := range strings.FieldsFunc(pricing.Tags, func(r rune) bool {
					return r == ',' || r == ';' || r == '|'
				}) {
					tg = strings.TrimSpace(tg)
					if tg == "" {
						continue
					}
					if constant.IsCapabilityTag(tg) && !common.StringsContains(capTags, tg) {
						capTags = append(capTags, tg)
					}
				}
			}
			pricing.CapabilityTags = capTags
		}
		currency, factor, conversionErr := billing_setting.ResolveModelPriceConversion(model)
		pricing.PricingCurrency = currency
		pricing.PriceUnavailable = conversionErr != nil
		if currency == billing_setting.CurrencyUSD && conversionErr == nil {
			pricing.SourceRate = factor
		}
		modelPrice, findPrice := ratio_setting.GetModelPrice(model, false)
		if findPrice {
			pricing.ModelPrice = modelPrice * factor
			pricing.QuotaType = 1
		} else {
			modelRatio, _, _ := ratio_setting.GetModelRatio(model)
			pricing.ModelRatio = modelRatio * factor
			pricing.CompletionRatio = ratio_setting.GetCompletionRatio(model)
			pricing.QuotaType = 0
		}
		if cacheRatio, ok := ratio_setting.GetCacheRatio(model); ok {
			pricing.CacheRatio = &cacheRatio
		}
		if createCacheRatio, ok := ratio_setting.GetCreateCacheRatio(model); ok {
			pricing.CreateCacheRatio = &createCacheRatio
		}
		if imageRatio, ok := ratio_setting.GetImageRatio(model); ok {
			pricing.ImageRatio = &imageRatio
		}
		if ratio_setting.ContainsAudioRatio(model) {
			audioRatio := ratio_setting.GetAudioRatio(model)
			pricing.AudioRatio = &audioRatio
		}
		if ratio_setting.ContainsAudioCompletionRatio(model) {
			audioCompletionRatio := ratio_setting.GetAudioCompletionRatio(model)
			pricing.AudioCompletionRatio = &audioCompletionRatio
		}
		if billingMode := billing_setting.GetBillingMode(model); billingMode == "tiered_expr" {
			if expr, ok := billing_setting.GetBillingExpr(model); ok && strings.TrimSpace(expr) != "" {
				pricing.BillingMode = billingMode
				pricing.BillingExpr = expr
				if currency != billing_setting.CurrencyUSD {
					if rate, ok := billing_setting.GetModelSourceRate(); ok {
						pricing.SourceRate = rate
					} else if billingexpr.UsedVars(expr)["fx"] {
						pricing.PriceUnavailable = true
					}
				}
			}
		}
		if entry, ok := ratio_setting.GetVideoPricing(model); ok {
			entry = entry.ScalePrices(factor)
			pricing.VideoPricing = &entry
		}
		if pricing.PriceUnavailable {
			pricing.VideoPricing = nil
		}
		nextPricingMap = append(nextPricingMap, pricing)
	}

	// 排序判据与体验区模型下拉共用同一个函数,两页顺序才不会分叉(见 LessByDisplayOrder
	// 的注释:这条规则前后错过两次,都是"两边各写一份、约定保持一致"导致的)。
	//
	// ⚠️ 必须排在下面那句 PricingVersion 赋值**之前** —— 那句打在 pricingMap[0] 上,
	// 排序会换掉首元素,顺序反了标记就跑到别的模型身上。
	sort.SliceStable(nextPricingMap, func(i, j int) bool {
		return LessByDisplayOrder(
			nextPricingMap[i].DisplayPriority, nextPricingMap[i].ModelName,
			nextPricingMap[j].DisplayPriority, nextPricingMap[j].ModelName,
		)
	})

	// 防止大更新后数据不通用
	if len(nextPricingMap) > 0 {
		nextPricingMap[0].PricingVersion = "5a90f2b86c08bd983a9a2e6d66c255f4eaef9c4bc934386d2b6ae84ef0ff1f1f"
	}

	// 刷新缓存映射，供高并发快速查询
	// 模型 -> 渠道（去重）。数据源就是上面那份 enableAbilities，顺手聚合，
	// 不额外查库。
	channelsByModel := make(map[string][]int)
	seenChannel := make(map[string]map[int]bool)
	for _, a := range enableAbilities {
		if seenChannel[a.Model] == nil {
			seenChannel[a.Model] = make(map[int]bool)
		}
		if seenChannel[a.Model][a.ChannelId] {
			continue
		}
		seenChannel[a.Model][a.ChannelId] = true
		channelsByModel[a.Model] = append(channelsByModel[a.Model], a.ChannelId)
	}

	nextModelEnableGroups := make(map[string][]string)
	nextModelQuotaTypeMap := make(map[string]int)
	for _, p := range nextPricingMap {
		nextModelEnableGroups[p.ModelName] = p.EnableGroup
		nextModelQuotaTypeMap[p.ModelName] = p.QuotaType
	}

	pricingMap = nextPricingMap
	vendorsList = nextVendorsList
	modelSupportEndpointTypes = nextModelSupportEndpointTypes
	supportedEndpointMap = nextSupportedEndpointMap

	modelEnableGroupsLock.Lock()
	modelEnableGroups = nextModelEnableGroups
	modelQuotaTypeMap = nextModelQuotaTypeMap
	modelEnableChannels = channelsByModel
	modelMaxPriority = maxPriorityByModel
	modelEnableGroupsLock.Unlock()

	lastGetPricingTime = time.Now()
	pricingRefreshBlockedUntil = time.Time{}
}

// GetSupportedEndpointMap 返回全局端点到路径的映射
func GetSupportedEndpointMap() map[string]common.EndpointInfo {
	modelSupportEndpointsLock.RLock()
	defer modelSupportEndpointsLock.RUnlock()
	result := make(map[string]common.EndpointInfo, len(supportedEndpointMap))
	for key, value := range supportedEndpointMap {
		result[key] = value
	}
	return result
}
