package relay

// 视频计费矩阵的提交侧接线。设计见 docs/video-billing-matrix-design.md。
//
// 供应商对 Seedance 这类模型按 token 计费,单价由 (分辨率, 输入是否含视频) 决定;
// 我们此前只有 doubao 适配器里一张写死的 videoInputRatioMap,没有分辨率维度,
// 1080p 一律少收约 10%。矩阵改由运营在后台配置。

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/setting/ratio_setting"

	"github.com/gin-gonic/gin"
)

// videoBillingSeconds 解析计费用的秒数,按**渠道**决定认不认 Seconds 字段。
//
// 各渠道对 Seconds 的读法不一致,而计费用的秒数必须等于上游实际生成的秒数:
//
//	gpustackplus(自建)  adaptor.go:513-517  Duration 为 0 时回落 Seconds
//	kling                adaptor.go:271      DefaultInt(req.Duration, 5),忽略 Seconds
//	vidu                 adaptor.go:232      同上
//	jimeng               adaptor.go:387      switch req.Duration,同上
//
// 不跟自建那条回落 = 引擎按 10 秒出片、计费拿到 0 秒、矩阵未命中、按固定价收;
// 跟了 kling 那条 = 按 10 秒收费、上游只生成 5 秒。两个方向都是错账。
//
// 判据用 GetTaskPlatform——它就是 RelayTaskSubmit 选适配器用的那个函数,同源就
// 不会分叉。**不能**用引擎族(VideoEngineFamilyForModel):wan2.2 系列同样走
// gpustackplus 的回落,却没有声明 engine,按引擎族白名单会漏掉整个系列。
//
// 渠道认不出来时退回保守口径(只认 Duration):未命中矩阵、走旧计费路径,不会多收。
func videoBillingSeconds(c *gin.Context, req *relaycommon.TaskSubmitReq, seconds int) int {
	if seconds > 0 {
		return seconds
	}
	// magi-2（豆包直连）的适配器同时接受 duration 与 OpenAI 风格的 seconds，后者上游
	// 真会读并据此出片，计费必须跟它一致。秒数只从请求参数取，**不做输入视频探测**：
	// 这个模型按请求时长计费，参考视频的长度与产出长度无关。
	if isMagiVideoTask(c) {
		if s := relaycommon.VideoSecondsFallback(req); s > 0 {
			return s
		}
		return 0
	}
	// 自建 MAGI-2 走 GPUStackPlus 渠道：与官方 magi-2 一样只按请求时长计费，绝不从
	// 参考视频探测时长（参考视频长度与产出时长无关）。duration/seconds 都省略时，适配器
	// 会按官方默认生成 5 秒，计费必须与产物一致。
	if GetTaskPlatform(c) == constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeGPUStackPlus)) &&
		req != nil && common.IsMagi2Engine(req.Model, common.GetContextKeyString(c, constant.ContextKeyOriginalModel)) {
		if s := req.EffectiveDuration(); s > 0 {
			return s
		}
		return common.Magi2DefaultDurationSec
	}
	if GetTaskPlatform(c) != constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeGPUStackPlus)) {
		return 0
	}
	if s := relaycommon.VideoSecondsFallback(req); s > 0 {
		return s
	}
	// 最后一招:从**输入视频**里探测。
	//
	// 超分(sr)这类"输入多长、输出就多长"的玩法,时长是输入文件的固有属性 —— 客户不会
	// 传 seconds,也不该要求他传。走到这里 seconds 仍是 0,再不补就只能整单回退固定价,
	// 那正是超分一直没法按秒计费的原因。探测不到照样返回 0、照常回退,不阻断请求。
	// 见 video_input_duration.go。
	return probeInputVideoSeconds(c, req)
}

func isMagiVideoTask(c *gin.Context) bool {
	return GetTaskPlatform(c) == constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeMagiVideo))
}

