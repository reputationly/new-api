package model

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
)

var group2model2channels map[string]map[string][]int // enabled channel
var channelsIDM map[int]*Channel                     // all channels include disabled
var channelSyncLock sync.RWMutex

func InitChannelCache() {
	if !common.MemoryCacheEnabled {
		return
	}
	newChannelId2channel := make(map[int]*Channel)
	var channels []*Channel
	DB.Find(&channels)
	for _, channel := range channels {
		newChannelId2channel[channel.Id] = channel
	}
	var abilities []*Ability
	DB.Find(&abilities)
	groups := make(map[string]bool)
	for _, ability := range abilities {
		groups[ability.Group] = true
	}
	newGroup2model2channels := make(map[string]map[string][]int)
	for group := range groups {
		newGroup2model2channels[group] = make(map[string][]int)
	}
	for _, channel := range channels {
		if channel.Status != common.ChannelStatusEnabled {
			continue // skip disabled channels
		}
		groups := strings.Split(channel.Group, ",")
		for _, group := range groups {
			// 外层 map 的 key 集合是从 abilities 收集的，而这里遍历的是 channels。
			// 两张表并非总是同步：abilities 只在保存渠道时由 UpdateAbilities() 重建，
			// 直接改库（运维 SQL、数据迁移）后会短暂不一致。此时 group 只存在于
			// channels 而不在 abilities，newGroup2model2channels[group] 是 nil map，
			// 下面那行写入会 panic —— 缓存重建在启动路径与定时同步里，崩的是整个进程。
			if newGroup2model2channels[group] == nil {
				newGroup2model2channels[group] = make(map[string][]int)
			}
			models := strings.Split(channel.Models, ",")
			for _, model := range models {
				if _, ok := newGroup2model2channels[group][model]; !ok {
					newGroup2model2channels[group][model] = make([]int, 0)
				}
				newGroup2model2channels[group][model] = append(newGroup2model2channels[group][model], channel.Id)
			}
		}
	}

	// sort by priority
	for group, model2channels := range newGroup2model2channels {
		for model, channels := range model2channels {
			sort.Slice(channels, func(i, j int) bool {
				return newChannelId2channel[channels[i]].GetPriority() > newChannelId2channel[channels[j]].GetPriority()
			})
			newGroup2model2channels[group][model] = channels
		}
	}

	channelSyncLock.Lock()
	group2model2channels = newGroup2model2channels
	//channelsIDM = newChannelId2channel
	for i, channel := range newChannelId2channel {
		if channel.ChannelInfo.IsMultiKey {
			channel.Keys = channel.GetKeys()
			if channel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
				if oldChannel, ok := channelsIDM[i]; ok {
					// 存在旧的渠道，如果是多key且轮询，保留轮询索引信息
					if oldChannel.ChannelInfo.IsMultiKey && oldChannel.ChannelInfo.MultiKeyMode == constant.MultiKeyModePolling {
						channel.ChannelInfo.MultiKeyPollingIndex = oldChannel.ChannelInfo.MultiKeyPollingIndex
					}
				}
			}
		}
	}
	channelsIDM = newChannelId2channel
	channelSyncLock.Unlock()
	common.SysLog("channels synced from database")
}

func SyncChannelCache(frequency int) {
	if frequency <= 0 {
		return
	}
	for {
		time.Sleep(time.Duration(frequency) * time.Second)
		common.SysLog("syncing channels from database")
		InitChannelCache()
	}
}

func GetRandomSatisfiedChannel(group string, model string, retry int) (*Channel, error) {
	return GetRandomSatisfiedChannelFiltered(group, model, retry, nil)
}

// GetRandomSatisfiedChannelFiltered 在 GetRandomSatisfiedChannel 之上加候选过滤器。
// 过滤在计算优先级之前对候选集做：被滤掉的渠道不参与优先级分层与加权随机，
// 仿佛它不在该分组里——这是素材库 scope 隔离要求的语义（asset:// 只能在同一
// 素材库账号的渠道上使用）。
func GetRandomSatisfiedChannelFiltered(group string, model string, retry int, filter func(*Channel) bool) (*Channel, error) {
	channel, _, err := GetRandomSatisfiedChannelFilteredWithPreference(group, model, retry, filter, 0)
	return channel, err
}