// warnVideoMatrixMiss 在「矩阵配了、但这次请求查不到价」时打 WARN。
//
// 这类未命中会静默回退到固定 ModelPrice——设计文档 §6.0 说的「静默失效是本功能的
// 主要失败模式」,轮询期的 warnVideoMatrixSkipped 只覆盖 token 模式的结算侧,提交侧
// 一直没有兜底网。而 per_call / per_second 恰恰是提交时定死终价的,漏在这里就是
// 「按一口价收了、日志上看不出任何异常」。
//
// token 模式不在此列:它的未命中是**设计内**的(图生视频不下发 size,由结算侧按上游
// 回执补查),打 WARN 只会淹掉真正的问题。
//
// 只打日志不拦请求:拦了会把「运营漏配一档」变成「用户直接调不通」,而回退路径本身
// 是能正常出片的。
func warnVideoMatrixMiss(c *gin.Context, info *relaycommon.RelayInfo, mode, resolution string, seconds int) {
	// c.Request 可能为 nil(gin.CreateTestContext 默认不带 Request),而
	// (*http.Request).Context 不做接收者判空,直接取就是段错误。计费路径上任何一处
	// panic 都会把一次正常请求变成 500,为一行告警不值得。
	ctx := context.Background()
	if c != nil && c.Request != nil {
		ctx = c.Request.Context()
	}
	logger.LogWarn(ctx, fmt.Sprintf(
		"模型 %s 配了视频计费矩阵(%s),但本次请求查不到价(分辨率 %q、秒数 %d),"+
			"已回退固定价计费。请补配该档位或加一条 %q 兜底行。",
		info.OriginModelName, mode, resolution, seconds, ratio_setting.VideoPriceRowFallback))
}

// matrixLookupRow 决定按分辨率取价时用的行名：客户端没给画幅时用配置的 "*" 兜底行。
//
// 此前空行名直接判未命中、整单回退固定价，实测代价是：h3-fl2va 配了
// per_second {"*":0.5,"768p":0.5}，同一单 2 s 的请求不带 size 时被按默认 8.7 s 档的
// 固定价收 ¥1.2，而按秒应是 ¥0.4667——秒数这个维度整个丢了。
//
// 边界（重要）：只在运营**真的声明了** "*" 行时生效，没声明照旧未命中、照旧回退。
// 声明 "*" 就等于接受「未指定画幅的请求按这一档计价」，所以它应当配在引擎的默认档，
// 而不是最便宜那档——配在便宜档会让「不传 size」变成一条少收的口子。
//
// token 模式**不走这里**：它的单价要等上游回执，提交时若按兜底行冻结单价，
// 结算侧就不会再按回执里的真实档位补查了（见 resolveUnitPriceFromUpstream）。
func matrixLookupRow(resolution string) string {
	if strings.TrimSpace(resolution) == "" {
		return ratio_setting.VideoPriceRowFallback
	}
	return resolution
}

// videoPerCallPriceable 判断「按次矩阵能否独立给这次请求定价」。
//
// per_call 与 per_second 能脱离 legacy 价格:两者的矩阵里都是终价(后者乘上秒数),
// 提交时即可定死。token 模式**仍需** ModelRatio 当预扣锚点——矩阵单价乘的是上游
// 返回的 token 数,提交时无从预估,没有锚点就等于预扣 0、不查余额,欠费用户也能随便刷。
//
// 供 RelayTaskSubmit 在 ModelPriceHelperPerCall 报「未配置价格」时决定是否放行。
func videoPerCallPriceable(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if info == nil {
		return false
	}
	entry := taskVideoPriceEntry(info)
	if entry == nil {
		return false
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return false
	}
	resolution, seconds, _ := relaycommon.ResolveVideoDims(&req)
	resolution = videoBillingResolution(&req, resolution)
	seconds = videoBillingSeconds(c, &req, seconds)
	// 行名口径必须与 applyVideoPricing 完全一致，否则会出现「放行时按兜底行命中、
	// 计价时又按原行名未命中」这种自相矛盾的组合。
	lookupRow := matrixLookupRow(resolution)
	switch entry.Mode {
	case ratio_setting.VideoPriceModePerCall:
		_, hit := entry.LookupPerCall(lookupRow, seconds)
		return hit
	case ratio_setting.VideoPriceModePerSecond:
		// 秒数必须在这里也判:LookupPerSecond 只查分辨率,秒数缺失时它照样命中,
		// 放行之后 applyVideoPricing 才发现算不出价,变成「放过了预扣闸却没定价」。
		if seconds <= 0 {
			return false
		}
		_, hit := entry.LookupPerSecond(lookupRow)
		return hit
	default:
		return false
	}
}