// GetRandomSatisfiedChannelFilteredWithPreference 在最高优先级层内优先返回
// preferredChannelID。亲和只能在这一层内生效：preferredChannelID 不属于最高层、
// 被过滤掉或不存在时，照常按权重随机。返回的 bool 表示本次是否确实因偏好而选中。
func GetRandomSatisfiedChannelFilteredWithPreference(group string, model string, retry int, filter func(*Channel) bool, preferredChannelID int) (*Channel, bool, error) {
	// if memory cache is disabled, get channel directly from database
	if !common.MemoryCacheEnabled {
		return GetChannelFilteredWithPreference(group, model, retry, filter, preferredChannelID)
	}

	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	// First, try to find channels with the exact model name.
	// matchedModel 记住实际命中的那个 key：成本表按渠道挂载的模型名索引，
	// 走了归一化分支后仍拿原始名去查会一律查不到，成本筛选静默退化成无操作。
	matchedModel := model
	channels := group2model2channels[group][model]

	// If no channels found, try to find channels with the normalized model name.
	if len(channels) == 0 {
		normalizedModel := ratio_setting.FormatMatchingModelName(model)
		channels = group2model2channels[group][normalizedModel]
		matchedModel = normalizedModel
	}

	if len(channels) == 0 {
		return nil, false, nil
	}

	if filter != nil {
		filtered := make([]int, 0, len(channels))
		for _, channelId := range channels {
			if channel, ok := channelsIDM[channelId]; ok && filter(channel) {
				filtered = append(filtered, channelId)
			}
		}
		channels = filtered
		if len(channels) == 0 {
			return nil, false, nil
		}
	}

	if len(channels) == 1 {
		if channel, ok := channelsIDM[channels[0]]; ok {
			return channel, preferredChannelID > 0 && channel.Id == preferredChannelID, nil
		}
		return nil, false, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channels[0])
	}

	uniquePriorities := make(map[int]bool)
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			uniquePriorities[int(channel.GetPriority())] = true
		} else {
			return nil, false, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channelId)
		}
	}
	var sortedUniquePriorities []int
	for priority := range uniquePriorities {
		sortedUniquePriorities = append(sortedUniquePriorities, priority)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(sortedUniquePriorities)))

	if retry >= len(uniquePriorities) {
		retry = len(uniquePriorities) - 1
	}
	targetPriority := int64(sortedUniquePriorities[retry])

	// get the priority for the given retry number
	var targetChannels []*Channel
	for _, channelId := range channels {
		if channel, ok := channelsIDM[channelId]; ok {
			if channel.GetPriority() == targetPriority {
				targetChannels = append(targetChannels, channel)
			}
		} else {
			return nil, false, fmt.Errorf("数据库一致性错误，渠道# %d 不存在，请联系管理员修复", channelId)
		}
	}

	if len(targetChannels) == 0 {
		return nil, false, errors.New(fmt.Sprintf("no channel found, group: %s, model: %s, priority: %d", group, model, targetPriority))
	}

	// 亲和只覆盖同一优先级层内的随机结果，不能把请求带到更低优先级。
	// 成本筛选仍在普通随机之前执行；亲和命中的是最高层里的历史成功渠道。
	if preferredChannelID > 0 {
		for _, channel := range targetChannels {
			if channel.Id == preferredChannelID {
				return channel, true, nil
			}
		}
	}

	// 同一优先级层内按成本收敛：Priority 表达「用哪一梯队」（人工运维语义，不动），
	// 成本表达「梯队内选谁」。见设计文档 §5.4。
	targetChannels = filterCheapestChannels(targetChannels, matchedModel)

	// sumWeight 必须在成本筛选**之后**统计：它是下面加权随机的分母，用筛选前的总和
	// 会让 randomWeight 落到已被筛掉的区间，循环走完选不中，最后返回
	// "channel not found"——表现为随机的、只在配了成本之后才出现的偶发失败。
	var sumWeight = 0
	for _, channel := range targetChannels {
		sumWeight += channel.GetWeight()
	}

	// smoothing factor and adjustment
	smoothingFactor := 1
	smoothingAdjustment := 0

	if sumWeight == 0 {
		// when all channels have weight 0, set sumWeight to the number of channels and set smoothing adjustment to 100
		// each channel's effective weight = 100
		sumWeight = len(targetChannels) * 100
		smoothingAdjustment = 100
	} else if sumWeight/len(targetChannels) < 10 {
		// when the average weight is less than 10, set smoothing factor to 100
		smoothingFactor = 100
	}

	// Calculate the total weight of all channels up to endIdx
	totalWeight := sumWeight * smoothingFactor

	// Generate a random value in the range [0, totalWeight)
	randomWeight := rand.Intn(totalWeight)

	// Find a channel based on its weight
	for _, channel := range targetChannels {
		randomWeight -= channel.GetWeight()*smoothingFactor + smoothingAdjustment
		if randomWeight < 0 {
			return channel, false, nil
		}
	}
	// return null if no channel is not found
	return nil, false, errors.New("channel not found")
}