func metadataBoolValue(md map[string]any, key string) bool {
	if md == nil {
		return false
	}
	v, _ := md[key].(bool)
	return v
}

// Ark Seedance 官方 token 估算表。分辨率 → 比例 → 像素；fps=24、/1024 为官方公式常量。
// 比例缺失或 adaptive 时取该分辨率面积最大的一档，宁可多预扣也不能让余额闸门失效。
var seedancePixelProfiles = map[string]map[string]map[string][2]int{
	ratio_setting.TokenEstimatePixelSeedance25: {
		"480p":  {"16:9": {854, 480}, "4:3": {752, 560}, "1:1": {640, 640}, "3:4": {560, 752}, "9:16": {480, 854}, "21:9": {992, 432}},
		"720p":  {"16:9": {1280, 720}, "4:3": {1112, 834}, "1:1": {960, 960}, "3:4": {834, 1112}, "9:16": {720, 1280}, "21:9": {1470, 630}},
		"1080p": {"16:9": {1920, 1080}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1080, 1920}, "21:9": {2206, 946}},
		"4k":    {"16:9": {3840, 2160}, "4:3": {3326, 2494}, "1:1": {2880, 2880}, "3:4": {2494, 3326}, "9:16": {2160, 3840}, "21:9": {4398, 1886}},
	},
	// Seedance 2.6 官方像素表与 2.5 一致，但档位只有 720p / 1080p / 4k（无 480p）。
	ratio_setting.TokenEstimatePixelSeedance26: {
		"720p":  {"16:9": {1280, 720}, "4:3": {1112, 834}, "1:1": {960, 960}, "3:4": {834, 1112}, "9:16": {720, 1280}, "21:9": {1470, 630}},
		"1080p": {"16:9": {1920, 1080}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1080, 1920}, "21:9": {2206, 946}},
		"4k":    {"16:9": {3840, 2160}, "4:3": {3326, 2494}, "1:1": {2880, 2880}, "3:4": {2494, 3326}, "9:16": {2160, 3840}, "21:9": {4398, 1886}},
	},
	// Seedance 2.6 Flash 支持 480p / 720p / 1080p，不支持 4k。
	ratio_setting.TokenEstimatePixelSeedance26Flash: {
		"480p":  {"16:9": {854, 480}, "4:3": {752, 560}, "1:1": {640, 640}, "3:4": {560, 752}, "9:16": {480, 854}, "21:9": {992, 432}},
		"720p":  {"16:9": {1280, 720}, "4:3": {1112, 834}, "1:1": {960, 960}, "3:4": {834, 1112}, "9:16": {720, 1280}, "21:9": {1470, 630}},
		"1080p": {"16:9": {1920, 1080}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1080, 1920}, "21:9": {2206, 946}},
	},
	ratio_setting.TokenEstimatePixelSeedance20: {
		"480p":  {"16:9": {864, 496}, "4:3": {752, 560}, "1:1": {640, 640}, "3:4": {560, 752}, "9:16": {496, 864}, "21:9": {992, 432}},
		"720p":  {"16:9": {1280, 720}, "4:3": {1112, 834}, "1:1": {960, 960}, "3:4": {834, 1112}, "9:16": {720, 1280}, "21:9": {1470, 630}},
		"1080p": {"16:9": {1920, 1080}, "4:3": {1664, 1248}, "1:1": {1440, 1440}, "3:4": {1248, 1664}, "9:16": {1080, 1920}, "21:9": {2206, 946}},
		"4k":    {"16:9": {3840, 2160}, "4:3": {3326, 2494}, "1:1": {2880, 2880}, "3:4": {2494, 3326}, "9:16": {2160, 3840}, "21:9": {4398, 1886}},
	},
}

func seedancePixelCell(profile, resolution, ratio string) (int, int, bool) {
	profiles, ok := seedancePixelProfiles[profile]
	if !ok {
		return 0, 0, false
	}
	rows, ok := profiles[strings.ToLower(strings.TrimSpace(resolution))]
	if !ok {
		return 0, 0, false
	}
	ratio = strings.ToLower(strings.TrimSpace(ratio))
	if cell, ok := rows[ratio]; ok {
		return cell[0], cell[1], true
	}
	bestArea := -1
	var best [2]int
	for _, cell := range rows {
		if area := cell[0] * cell[1]; area > bestArea {
			bestArea, best = area, cell
		}
	}
	return best[0], best[1], bestArea > 0
}

func arkSeedanceReferenceVideoURLs(metadata map[string]any) []string {
	var out []string
	var add func(v any)
	add = func(v any) {
		switch x := v.(type) {
		case string:
			if strings.TrimSpace(x) != "" {
				out = append(out, strings.TrimSpace(x))
			}
		case []any:
			for _, item := range x {
				add(item)
			}
		case []string:
			for _, item := range x {
				add(item)
			}
		}
	}
	add(metadata["reference_videos"])
	add(metadata["reference_video"])
	return out
}

func arkSeedanceHighestTokenPrice(entry *ratio_setting.VideoPriceEntry, hasVideo bool) (float64, bool) {
	if entry == nil {
		return 0, false
	}
	col := ratio_setting.VideoPriceKeyWithoutVideo
	if hasVideo {
		col = ratio_setting.VideoPriceKeyWithVideo
	}
	maxPrice := 0.0
	for _, row := range entry.Token {
		if price := row[col]; price > maxPrice {
			maxPrice = price
		}
	}
	return maxPrice, maxPrice > 0
}

func seedanceEstimateTokens(c *gin.Context, req *relaycommon.TaskSubmitReq, est *ratio_setting.TokenEstimate, resolution string, hasVideoInput bool) int64 {
	if req == nil {
		return 0
	}
	if metadataBoolValue(req.Metadata, "draft") || metadataStringValue(req.Metadata, "draft") == "true" {
		resolution = "480p"
	}
	if strings.TrimSpace(resolution) == "" {
		resolution = "720p"
	}
	w, h, ok := seedancePixelCell(est.PixelProfile, resolution, metadataStringValue(req.Metadata, "ratio"))
	if !ok {
		return 0
	}
	outMax := float64(est.MaxOutputSeconds)
	referenceMax := float64(est.MaxReferenceVideoSeconds)
	outSeconds := float64(req.Duration)
	if outSeconds <= 0 || outSeconds > outMax {
		outSeconds = outMax
	}
	inputSeconds := float64(0)
	if hasVideoInput {
		urls := arkSeedanceReferenceVideoURLs(req.Metadata)
		if len(urls) == 0 {
			inputSeconds = referenceMax
		} else {
			for _, raw := range urls {
				d := probeVideoDurationFromInput(c, raw)
				if d <= 0 {
					inputSeconds = referenceMax
					break
				}
				inputSeconds += d
			}
		}
	}
	return int64(math.Ceil((outSeconds + inputSeconds) * float64(w*h) * 24 / 1024))
}

func applyArkSeedancePreconsume(c *gin.Context, info *relaycommon.RelayInfo, req *relaycommon.TaskSubmitReq, entry *ratio_setting.VideoPriceEntry, frozen *relaycommon.VideoBillingContext, resolution string, hasVideoInput bool) {
	if entry == nil || entry.Mode != ratio_setting.VideoPriceModeToken || entry.Estimate == nil || !entry.Estimate.Enabled {
		return
	}
	tokens := seedanceEstimateTokens(c, req, entry.Estimate, resolution, hasVideoInput)
	if tokens <= 0 {
		return
	}
	price, hit := entry.LookupToken(resolution, hasVideoInput)
	if !hit {
		price, hit = arkSeedanceHighestTokenPrice(entry, hasVideoInput)
	}
	if !hit {
		return
	}
	frozen.PreconsumeTokensEst = tokens
	info.PriceData.Quota = int(math.Round(float64(tokens) / 1e6 * price * common.QuotaPerYuan * info.PriceData.GroupRatioInfo.GroupRatio))
}