// GetChannelRoutingFingerprint 返回该分组、模型下当前候选渠道的优先级与权重摘要。
// 亲和缓存把它记在分配结果里：摘要变化说明选路配置变了，旧记录只能保留到原 TTL，
// 不能再续期；摘要不变时正常续期。摘要不包含资产过滤器等随请求变化的条件。
func GetChannelRoutingFingerprint(group string, model string) (string, error) {
	if group == "" || model == "" {
		return "", nil
	}

	var b strings.Builder
	if common.MemoryCacheEnabled {
		channelSyncLock.RLock()
		defer channelSyncLock.RUnlock()

		channels := group2model2channels[group][model]
		if len(channels) == 0 {
			normalized := ratio_setting.FormatMatchingModelName(model)
			if normalized != "" && normalized != model {
				channels = group2model2channels[group][normalized]
			}
		}
		if len(channels) == 0 {
			return "", nil
		}
		ids := append([]int(nil), channels...)
		sort.Ints(ids)
		for _, id := range ids {
			channel, ok := channelsIDM[id]
			if !ok {
				continue
			}
			fmt.Fprintf(&b, "%d:%d:%d;", channel.Id, channel.GetPriority(), channel.GetWeight())
		}
	} else {
		var abilities []Ability
		err := DB.Where(commonGroupCol+" = ? and model = ? and enabled = ?", group, model, true).
			Order("channel_id ASC").Find(&abilities).Error
		if err != nil {
			return "", err
		}
		if len(abilities) == 0 {
			return "", nil
		}
		for _, ability := range abilities {
			priority := int64(0)
			if ability.Priority != nil {
				priority = *ability.Priority
			}
			fmt.Fprintf(&b, "%d:%d:%d;", ability.ChannelId, priority, ability.Weight)
		}
	}
	if b.Len() == 0 {
		return "", nil
	}
	return common.Sha1([]byte(b.String())), nil
}

func CacheGetChannel(id int) (*Channel, error) {
	if !common.MemoryCacheEnabled {
		return GetChannelById(id, true)
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("渠道# %d，已不存在", id)
	}
	return c, nil
}

func CacheGetChannelInfo(id int) (*ChannelInfo, error) {
	if !common.MemoryCacheEnabled {
		channel, err := GetChannelById(id, true)
		if err != nil {
			return nil, err
		}
		return &channel.ChannelInfo, nil
	}
	channelSyncLock.RLock()
	defer channelSyncLock.RUnlock()

	c, ok := channelsIDM[id]
	if !ok {
		return nil, fmt.Errorf("渠道# %d，已不存在", id)
	}
	return &c.ChannelInfo, nil
}

func CacheUpdateChannelStatus(id int, status int) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	if channel, ok := channelsIDM[id]; ok {
		channel.Status = status
	}
	if status != common.ChannelStatusEnabled {
		// delete the channel from group2model2channels
		for group, model2channels := range group2model2channels {
			for model, channels := range model2channels {
				for i, channelId := range channels {
					if channelId == id {
						// remove the channel from the slice
						group2model2channels[group][model] = append(channels[:i], channels[i+1:]...)
						break
					}
				}
			}
		}
	}
}

func CacheUpdateChannel(channel *Channel) {
	if !common.MemoryCacheEnabled {
		return
	}
	channelSyncLock.Lock()
	defer channelSyncLock.Unlock()
	if channel == nil {
		return
	}

	println("CacheUpdateChannel:", channel.Id, channel.Name, channel.Status, channel.ChannelInfo.MultiKeyPollingIndex)

	println("before:", channelsIDM[channel.Id].ChannelInfo.MultiKeyPollingIndex)
	channelsIDM[channel.Id] = channel
	println("after :", channelsIDM[channel.Id].ChannelInfo.MultiKeyPollingIndex)
}

// filterCheapestChannels 在同一优先级层内保留成本最低的那一档，供加权随机从中选。
//
// 「未配成本」不参与成本比较，而是与最便宜的一档**并列**保留。这是本函数唯一需要
// 想清楚的地方，两个看似自然的做法都是错的：
//
//	未配当 1.0   → 配了 0.6 的渠道永远胜出，新加的渠道静默拿不到流量。
//	              没有报错、没有日志，只有流量为零——这类故障的排查成本极高。
//	未配当 0     → 反过来，未配的渠道独占流量，认真配了成本的渠道全部失效。
//
// 「不因成本未知而歧视」同时避开两侧：全未配时退化成改造前的纯 Weight 随机
// （P2 上线时成本表是空的，这条保证行为零变化）；全配了时严格选最便宜；
// 混合的过渡态里两边都拿得到流量，而管理页的红标（/api/channel/missing_cost）
// 负责把「还没配完」这件事一直摆在运营眼前。
//
// 只在层内收敛，不跨层：Priority 是人工的主备语义，成本不该把它推翻。
func filterCheapestChannels(channels []*Channel, modelName string) []*Channel {
	if len(channels) <= 1 {
		return channels
	}

	cheapest := math.Inf(1)
	for _, channel := range channels {
		if ratio, ok := GetChannelModelCostRatio(channel.Id, modelName); ok && ratio < cheapest {
			cheapest = ratio
		}
	}
	if math.IsInf(cheapest, 1) {
		// 该模型在本层一个成本都没配，保持原有行为
		return channels
	}

	filtered := make([]*Channel, 0, len(channels))
	for _, channel := range channels {
		ratio, ok := GetChannelModelCostRatio(channel.Id, modelName)
		if !ok || ratio <= cheapest {
			filtered = append(filtered, channel)
		}
	}
	if len(filtered) == 0 {
		return channels
	}
	return filtered
}