// applyVideoPricing 查计费矩阵。命中返回 true,调用方据此**跳过**适配器的
// EstimateBilling 与 OtherRatios 应用——矩阵单价已是终价,再乘一遍硬编码的
// video_input 折扣就是二次计费。
//
// 任一环节未命中都返回 false,完全走改造前的路径。改动因此是惰性的:
// 配一个模型生效一个,没配的模型一个字节的行为都不变。
func applyVideoPricing(c *gin.Context, info *relaycommon.RelayInfo) bool {
	if info == nil || info.TaskRelayInfo == nil {
		return false
	}
	entry := taskVideoPriceEntry(info)
	if entry == nil {
		return false
	}
	req, err := relaycommon.GetTaskRequest(c)
	if err != nil {
		return false
	}
	resolution, requestedSeconds, hasVideoInput := relaycommon.ResolveVideoDims(&req)
	resolution = videoBillingResolution(&req, resolution)
	// 取整后的秒数只用于 per_call 的列名(档位表是整秒的)。
	seconds := videoBillingSeconds(c, &req, requestedSeconds)

	// H3 这类有帧栅格的引擎:交付秒数与请求秒数不同(1 s → 1.625 s)。
	// 冻结进上下文,供 per_second 计价与排障/对账使用。
	deliveredSeconds := h3DeliveredBillingSeconds(info, seconds)
	if deliveredSeconds <= 0 && requestedSeconds <= 0 && !isMagiVideoTask(c) {
		// 秒数是从**输入视频探测**来的(sr / v2a:输出长度 = 输入长度)。
		// 这里取精确值——探测内部为列名向上取整过,按它计钱会把 5.167 s 的源片
		// 收成 6 s(超分段实测多收一成六),而交付的视频就是 5.167 s。
		deliveredSeconds = probeInputVideoSecondsExact(c, &req)
	}
	// 统一取到毫秒:日志里的秒数与计费乘数是同一个数,算式才能反算出金额。
	deliveredSeconds = math.Round(deliveredSeconds*1000) / 1000
	effective := entry.ScalePrices(info.PriceData.ModelPriceFactor())
	entry = &effective

	frozen := &relaycommon.VideoBillingContext{
		Mode:             entry.Mode,
		Resolution:       resolution,
		Seconds:          seconds,
		HasVideoInput:    hasVideoInput,
		DeliveredSeconds: deliveredSeconds,
	}

	switch entry.Mode {
	case ratio_setting.VideoPriceModeToken:
		frozen.TokenPrices = entry
		price, hit := entry.LookupToken(resolution, hasVideoInput)
		applyArkSeedancePreconsume(c, info, &req, entry, frozen, resolution, hasVideoInput)
		if !hit {
			// 提交时定不出档位——图生视频 / 参考生视频按设计就不下发 size(画幅跟随
			// 输入图),而 Ark 的 resolution 本就是可选参数、ratio=adaptive 时画幅跟随
			// 输入、draft 还会强制 480p。请求侧的期望值对这些玩法根本不存在。
			//
			// 仍然冻结 Mode=token:它才是 IsDeferredUsageBilling 的判据。不冻的话整单
			// 退回改造前的路径,使用日志又变回「一条消费 + 一条退款」,且按 ModelRatio
			// 而非矩阵单价收费——正是这次要消除的两个症状。单价留 0,由结算侧按上游
			// 回执的实际分辨率补查(RecalculateTaskQuotaByVideoMatrix)。
			frozen.UnitPrice = 0
			if frozen.PreconsumeTokensEst <= 0 {
				// 没有显式估算时,单价未知必须继续走 EstimateBilling + OtherRatios
				// 那条老锚点,否则预扣会塌成一个不含时长维度的数,余额闸门形同虚设。
				info.VideoBilling = frozen
				return false
			}
			// 显式估算已经是完整预扣,返回 true 让 relay_task.go 跳过适配器的
			// EstimateBilling/OtherRatios；否则 Seedance 2.0 的 video_input≈0.607
			// 会再乘一遍,把估算预扣双重打折。UsePrice 仍必须为 false,结算按上游
			// 实际 token 与回执分辨率差额结算。
			info.PriceData.UsePrice = false
			break
		}
		frozen.UnitPrice = price
		// 预扣沿用现有的 ModelRatio 路径(结算是差额的,预扣准不准不影响最终金额),
		// 但必须强制关掉 UsePrice:它为 true 会让 PerCallBilling 也为 true,
		// 而轮询期的 settleTaskBillingOnComplete 第 0 步就会因此跳过全部差额结算,
		// 结果是 480p 与 1080p 收一样的钱——正是本次要修的那个 bug 的加强版。
		info.PriceData.UsePrice = false

	case ratio_setting.VideoPriceModePerCall:
		lookupRow := matrixLookupRow(resolution)
		price, hit := entry.LookupPerCall(lookupRow, seconds)
		if !hit {
			warnVideoMatrixMiss(c, info, entry.Mode, resolution, seconds)
			return false
		}
		frozen.UnitPrice = price
		if lookupRow != resolution {
			// 日志与对账要能看出这一单取的是兜底档,而不是某个具体分辨率。
			frozen.Resolution = lookupRow
		}
		// 按次:提交时即定死终价,轮询期不再差额结算。
		info.PriceData.UsePrice = true
		info.PriceData.ModelPrice = price
		info.PriceData.Quota = int(math.Round(price * common.QuotaPerYuan * info.PriceData.GroupRatioInfo.GroupRatio))

	case ratio_setting.VideoPriceModePerSecond:
		// 秒数是价格的乘数,缺了就只能算出 0 元——那等于白送,必须回退旧路径。
		// LookupPerSecond 只查分辨率,拦不住这个,所以要在这里单独判。
		if seconds <= 0 {
			warnVideoMatrixMiss(c, info, entry.Mode, resolution, seconds)
			return false
		}
		lookupRow := matrixLookupRow(resolution)
		unit, hit := entry.LookupPerSecond(lookupRow)
		if !hit {
			warnVideoMatrixMiss(c, info, entry.Mode, resolution, seconds)
			return false
		}
		if lookupRow != resolution {
			// 日志与对账要能看出这一单取的是兜底档,而不是某个具体分辨率。
			frozen.Resolution = lookupRow
		}
		// 冻结的 UnitPrice 是**每秒单价**而非总价:日志的 video_unit_price 与
		// video_seconds 一起下发,前端与对账靠 unit × seconds 反算,存总价就丢了
		// 「这一单为什么是这个数」的依据。总价只进 PriceData。
		frozen.UnitPrice = unit
		// 按交付秒计价:请求 1 s 的 H3 单实际出 1.625 s,按 1 s 收就是白送 0.625 s
		// 的 GPU 时间。没有交付口径的引擎族(大多数)退回请求值,行为不变。
		billableSeconds := math.Round(effectiveVideoBillingSeconds(seconds, deliveredSeconds)*1000) / 1000
		total := unit * billableSeconds
		// 结算口径与 per_call 完全一致:提交时定死,轮询期不差额结算。
		// service/ 那 5 处 Mode 判断(task_billing.go:34/58/67/570、
		// task_polling.go:641)全是判 token,per_second 天然落进 per_call 这条路。
		info.PriceData.UsePrice = true
		info.PriceData.ModelPrice = total
		info.PriceData.Quota = int(math.Round(total * common.QuotaPerYuan * info.PriceData.GroupRatioInfo.GroupRatio))

	default:
		return false
	}

	// 重算 FreeModel。矩阵能命中就意味着单价 > 0（Lookup 对 <=0 返回 false），
	// 所以这一单是否免费只取决于分组倍率。
	//
	// 必须重算：ModelPriceHelperPerCall 可能已按旧的 ModelPrice/ModelRatio == 0
	// 置了 FreeModel=true（relay/helper/price.go:196-215），而 relay_task.go 拿它
	// 当预扣闸。不重算的话——
	//   per_call：跳过预扣 + PerCallBilling 让结算早退 → **这一单永久免费**
	//   token  ：跳过预扣但结算照常补扣 → 收得到钱，但没查过余额，可透支
	info.PriceData.FreeModel = info.PriceData.GroupRatioInfo.GroupRatio <= 0

	info.VideoBilling = frozen
	return true
}

func taskVideoPriceEntry(info *relaycommon.RelayInfo) *ratio_setting.VideoPriceEntry {
	if info.VideoPricingAtSubmit != nil || info.PriceData.PricingCurrency != "" {
		return info.VideoPricingAtSubmit
	}
	entry, ok := ratio_setting.GetVideoPricing(info.OriginModelName)
	if !ok {
		return nil
	}
	return &entry
}
