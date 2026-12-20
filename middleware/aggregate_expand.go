package middleware

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/relay"
	"github.com/QuantumNous/new-api/relay/hilo"

	"github.com/gin-gonic/gin"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
)

// 聚合(编排)模型的入口展开。
//
// 聚合模型没有渠道 ability —— 它不是一个能被路由的模型,而是"一个名字 = 一条流水线"。
// 所以在选渠道之前必须把它**展开**成第一段(生成段)的真实模型:改写请求里的 model,
// 后续的渠道选择、计费、日志就全部落在真实模型上,不需要为它们各开一条分支。
//
// 展开点的位置很讲究,必须夹在两件事中间:
//
//   - **在令牌白名单校验之后**:白名单里存的是聚合模型名(集成方拿到的就是那个名字),
//     展开早了会拿生成段模型去比白名单,配得对的令牌反而被拒。
//   - **在选渠道之前**:选渠道要用真实模型名,否则找不到任何 ability。
//
// 分段计费正是这样落地的:展开之后每一段都是一次普通调用,各自预扣、各自记账、各自
// 出现在日志里,不需要为聚合模型单独定价,也不需要给内部段开"免计费"的口子。
// 代价是客户账单上会出现他没直接调过的模型名 —— 这是选分段计费时就接受的取舍。

// AggregateExpansion 一次请求的聚合展开结果,挂在 gin.Context 上供后续阶段读取。
type AggregateExpansion struct {
	// PublicName 客户实际调用的聚合模型名。展开后 model 字段已被改写,
	// 只有这里还留着"客户以为自己在调什么",排障时是第一手信息。
	PublicName string
	Config     *common.AggregateModel
	// GenerateModel 这次请求**实际选中的生成段模型**（`generate.task_models` 按玩法分派
	// 的结果，没配 task_models 时就是 `generate.model`）。配置里 `Generate.Model` 只是
	// 兜底默认值，而这条流水线可能分派到两个 checkpoint —— 排障时"这次到底打到哪个部署"
	// 是第一手信息，日志标签与任务记录里都只有展开后的名字，没有它就回不到"为什么"。
	GenerateModel string
	// Enhance 提示词增强的过程记录(含增强前后的文本、是否降级)。
	// 增强后的 prompt **不回传给客户**,所以客户报"生成的跟我写的不一样"时,
	// 这份记录是唯一能解释清楚的证据。未启用增强时为 nil。
	Enhance *service.EnhanceResult

	// RequestedSize 客户端传来的尺寸 —— **套 Overrides 之前**的原值,可能为空。
	// 它的语义是「我要的**最终**尺寸」(见下方 Overrides 那段),所以它决定超分段
	// 跑不跑;而 GenerateSize 决定生成段出多大。两个都要留着:排障时"客户要什么、
	// 我们发什么"必须各说各的。
	RequestedSize string
	// GenerateSize 套完 Overrides 之后真正发给生成段的尺寸档位。
	GenerateSize string
	// RequestedDuration 客户显式传的时长（秒，0 = 没传）。overrides.duration 只在它
	// 为 0 时生效 —— 它服务的是增强编译器的时长事实，不是替客户改时长。
	RequestedDuration int
	// UpscaleSkipped:客户要的最终档**不高于**生成段能出的档,超分段跳过,
	// 按生成段成品交付。UpscaleSkipReason 是给人看的原因(跳过时非空)。
	UpscaleSkipped bool
	// EnhanceSkipped 配置里把增强段关掉了(enabled:false 或整块不存在)。
	// 与"增强失败降级"不是一回事:那种情况 Enhance 非空、带着 fallback_reason。
	EnhanceSkipped bool
	// EnhanceSource 这次「增强与否」是谁定的:client(客户传了 prompt_optimizer)或 config(默认值)。
	EnhanceSource     string
	UpscaleSkipReason string
}

// expandAggregateModel 若 modelName 是一个启用中的聚合模型,校验访问权限并返回展开后的
// 生成段模型名**与其配置**。返回 ("", nil, nil) 表示不是聚合模型,调用方按原样继续。
//
// 权限判定只做「分组是否被允许」这一件事,其余(令牌白名单、可见性)都由既有链路负责:
// 展开发生在它们之后,而展开后的真实模型还会再过一遍渠道选择,该拒的自然会拒。
func expandAggregateModel(modelName, usingGroup, userGroup string) (string, *common.AggregateModel, error) {
	agg := common.GetAggregateModel(modelName)
	if agg == nil {
		return "", nil, nil
	}
	if !groupAllowedForAggregate(agg, usingGroup, userGroup) {
		// 与可见性拦截同口径:对这个用户它就是不存在,不透露隐藏能力的存在。
		return "", nil, fmt.Errorf("model not found")
	}
	if agg.Generate.Model == "" {
		return "", nil, fmt.Errorf("聚合模型 %s 未配置生成段模型", modelName)
	}
	// **把解析出的配置一并返回**,让调用方不必再查一次:配置随时可能被重新保存
	// (管理员保存 / 多节点 option 同步),两次查找之间被改掉的话,第二次会拿到 nil,
	// 而下游立刻解引用它 —— 一个本该干净失败的请求变成 panic。
	return agg.Generate.Model, agg, nil
}

// expandAutoGroups 把 "auto" 展开成用户实际的自动分组集合。做成变量供测试构造 ——
// 真实实现要读运营配置与用户可用分组,在单测里搭不起来,而这条展开正是本判定最容易
// 写错、且写错时表现为"存得进白名单却调不通"的地方,不能没有覆盖。
var expandAutoGroups = service.GetUserAutoGroup

// groupAllowedForAggregate 判断某分组能否使用该聚合模型。
//
// 未配置 Groups = 不额外限制:此时约束完全来自展开后的生成段模型 —— 该分组下它没有渠道
// 的话,选渠道那一步自然会拒。配置了 Groups 才是显式白名单,用于把定向能力圈给指定集成方。
//
// **"auto" 必须先展开再比对**。它是一个合法的 token.Group,但不是任何真实分组的名字,
// 拿字面量去比白名单永远不中。而令牌保存侧(validateTokenModelLimits)对 auto 的处理
// 是展开成 GetUserAutoGroup(user.Group) 再比 —— 两边不一致就会出现:auto 令牌能把
// 聚合模型名存进白名单,每次调用却 404。那正是这套判定要消除的分裂,只是换了个形式。
// 同一函数下方几十行处的渠道选择也是这么展开 auto 的(见 usingGroup == "auto" 分支)。
func groupAllowedForAggregate(agg *common.AggregateModel, usingGroup, userGroup string) bool {
	// 候选分组与「是否被允许」拆开：能力目录(service/ovcaps)用的是同一对函数，
	// 判出不同结果就会出现「目录里有、调不通」。见 service/aggregate_group.go。
	return agg.AllowsGroups(service.AggregateUsingGroups(usingGroup, userGroup, expandAutoGroups))
}

// applyAggregateExpansion 就地改写请求:model 字段换成生成段模型,并把展开结果挂到 context。
//
// **body 也必须改写**,不能只改 modelRequest:适配器构造上游请求时读的是 body 里的 model
// (图片生成尤其明显),只改内存里那份会让上游收到一个它不认识的聚合模型名。

// routeByMode 用目录里的 `mode_models` 把聚合按玩法分派到对应 checkpoint。
//
// **这是老机制，只服务没有 `generate.task_models` 的聚合。** 新配置请用 `task_models`
// （见 common.AggregateGenerate.ModelFor 与下面的 selectGenerateModel）：它按平台统一的
// task_type 分派，不依赖 HiloCatalog 有没有配 mode_models —— 后者在老部署的库里经常
// 没有，于是这条路**静默失效**（本函数 ①② 两条限制都来自那个时代）。
//
// 取值优先级：body.image_mode → metadata.image_mode（对象或 JSON 字符串）→
// metadata.task_type（r2va/r2v/rv2v → reference；fl2va/t2va/s2v → first-last-frame）。
// 取不到就原样返回（绝不猜）。
//
// **目标若是另一个聚合模型**（本仓库里 `minimax-h3-ref-2k` 就是），不能把聚合名当上游模型
// 发出去 —— 它没有渠道 ability。这种情况直接返回可照做的错，让客户端改调另一个聚合名，
// 由它自己走完整的生成 + 超分流水线。
func routeByMode(publicName string, body map[string]any) (string, error) {
	if strings.TrimSpace(publicName) == "" || len(body) == 0 {
		return "", nil
	}
	entry, ok := setting.FindHiloEntry(publicName)
	if !ok {
		entry, ok = setting.FindHiloEntryByPlatformModel(publicName)
	}
	if !ok || len(entry.ModeModels) == 0 {
		return "", nil
	}
	mode := ""
	if v, ok := body["image_mode"].(string); ok {
		mode = strings.TrimSpace(v)
	}
	if mode == "" {
		meta := map[string]any{}
		switch raw := body["metadata"].(type) {
		case map[string]any:
			meta = raw
		case string:
			if strings.TrimSpace(raw) != "" {
				_ = common.Unmarshal([]byte(raw), &meta)
			}
		}
		if v, ok := meta["image_mode"].(string); ok {
			mode = strings.TrimSpace(v)
		}
		if mode == "" {
			taskType := ""
			if v, ok := meta["task_type"].(string); ok {
				taskType = strings.TrimSpace(v)
			}
			switch taskType {
			case "r2va", "r2v", "rv2v":
				mode = "reference"
			case "fl2va", "t2va", "s2v":
				mode = "first-last-frame"
			}
		}
	}
	if mode == "" {
		return "", nil
	}
	target := strings.TrimSpace(entry.ModeModels[mode])
	if target == "" || target == publicName {
		return "", nil
	}
	if agg := common.GetAggregateModel(target); agg != nil {
		return "", fmt.Errorf(
			"聚合模型 %s 不提供 image_mode=%s 这条流水线（它用的是 %s checkpoint）。请改调 %s：那是专为 %s 配置的聚合模型，生成与超分参数都已配好。",
			publicName, mode, strings.TrimSpace(entry.PlatformModel), target, mode,
		)
	}
	return target, nil
}

// selectGenerateModel 这次请求该发给哪个生成段模型。
//
// 两条路，按配置**互斥**地选一条（不是兜底关系）：
//
//	配了 generate.task_models   按玩法分派（selectGenerateModel 第一支）
//	没配                        走老的 routeByMode（HiloCatalog 的 mode_models）
//
// 两者不叠用：`task_models` 是显式配置，operator 写下它就是要按玩法自己定分派，
// 此时再去读目录里的 mode_models 会让"配置里写的"和"实际生效的"变成两份知识，
// 而它们不同步时**谁赢都像 bug**。
func selectGenerateModel(publicName string, agg *common.AggregateModel, body map[string]any, norm *relaycommon.TaskSubmitReq, realModel string) (string, error) {
	if len(agg.Generate.TaskModels) > 0 {
		if selected := agg.Generate.ModelFor(routingTaskType(body, norm)); selected != "" {
			return selected, nil
		}
		return realModel, nil
	}
	routed, err := routeByMode(publicName, body)
	if err != nil {
		return "", err
	}
	if routed != "" && routed != publicName {
		return routed, nil
	}
	return realModel, nil
}

// routingTaskType 这次请求按哪个门面玩法选生成段。取不到返回空串（调用方回落默认模型）。
//
// 顺序是**由具体到笼统**，每一级的理由都不一样：
//
//  1. `metadata.image_mode == video-extension` → i2v。
//     续写有两个等价入口（ContinuationConvert 认 image_mode 和 task_type 两种写法），
//     而这个入口的请求体里**没有 task_type**。不先认它，下面的形态推断会看到"什么素材
//     都没有"（源片键是 source_video，推断只认顶层帧图和 src_ref_images）推出 t2v ——
//     结论碰巧一样（本仓库 t2v 与 i2v 分派到同一个 checkpoint），换个配置就静默错。
//     老 routeByMode 本来也是先读 image_mode 的，这条读点不能丢。
//
//  2. 显式 `metadata.task_type`，走**路由口径**归一：continuation → i2v、r2v/rv2v → r2va。
//     续写在这里是常态：`/v1` 上 Distribute 是 group 级中间件，跑在 route 级
//     ContinuationConvert 之前，展开时 task_type 还是 "continuation"。
//     显式给了我们不认识的玩法（s2v / ads2v …）则**不猜**，回落默认模型。
//
//  3. `resolveCompilerTaskType` 的形态兜底：与增强段同一套推断（两张帧图推不出来、
//     一张帧图推不出来、带参考素材 → r2va、什么都没有 → t2v）。复用而不是新写一份，
//     否则"增强看到什么素材"与"实际发给哪个部署"会各说各的。
func routingTaskType(body map[string]any, norm *relaycommon.TaskSubmitReq) string {
	if mode := routingImageMode(body, norm); mode != "" {
		if strings.EqualFold(mode, "video-extension") {
			return common.FacadeTaskTypeI2V
		}
	}
	if norm != nil {
		if key, ok := common.NormalizeRoutedTaskType(norm.TaskType()); ok {
			return key
		}
		if strings.TrimSpace(norm.TaskType()) != "" {
			return "" // 明确声明了别的玩法,不猜
		}
	}
	if tt := resolveCompilerTaskType(body, norm); tt != "" {
		return string(tt)
	}
	return ""
}

// routingImageMode 取 metadata.image_mode（对象或 JSON 编码的字符串都收）。
//
// 优先读**归一化后**的那份 metadata（norm.Metadata）：它已经把字符串形态解开了，
// 而 body 里可能还是一段 JSON 文本。norm 解不出来时再退回原始 body。
func routingImageMode(body map[string]any, norm *relaycommon.TaskSubmitReq) string {
	if norm != nil {
		if v, ok := norm.Metadata["image_mode"].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	md, ok := expansionMetadata(body)
	if !ok {
		return ""
	}
	v, _ := md["image_mode"].(string)
	return strings.TrimSpace(v)
}

// applyAggregateExpansion 就地改写请求，返回**最终选中的生成段模型**。
//
// 返回值不是装饰：`generate.task_models` 之后同一个聚合可能落到两个 checkpoint 上，
// 而选渠道、计费、使用日志、任务记录读的都是 `modelRequest.Model`。早期实现只把
// 分派结果写进 body，distributor 仍拿展开前的 `generate.model` 赋值 —— 于是请求发给
// 了 A（body），却按 B 选渠道、按 B 计费，且**不报错**。所以这个值必须交回调用方。
//
// body 也必须改写：适配器构造上游请求时读的是 body 里的 model（图片生成尤其明显），
// 只改内存里那份会让上游收到一个它不认识的聚合模型名。
//
// 返回 ("", err) 表示请求应当被拒；成功时返回的名字一定非空。
func applyAggregateExpansion(c *gin.Context, publicName, realModel string, agg *common.AggregateModel) (string, error) {
	// **刻意不用 UnmarshalBodyReusable**:那个函数按 Content-Type 分派,遇到非
	// json/form/multipart 的类型会走 `else { skip }` 分支——**返回 nil 却什么都不填**。
	// 客户端没带 Content-Type 时,body 会是 nil:轻则这里改写落空(聚合模型名原样发给
	// 上游,上游报未知模型),重则往 nil map 写入直接 panic。而"把 model 换个值"本来
	// 就是纯 JSON 操作,不该看 Content-Type 脸色。直接取字节自己解析,行为与请求头无关。
	storage, err := common.GetBodyStorage(c)
	if err != nil {
		return "", fmt.Errorf("读取请求体失败: %w", err)
	}
	raw, err := storage.Bytes()
	if err != nil {
		return "", fmt.Errorf("读取请求体失败: %w", err)
	}
	// **UnmarshalWithNumber,不是 Unmarshal**:这里是对客户**整个请求体**做
	// 读-改-写,普通 Unmarshal 会把所有 JSON 数字变成 float64,超过 2^53 的整数
	// (seed、纳秒时间戳、id 形态的 metadata)在 Marshal 回去时被静默改值或写成
	// 指数形式,上游按整数解析直接拒。common/json.go 里这个函数的注释写的就是
	// 本场景("需要原样保留未改写字段再 Marshal 回去"),relay/task_media_rewrite.go
	// 的同类改写也用它。
	var body map[string]any
	if err := common.UnmarshalWithNumber(raw, &body); err != nil {
		// 最可能的成因是 multipart:/v1/images/edits 支持 multipart 提交
		// (relay/helper/valid_request.go 的 RelayModeImagesEdits 分支),而这里的
		// 展开只会读-改-写 JSON。报错要把这层说破,否则运营看到的是一句
		// "解析请求体失败",完全指不到"换 JSON 提交或别用聚合模型"这个动作上。
		if ct := c.Request.Header.Get("Content-Type"); strings.Contains(ct, "multipart/form-data") {
			return "", fmt.Errorf("聚合模型 %s 暂不支持 multipart 提交(Content-Type: %s),请改用 JSON 请求体,或直接调用生成段模型 %s", publicName, ct, realModel)
		}
		return "", fmt.Errorf("解析请求体失败: %w", err)
	}
	// 解析出 nil(body 为空、或内容是 JSON null)时必须报错,不能就地补一个空 map ——
	// 那样改写完只剩 {"model":...},prompt / size / 输入图全被丢掉,而请求还会照常发出去。
	if body == nil {
		return "", fmt.Errorf("请求体为空,无法展开聚合模型 %s", publicName)
	}
	// 客户要的最终尺寸,**必须在套 Overrides 之前读** —— Overrides 干的正是顶掉它这件事。
	// 只读改写后的那份,得到的永远是生成段的中间档,超分段就再也没有依据判断该不该跑。
	requestedSize, _ := body["size"].(string)
	requestedSize = strings.TrimSpace(requestedSize)
	// 客户显式给的时长**优先于 overrides.duration**。
	//
	// overrides.duration 的用途是给提示词增强编译器一个"时长事实"（不传时长就不编
	// singlecall，会静默回落 text 模板），不是替客户改时长。原来的实现无差别
	// `body[k]=v`，会把客户传的 10 s 覆盖成 5 s —— 而整条链路上没有任何地方报错，
	// 客户只会看到"我明明要 10 秒"。营销文案里的"客户显式传 duration 时以客户为准"
	// 依赖这一条，别删。
	requestedDuration := requestedDurationSeconds(body)
	// 先套 Overrides,再定 model —— 顺序不能反,见下面对 model 的保护。
	//
	// Overrides 是聚合模型存在的意义所在,不是可选装饰:客户传的尺寸语义是「我要的**最终**
	// 尺寸」,而生成段收到的必须是「**中间**尺寸」。以 2K 视频为例,客户传 size=2k,若原样
	// 透传给 H3 就正好是那个会 OOM / 被钳位的请求(H3 面积上限 768×1344),必须由这里改写
	// 成生成段吃得下的档位,最终的 2K 交给超分段产出。
	// 视频聚合的宽高比只能走 metadata,而且必须在 overrides 覆盖 size 之前补齐 —— 之后
	// 客户像素串里的宽高比就没有地方可以落了(见 alignVideoAspectRatio)。
	if agg.Type == "video" {
		alignVideoAspectRatio(body, agg, requestedSize)
	}
	for k, v := range agg.Generate.Overrides {
		if (k == "duration" || k == "seconds") && requestedDuration > 0 {
			continue
		}
		body[k] = v
	}
	// **归一化后的请求，只解一次，后面三处共用**（路由选段、增强段的事实收集、
	// 编译器输入）。必须在套完 Overrides 之后解：事实要描述真正发出去的那个请求。
	//
	// 早先只在增强那里解一次，取值点晚了十几行；现在选段也要读它（task_type），
	// 两次各解一遍不仅多一次序列化，更糟的是两处读到的 body 状态可能不同 ——
	// 那正是这个文件反复警告的"两边各说各的"，只是换成同一函数内的两次解析。
	norm := normalizeTaskRequest(body)
	// model 由展开结果决定,不允许被 Overrides 顶掉:运营在 overrides 里手滑写一个 model
	// 会让请求发去一个既非聚合模型、也非配置的生成段模型的地方,且不报错。
	//
	// **按玩法选生成段**：H3 的帧族（t2va/fl2va）与参考族（r2va）是两个部署，一个
	// 聚合模型名既要能出文生/帧驱动，也要能出多模态参考，就得在这里按 task_type 分派。
	// 选不出来（说不出玩法）时回落 `generate.model`，绝不猜。
	selected, err := selectGenerateModel(publicName, agg, body, norm, realModel)
	if err != nil {
		return "", err
	}
	realModel = selected
	body["model"] = realModel

	generateSize, _ := body["size"].(string)
	generateSize = strings.TrimSpace(generateSize)

	exp := &AggregateExpansion{
		PublicName:        publicName,
		Config:            agg,
		GenerateModel:     realModel,
		RequestedSize:     requestedSize,
		GenerateSize:      generateSize,
		RequestedDuration: requestedDuration,
	}
	exp.UpscaleSkipReason = upscaleSkipReason(requestedSize, generateSize)
	exp.UpscaleSkipped = exp.UpscaleSkipReason != ""

	// **交付不了就在花钱之前拒掉。**
	//
	// 固定倍率引擎(配了 upscale.sr_ratio)的成片短边是算得出来的:生成段短边 × 倍率。
	// 客户要的档位超过它时,这条流水线无论如何都交不出他要的东西 —— 继续跑只会烧掉
	// 增强与生成段两次 GPU 的钱,最后给他一张比承诺低一档的片子,而且**不报错**。
	//
	// 必须放在提示词增强之前:增强是一次真实的 LLM 调用,拒掉的请求不该先花这一笔。
	if agg.Upscale.IsEnabled() && !exp.UpscaleSkipped {
		if reason := upscaleUndeliverableReason(requestedSize, generateSize, agg.Upscale.SRRatio); reason != "" {
			// 带上聚合模型名:客户拿到的报错要能指回他自己调的那个名字。
			return "", fmt.Errorf("聚合模型 %s %s", publicName, reason)
		}
	}

	// 使用日志标签:客户调的是聚合名,两段的日志要能对回这个名字。有超分段真的要跑时,
	// 生成段那一条标成「生成段」;没有超分段的单段聚合只带聚合名,不标段。仅展示用。
	// **生成段一律标 stage**:早先只在"超分真要跑"时才标,于是图片/音乐与单段视频
	// 的日志只有一个模型名,看不出这是流水线的哪一段。客户与运营对着"生成段/超分段"
	// 两行账单时,第一行没有段名就必然要猜。
	labels := map[string]string{
		"aggregate_model": publicName,
		"pipeline_stage":  "generate",
	}
	// 分派到**非默认**生成段时才多记一个键：使用日志那一行的 model 本来就是最终选中的
	// 段模型，平时不需要重复；而"这次没用配置里的 generate.model"恰恰是排障时最常问的
	// 那句，且从日志本身看不出来。只在有信息量时写，避免给每条日志加噪音。
	if defaultModel := strings.TrimSpace(agg.Generate.Model); realModel != defaultModel {
		labels["generate_model"] = realModel
	}
	common.SetContextKey(c, constant.ContextKeyAggregateLabels, labels)

	// 提示词增强跑在这里 —— 生成段请求发出**之前**,否则改写就没有意义了。
	//
	// 它是一次同步的 LLM 调用,会给请求加上几秒延迟;这是这个功能的固有成本,不是缺陷
	// (体验区那条路是用户点按钮等,这里换成我们替他等)。EnhancePrompt 永远不返回错误,
	// 任何失败都体现为"用原始提示词继续",所以这里没有失败分支可漏。
	// 是否增强:配置给默认值,客户可以用请求体顶层的 prompt_optimizer 覆盖(与 MiniMax 官方同名),
	// 运营想锁死就配 lock_enabled。
	//
	// **读完必须把键从 body 删掉**:H3 / Music3 / ACE-Step 都不认这个字段,留着就是"多带一个键、
	// 不报错"的隐患。
	// 尺寸不合法的请求不该先进一次提示词改写:那次改写是一次同步 LLM 调用(实测约
	// 20 秒),而尺寸校验是纯本地计算(几十微秒)。校验放在增强之前,非法请求立刻
	// 400,改写根本不会发生;合法的"厂商档位表尺寸"(如 Seedream 的 1776x2368)也顺手
	// 归一,于是改写看到的就是真正要发出去的那个尺寸。
	//
	// 只对尺寸策略模型生效(NormalizeBilledImageSize 内部按模型名 gate),视频/音乐
	// 聚合不受影响。
	if rawSize, ok := body["size"].(string); ok {
		normalizedSize, sizeErr := relay.NormalizeBilledImageSize(realModel, rawSize)
		if sizeErr != nil {
			return "", sizeErr
		}
		if normalizedSize != rawSize {
			body["size"] = normalizedSize
		}
	}

	clientOptimizer := takePromptOptimizer(body)
	enhanceOn := agg.PromptEnhance.EffectiveEnabled(clientOptimizer)
	// 关掉时留一个显式标记:否则记录里只是没有 enhance_mode,与增强失败降级在库里长得一样。
	exp.EnhanceSkipped = !enhanceOn
	if clientOptimizer != nil && agg.PromptEnhance.AllowsClientOverride() {
		exp.EnhanceSource = "client"
	} else {
		exp.EnhanceSource = "config"
	}
	// 把「为什么没增强」写进日志标签 —— 但只在异常态:正常增强时这两个值没有信息量,
	// 塞进去只是给每条日志加噪音;客户主动关、或配置默认关,才是运营看日志时会问的两种情形。
	if exp.EnhanceSkipped || exp.EnhanceSource == "client" {
		labels["enhance_skipped"] = strconv.FormatBool(exp.EnhanceSkipped)
		labels["enhance_source"] = exp.EnhanceSource
	}
	if enhanceOn {
		// 音乐与视频/图片**改写的字段不同**,不能共用下面那段。
		//
		// MiniMax-Music3 的统一契约是反的:顶层 prompt 放**歌词**(门面把它映射到引擎
		// input),要改写的描述在 metadata.instructions。照视频那段改 body["prompt"],
		// 结果是把用户的歌词交出去"优化"、而描述一个字没动 —— 全程不报错。
		if isMusicAggregate(agg) {
			switch {
			case isMusic3Aggregate(agg):
				exp.Enhance = enhanceMusic3Aggregate(c, agg, body)
			case isAceStepAggregate(agg):
				exp.Enhance = enhanceAceStepAggregate(c, agg, body)
			default:
				// 声明成音乐聚合,但生成段的引擎族既不是 vLLM-Omni 音乐引擎也不是 ACE-Step。
				// **这时宁可一个字都不改**:落到下面视频那条路会把顶层 prompt
				// 当成提示词改写 —— Music3 那里它是歌词、ACE-Step 那里它是描述,
				// 两种都可能"静默毁数据",比不增强糟得多。
				// 配置校验(DryRunAggregateModel)已经对这种情况报了 error,这里只是
				// 让"配置没改就跑"不产生副作用。
				common.SysLog(fmt.Sprintf(
					"aggregate enhance: 聚合模型 %s 声明为音乐,但生成段 %q 既不是 vLLM-Omni 音乐引擎(MiniMax-Music3 / ACE-Music)也不是 ACE-Step,已跳过提示词增强",
					agg.Name, strings.TrimSpace(agg.Generate.Model)))
			}
		} else if prompt, _ := body["prompt"].(string); strings.TrimSpace(prompt) != "" {
			// 带客户的 Authorization 原样发起 —— 增强以客户身份走一遍 relay,
			// 于是计费/限流/日志与他自己调一次 chat 完全一致(分段计费)。
			// 事实一律从**归一化后**的请求读,不从原始 map 读。
			//
			// TaskSubmitReq.UnmarshalJSON 已经把几种合法编码收敛成一种:metadata 可以是
			// JSON 编码的字符串、duration 可以是字符串整数。直接读 map 会在这些形态下
			// 一条事实都取不到 —— 生成段照常按 metadata 里的 task_type 和素材跑,
			// 增强段却什么都不知道,于是改写出一段与素材无关的提示词,且不报错。
			//
			// 从**改写后**的 body 走一遍序列化,而不是用入口的原始字节:Overrides 可能
			// 改掉 duration 一类字段,事实要描述真正发出去的那个请求。
			resolved := resolveCompilerTaskType(body, norm)
			// 发给生成段的 size(客户传的,或 overrides 定的)。取 Overrides 之后的值:
			// 事实要描述真正发出去的那个请求。
			clientSize, _ := body["size"].(string)
			clientSize = strings.TrimSpace(clientSize)
			res := enhancePrompt(c.Request.Context(), agg,
				c.Request.Header.Get("Authorization"), service.EnhanceInput{
					Prompt:          prompt,
					ClientUserAgent: model.ClientUserAgent(c),
					// **玩法解析一次,三处共用。**
					//
					// ImageURLs 是真正发给模型看的素材,Compiler.Assets 是证据
					// 里描述它们的那份清单 —— 两者必须是同一批、同一顺序:
					// <Picture N> 的标号按证据发,而模型看到的是 ImageURLs。
					// 各算各的,模型就会看着第二张图去读"<Picture 1> 是首帧"。
					//
					// 解析不出玩法时(图片聚合、或一张帧图分不清首尾)传空,
					// 两个收集器都退回原来的尽力并集 —— 那条路不发标号。
					ImageURLs:   compilerImages(norm, resolved, body),
					VideoURLs:   compilerVideos(norm, resolved),
					TaskContext: buildTaskContext(body, norm),
					Compiler:    buildCompilerInput(body, norm, prompt, resolved),
					ClientSize:  clientSize,
				})
			exp.Enhance = res
			// 这个判断当前是**冗余**的:EnhanceResult 的契约保证降级时
			// EnhancedPrompt 就等于原 prompt,所以写不写回结果一样(去掉它做变异
			// 测试也不会见红)。留着是为了让"降级不改客户的提示词"这条意图在调用点
			// 就能读到,而不必翻到 service 层去确认契约;万一哪天那个契约变了,
			// 这里也不会跟着出错。
			if !res.Degraded {
				body["prompt"] = res.EnhancedPrompt
				// 增强定的画幅(qwen_pe)。客户传了 size 就以接口为准,永远不覆盖 ——
				// service 那边在这种情况下本来就不会给出 Size,这里再守一道。
				if res.Size != "" && clientSize == "" {
					body["size"] = res.Size
				}
			}
		}
	}

	data, err := common.Marshal(body)
	if err != nil {
		return "", fmt.Errorf("序列化请求体失败: %w", err)
	}
	if err := common.ReplaceRequestBody(c, data); err != nil {
		return "", fmt.Errorf("改写请求体失败: %w", err)
	}
	common.SetContextKey(c, constant.ContextKeyAggregateExpansion, exp)
	// 同步生图也进任务日志,但它的落库路径在 relay 包里 —— 拿不到这里的展开类型。
	// 所以在展开点就把"随任务持久化的形态"算好放进 context,两条路读同一份,
	// 不会出现"异步有 enhance 记录、同步没有"这种同一件事两种记法。
	common.SetContextKey(c, constant.ContextKeyAggregateTaskInfo, exp.ToTaskAggregateInfo(c))
	return realModel, nil
}

// ToTaskAggregateInfo 把一次聚合展开的结果转成随任务持久化的形态。
//
// 只在这里做一次转换,不让 model 包认识 middleware 的类型(那会造成包依赖倒置)。
//
// **超分段不是配了就一定跑**:客户要的最终档不高于生成段的起步档时跳过
// (判据与理由见 upscaleSkipReason)。跳过的表达方式是**不填** UpscaleModel ——
// TaskAggregateInfo.HasUpscale() 就是它的判据,轮询侧 TryAdvanceAggregatePipeline
// 据此根本不会提交第二段,不需要再加一个开关。
func (e *AggregateExpansion) ToTaskAggregateInfo(c *gin.Context) *model.TaskAggregateInfo {
	if e == nil {
		return nil
	}
	info := &model.TaskAggregateInfo{PublicModel: e.PublicName}
	// 增强段被配置关掉时 e.Enhance 为 nil,所以这一位必须在 if 之外拷贝。
	info.EnhanceSkipped = e.EnhanceSkipped
	info.EnhanceSource = e.EnhanceSource
	if e.Config != nil && e.Config.Upscale.IsEnabled() && !e.UpscaleSkipped {
		info.Stage = 1
		info.UpscaleModel = e.Config.Upscale.Model
		info.UpscaleTarget = e.Config.Upscale.Target
		// 超分段计费按交付档位记(配置里没写交付档位则回落到目标档位)。
		info.UpscaleDelivered = e.Config.Upscale.BilledSize()
		// 下发给超分引擎的倍率。nil = 沿用 4.0(见 service.aggregateUpscaleSRRatio)。
		// 必须随任务落库:超分段是轮询时才提交的,那时手上只剩任务里这份。
		info.UpscaleSRRatio = e.Config.Upscale.SRRatio
		// 只有真要跑第二段时才留客户令牌 —— 没有超分段就没人会用它,
		// 存了只是白白多一处明文凭证。
		info.CallerKey = strings.TrimPrefix(c.Request.Header.Get("Authorization"), "Bearer ")
	}
	if en := e.Enhance; en != nil {
		info.EnhanceModel = en.Model
		info.OriginalPrompt = en.OriginalPrompt
		info.EnhancedPrompt = en.EnhancedPrompt
		info.EnhanceDegraded = en.Degraded
		info.EnhanceReason = en.DegradeReason
		info.EnhanceMode = en.Mode
		info.ContentPlan = en.ContentPlan
		info.EnhanceUncertainties = en.Uncertainties
		info.CompilerRevision = en.CompilerRevision
		info.EnhanceFallbackReason = en.FallbackReason
		// 回落了但改写成功时 EnhanceDegraded 仍是 false(那一位的含义是"用了
		// 原始提示词"),所以要单独记一位"配置的档位没跑成"。
		info.EnhanceFellBack = strings.TrimSpace(en.FallbackReason) != ""
	}
	return info
}

// isMusicAggregate 这个聚合模型声称自己是音乐(不看引擎族)。
//
// 与 isMusic3Aggregate 分开是因为"声明为音乐"和"引擎族确实是 Music3"是两件事:
// 前者决定**绝不能**走视频那条改写路径(那会改歌词),后者决定按哪套字段语义改写。
func isMusicAggregate(agg *common.AggregateModel) bool {
	return agg != nil && strings.EqualFold(strings.TrimSpace(agg.Type), "music")
}

// isMusic3Aggregate 生成段是不是 vLLM-Omni 的音乐引擎(MiniMax-Music3 / ACE-Music)。
//
// 判据见 service.IsVllmOmniMusicGeneratingModel:优先运营声明的引擎族,**未声明时按模型名兜底**
// (出厂配置里的 minimax-music3 在刚部署的站点上通常还没在「音乐模型配置」里声明过)。
// 两者请求契约相同(prompt=歌词、metadata.instructions=描述),只有纯器乐一条不同。
// 声明了别的引擎族就一定不是它们 —— 同一个「文生音乐」标签下还挂着 ACE-Step,而两者的
// 字段语义相反(ACE-Step:prompt=描述、metadata.lyrics=歌词),认错等于改写错字段。
func isMusic3Aggregate(agg *common.AggregateModel) bool {
	if agg == nil {
		return false
	}
	return service.IsVllmOmniMusicGeneratingModel(agg.Generate.Model)
}

// minimaxMusicCompatPath MiniMax 官方音乐协议兼容层的路由(见 router/relay-router.go)。
const minimaxMusicCompatPath = "/v1/music_generation"

// isMiniMaxMusicCompatRequest 这次请求是不是走官方音乐协议兼容层。
//
// 兼容层的 body 形状与内部契约相反(官方:prompt=曲风描述、lyrics=歌词;
// 内部:prompt=歌词、metadata.instructions=曲风描述),而展开发生在兼容层
// 重建 body **之前**。按 body 字段猜形状会猜错 —— 官方请求完全可以不带
// lyrics、或在 metadata 里塞 instructions,猜错的后果是静默的(增强写进
// 兼容层会丢弃的字段,或干脆不增强)。路由是唯一不会说谎的判据。
func isMiniMaxMusicCompatRequest(c *gin.Context) bool {
	return c != nil && c.Request != nil && c.Request.URL != nil &&
		c.Request.URL.Path == minimaxMusicCompatPath
}

// enhanceMusic3Aggregate 改写音乐聚合的**描述**,歌词原样不动。
//
// 两条入口的字段语义相反,改写对象与歌词位都不同:
//
//	内部契约(/v1/videos 等):顶层 prompt = 歌词,metadata.instructions = 曲风描述
//	官方兼容层(/v1/music_generation):顶层 prompt = 曲风描述,顶层 lyrics = 歌词
//
// 与视频/图片那条路的三处不同,每一处都是"弄错了不报错"的坑:
//
//  1. 改写对象是描述位,不是歌词位 —— 歌词是只读上下文,改它等于毁掉用户的词。
//  2. 歌词作为**只读上下文**传下去(EnhanceInput.Lyrics → user 消息里的 LYRICS 块),
//     并在写回后守一道"歌词字节不变"。
//  3. 回填前用引擎的联合预算再核一次:caption + 歌词超过 5000 字符时,适配器会整条拒
//     (ValidateMusic3JointPrompt),而那时这次 LLM 调用已经计费 —— 客户拿到的是一个
//     400,账上还多了一笔。
//
// metadata 可能是对象也可能是 JSON 编码的字符串(见 expansionMetadata),写回走同一个
// helper,与 alignVideoAspectRatio 同一手法。官方兼容层那条路不读 metadata:
// 兼容层重建任务 body 时会丢掉 instructions(它由 prompt 映射),读了也是白读。
func enhanceMusic3Aggregate(c *gin.Context, agg *common.AggregateModel, body map[string]any) *service.EnhanceResult {
	official := isMiniMaxMusicCompatRequest(c)
	var caption, lyrics, lyricField string
	var md map[string]any
	if official {
		// 官方形状:描述在顶层 prompt,歌词在顶层 lyrics。
		caption, _ = body["prompt"].(string)
		caption = strings.TrimSpace(caption)
		lyrics, _ = body["lyrics"].(string)
		lyricField = "lyrics"
		if caption == "" {
			// prompt 空了兼容层必 400("prompt is required")—— 不为注定被拒的
			// 请求花一次增强的钱。
			return nil
		}
		// 与兼容层**同一个口径**(见 buildMusicTaskBody):Music3 没有歌词、或带了
		// is_instrumental=true,都会被 400;ACE-Music 则用 [Instrumental] 表示纯器乐。
		// 增强上下文和联合预算必须看最终真正交给引擎的歌词：带 is_instrumental=true
		// 时用户即使附了歌词也会被忽略，不能把它当唱词送给改写模型，也不能少算
		// [Instrumental] 的字符预算。
		instrumental, _ := body["is_instrumental"].(bool)
		if service.IsMusic3GeneratingModel(agg.Generate.Model) {
			if strings.TrimSpace(lyrics) == "" || instrumental {
				return nil
			}
		} else if instrumental || strings.TrimSpace(lyrics) == "" {
			lyrics = common.MusicInstrumentalLyrics
			body[lyricField] = lyrics
		}
	} else {
		var ok bool
		md, ok = expansionMetadata(body)
		if !ok {
			// metadata 解析不了:交给下游的校验去报错,不在这里猜着改。
			return nil
		}
		caption, _ = md["instructions"].(string)
		caption = strings.TrimSpace(caption)
		lyrics, _ = body["prompt"].(string)
		lyricField = "prompt"
		if caption == "" {
			// 没有描述就没有可改写的东西。**绝不用歌词顶上**:prompt 位是歌词,
			// 把它当 caption 改写等于毁掉用户的词,而引擎会把它当描述去生成编曲。
			return nil
		}
	}
	res := enhancePrompt(c.Request.Context(), agg,
		c.Request.Header.Get("Authorization"), service.EnhanceInput{
			Prompt:          caption,
			ClientUserAgent: model.ClientUserAgent(c),
			Lyrics:          lyrics,
			TaskContext:     service.BuildMusic3EnhanceContext(caption, lyrics),
		})
	if res == nil || res.Degraded {
		// 降级时 res.EnhancedPrompt 就是原 caption(EnhancePrompt 的契约),
		// 这里直接返回,下面的写回不需要再判一次。
		return res
	}
	if err := common.ValidateMusic3JointPrompt(res.EnhancedPrompt, lyrics, agg.Generate.Model); err != nil {
		// 降级而不是截断:截断一份已成型的三节 caption 会连标题一起砍掉,
		// 引擎拿到的是一段残缺描述;用原始描述至少是用户自己写的那句完整的话。
		common.SysLog(fmt.Sprintf(
			"aggregate enhance: 聚合模型 %s 增强后的描述超出 Music3 的联合预算,已回退为原始描述: %v",
			agg.Name, err))
		res.Degraded = true
		res.DegradeReason = err.Error()
		res.EnhancedPrompt = caption
		return res
	}
	if official {
		// 兼容层正是从 prompt 取描述 —— 写到 metadata.instructions 会被它丢弃。
		body["prompt"] = res.EnhancedPrompt
	} else {
		md["instructions"] = res.EnhancedPrompt
		body["metadata"] = md
	}
	// 除上面把 ACE-Music 的纯器乐歌词规范成 [Instrumental] 之外,歌词一字不动。
	// 这条在当前代码里恒真(上面只写描述位)—— 留着是因为它守的是 **静默毁数据**类错误:
	// 哪天有人在这条路上补一句 body[lyricField]=...，或者运营在 overrides 里塞了歌词位，
	// 用户拿到的是被改过的词,而且没有任何报错。
	// 歌词位随入口形状不同:内部形状是 prompt,官方形状是 lyrics。
	if cur, _ := body[lyricField].(string); cur != lyrics {
		body[lyricField] = lyrics
		common.SysLog(fmt.Sprintf(
			"aggregate enhance: 聚合模型 %s 的歌词在增强过程中被改动,已还原(%d 字 → %d 字,字段 %s)",
			agg.Name, len([]rune(cur)), len([]rune(lyrics)), lyricField))
	}
	return res
}

// isAceStepAggregate 生成段是不是 ACE-Step。判据与 isMusic3Aggregate 同源。
func isAceStepAggregate(agg *common.AggregateModel) bool {
	return agg != nil && service.IsAceStepGeneratingModel(agg.Generate.Model)
}

// enhanceAceStepAggregate 改写 ACE-Step 聚合的**曲风描述**,歌词原样不动。
//
// 与 Music3 那条正相反:
//
//	Music3   顶层 prompt = 歌词,   metadata.instructions = 曲风描述
//	ACE-Step 顶层 prompt = 曲风描述, metadata.lyrics      = 歌词
//
// 所以这里改 prompt 位(sample 模式下没有 prompt,描述在 metadata.sample_query)。
// 写错字段不会报错,只会把用户唱出来的词交给优化,引擎再拿它当曲风描述编曲。
//
// 超预算时**降级而不是截断**:截断一条 dense caption 会连用户要的维度一起砍掉,
// 而用回用户自己的原话至少是完整的一句;而超限本身会被适配器就地 400,那时 LLM
// 已经计费过了 —— 两头都不划算。
func enhanceAceStepAggregate(c *gin.Context, agg *common.AggregateModel, body map[string]any) *service.EnhanceResult {
	// 官方兼容层(/v1/music_generation)的歌词在顶层 lyrics,不在 metadata.lyrics;
	// 其余事实(sample_query / task_type / 参考音频)仍在 metadata 里,两条路都读。
	official := isMiniMaxMusicCompatRequest(c)
	md, mdOK := expansionMetadata(body)
	lyrics, sampleQuery, taskType := "", "", "t2m"
	hasSourceAudio := false
	explicitTaskType := false
	if official {
		lyrics, _ = body["lyrics"].(string)
	}
	if mdOK {
		if !official {
			lyrics, _ = md["lyrics"].(string)
		}
		sampleQuery, _ = md["sample_query"].(string)
		if v, ok := md["task_type"].(string); ok && strings.TrimSpace(v) != "" {
			taskType = strings.TrimSpace(v)
			explicitTaskType = true
		}
		for _, key := range []string{"reference_audio", "src_audio"} {
			if v, ok := md[key].(string); ok && strings.TrimSpace(v) != "" {
				hasSourceAudio = true
			}
		}
	}
	// 客户没写 task_type 时,不能想当然按 t2m:适配器用 taskTypeOfRequest 推断(显式值 →
	// 体验区配置的候选集),某个 ACE-Step 模型若只挂在 cover / repaint 这一个 tab 下,
	// 适配器会按那一档的字数上限校验,而这里按 t2m 预算产出并写着 text-to-music
	// —— 正是这轮修的那个缺陷的隐式入口。候选只有一个时就用它,否则维持 t2m。
	if !explicitTaskType {
		if cands := common.PlaygroundTaskTypeCandidates(agg.Generate.Model); len(cands) == 1 {
			taskType = cands[0]
		}
	}
	prompt, _ := body["prompt"].(string)
	if official && strings.TrimSpace(prompt) == "" {
		// 官方形状下 prompt 是描述;空了兼容层必 400("prompt is required"),
		// sample_query 也救不了 —— 不为注定被拒的请求花一次增强。
		return nil
	}
	field, caption := service.AceStepCaptionTarget(prompt, sampleQuery)
	if field == "" {
		// 没有可改写的描述。**绝不用歌词顶上** —— 那是把用户的词拿去优化。
		return nil
	}
	budget := service.AceStepCaptionBudget(agg.Generate.Model, taskType)
	res := enhancePrompt(c.Request.Context(), agg,
		c.Request.Header.Get("Authorization"), service.EnhanceInput{
			Prompt:          caption,
			ClientUserAgent: model.ClientUserAgent(c),
			Lyrics:          lyrics,
			TaskContext:     service.BuildAceStepEnhanceContext(caption, lyrics, taskType, hasSourceAudio, budget),
		})
	if res == nil || res.Degraded {
		// 降级时 res.EnhancedPrompt 就是原文(EnhancePrompt 的契约),不需要再写回。
		return res
	}
	if budget > 0 {
		if n := len([]rune(res.EnhancedPrompt)); n > budget {
			common.SysLog(fmt.Sprintf(
				"aggregate enhance: 聚合模型 %s 增强后的 caption 超出字数上限(%d → 上限 %d),已回退为原始描述",
				agg.Name, n, budget))
			res.Degraded = true
			res.DegradeReason = fmt.Sprintf("增强后的 caption 超出 %d 字上限", budget)
			res.EnhancedPrompt = caption
			return res
		}
	}
	if field == "sample_query" {
		md["sample_query"] = res.EnhancedPrompt
		body["metadata"] = md
	} else {
		body["prompt"] = res.EnhancedPrompt
	}
	// 歌词一字不动。当前代码恒真(上面只写 prompt / sample_query),留着守的是
	// **静默毁数据**类错误:哪天有人在这条路上补一句 body["prompt"]=…,用户的词就被换了。
	// 歌词位随入口形状不同:官方兼容层是顶层 lyrics,内部契约是 metadata.lyrics。
	if official {
		if cur, _ := body["lyrics"].(string); cur != lyrics {
			body["lyrics"] = lyrics
			common.SysLog(fmt.Sprintf(
				"aggregate enhance: 聚合模型 %s 的歌词在增强过程中被改动,已还原(%d 字 → %d 字,字段 lyrics)",
				agg.Name, len([]rune(cur)), len([]rune(lyrics))))
		}
	} else if mdOK {
		if cur, _ := md["lyrics"].(string); cur != lyrics {
			md["lyrics"] = lyrics
			body["metadata"] = md
			common.SysLog(fmt.Sprintf(
				"aggregate enhance: 聚合模型 %s 的歌词在增强过程中被改动,已还原(%d 字 → %d 字)",
				agg.Name, len([]rune(cur)), len([]rune(lyrics))))
		}
	}
	return res
}

// alignVideoAspectRatio 给视频聚合的生成段补齐宽高比(写进 metadata.aspect_ratio)。
//
// 两个缺口都是线上实测过的:
//  1. 顶层 aspect_ratio 不会被透传 —— 适配器只认 metadata,顶层的键在解析请求时就丢了。
//     这里把它搬进 metadata。
//  2. 客户传竖版像素串(1080x1920)时,overrides 把生成段的 size 换成 768P,像素串里的
//     宽高比就没地方落了,生成段按默认 16:9 出,成片是横版。这里从像素串推导到最近的
//     具名比例。
//
// 优先级:metadata 里显式给的 > 顶层给的 > 从像素串推导。推导只在 overrides 覆盖了 size
// 时才做 —— 没覆盖时像素串会原样到达适配器,由它自己处理。
func alignVideoAspectRatio(body map[string]any, agg *common.AggregateModel, requestedSize string) {
	md, ok := expansionMetadata(body)
	if !ok {
		return // metadata 无法解析时不动它,交给后续的校验报错
	}
	changed := false
	if top, _ := body["aspect_ratio"].(string); strings.TrimSpace(top) != "" {
		if _, has := md["aspect_ratio"]; !has {
			md["aspect_ratio"] = strings.TrimSpace(top)
			changed = true
		}
	}
	if _, has := body["aspect_ratio"]; has {
		delete(body, "aspect_ratio")
		changed = true
	}
	if _, has := md["aspect_ratio"]; !has {
		if _, overridden := agg.Generate.Overrides["size"]; overridden {
			if w, h, ok := common.DimsFromSize(requestedSize); ok {
				if ar := common.NearestH3AspectRatio(w, h); ar != "" {
					md["aspect_ratio"] = ar
					changed = true
				}
			}
		}
	}
	if changed {
		body["metadata"] = md
	}
}

// expansionMetadata 取请求体里的 metadata 对象。它可能是对象,也可能是 JSON 编码的字符串
// (TaskSubmitReq 两种都收)。缺失时返回一个新的空对象;无法解析时返回 false。
func expansionMetadata(body map[string]any) (map[string]any, bool) {
	switch v := body["metadata"].(type) {
	case nil:
		return map[string]any{}, true
	case map[string]any:
		return v, true
	case string:
		if strings.TrimSpace(v) == "" {
			return map[string]any{}, true
		}
		var md map[string]any
		if err := common.UnmarshalJsonStr(v, &md); err != nil || md == nil {
			return nil, false
		}
		return md, true
	}
	return nil, false
}

// upscaleSkipReason 判断这次要不要跑超分段,要跑返回空串,不跑返回原因。
//
// # 为什么需要这个判断
//
// 超分段过去是**无条件**跑的:controller 的 buildTaskAggregateInfo 只看
// `Upscale.IsEnabled()`,完全不看客户要哪一档。于是配了超分段的流水线,不管客户端
// 选 768P 还是 2K,最后一段都会跑一次,客户付了超分的钱、拿到的却不是他选的那一档。
// 现网的实际形态:`generate.overrides.size=768P` + `upscale.model=seedvr2` +
// `target_size=2k` —— SeedVR2 连请求里的 size 都不读(它只认自己部署 config 的档位),
// 于是选 768P 的客户拿到的是 1920×1104,而不是他点的 1344×768。
//
// 客户传的 size 语义上就是**最终尺寸**(Overrides 那段注释立的定义),那么它等于或
// 低于生成段的起步档时,超分段没有任何理由存在 —— 直接交生成段的成品,一档不差。
//
// # 为什么判据是「不比生成段小就该超分」而不是「和 target_size 比」
//
// target_size 是配置的承诺,而客户要的是他点的那一档。拿 2k 承诺去否掉客户的 1080P,
// 就又回到「客户端选的档位不生效」那个要修的毛病上了。生成段实际出多大才是事实。
//
// # 拿不到依据时一律照旧跑超分
//
// 客户没传 size(老集成方、以及「一个模型名只承诺一个档」的用法)、
// 或者两边任一档解析不出短边 —— 都不跳过。跳过是一次**少干活**的决定,必须有明确
// 依据;没有依据就维持既有行为,宁可多跑一段也不能让承诺的 2K 静默变成 768P。
func upscaleSkipReason(requestedSize, generateSize string) string {
	if requestedSize == "" {
		return ""
	}
	requested := common.SizeShortEdge(requestedSize)
	generate := common.SizeShortEdge(generateSize)
	if requested <= 0 || generate <= 0 {
		return ""
	}
	if requested > generate {
		return ""
	}
	return fmt.Sprintf("客户要 %s(短边 %d)不高于生成段的 %s(短边 %d),超分段跳过",
		requestedSize, requested, generateSize, generate)
}

// upscaleUndeliverableReason 固定倍率超分引擎交付不了客户要的档位时返回原因,否则返回空串。
//
// 只在超分段要跑、且配了 sr_ratio(固定倍率)时判定;任一尺寸解析不出就不拦
// (与 upscaleSkipReason"拿不到依据就维持既有行为"同口径)。
//
// # 为什么这是拦截而不是降级
//
// 配了 sr_ratio 等于声明了引擎的契约:成片短边恒为 生成段短边 × 倍率(RelayVSR_X2 严格
// 按输入 × 2 出片,连 target_short_edge 都不读)。客户要 4K(2160)而流水线的天花板是
// 1536 时,两个选择:
//
//   - 跑完、交付 1536,不报错 —— 客户付 4K 的钱拿 1536,而且**永远查不出为什么**;
//   - 现在拒掉 —— 一次 400,零成本,客户立刻知道该换 2K。
//
// 取后者。拦在聚合展开阶段,提示词增强与生成段都还没发生,所以这次拒绝**一分钱都不花**。
//
// # 已知差异:超宽/超窄比例(21:9、9:21)按档位词算,不按实际画幅
//
// 这里比较的是**档位词的短边**(生成段 768P → 768),而 21:9 / 9:21 的真实画布是
// 1536×672 / 672×1536,短边其实是 672 —— 乘 2 之后成片短边 1344,不是 1536。所以这两种
// 比例下"天花板 1536"这句提示是偏高一点的,但**结论仍然正确**:它们本来就被允许交付
// (1344 < 2160,不会被 4K 请求命中),按总像素(4.13M)也高于 2K 档的 3.69M,照常按 2K
// 计费。要让拦截精确到画幅,就得在展开阶段复刻一遍 H3 的画布推导;那会把"聚合配置"和
// "某个引擎的 buckets 表"耦在一起,而收益只是让一条已经不会误拦的提示更准确,本期不做。
func upscaleUndeliverableReason(requestedSize, generateSize string, ratio *float64) string {
	if ratio == nil {
		// 没配倍率 = 引擎按自己的部署 config 出片,交付短边不是我们能算出来的,
		// 此时拦截就是拿猜测去否掉请求。
		return ""
	}
	requested := common.SizeShortEdge(requestedSize)
	generate := common.SizeShortEdge(generateSize)
	if requested <= 0 || generate <= 0 {
		return ""
	}
	deliverable := int(float64(generate) * *ratio)
	if requested <= deliverable {
		return ""
	}
	return fmt.Sprintf("最高交付短边 %d(生成段 %s 短边 %d × 倍率 %g),无法满足 size=%s(短边 %d)",
		deliverable, generateSize, generate, *ratio, requestedSize, requested)
}

// collectInputVideos 本次要给增强模型看的参考视频。
//
// **视频以前完全没传** —— buildEnhanceRequest 的参数里只有 imageURLs，
// 于是用户传一段参考视频，增强模型压根不知道它存在，却被模板要求
// "看着素材写"。那时它只能编。
//
// 只有参考族（r2va/r2v/rv2v）会带参考视频；帧族的输入是静态帧。
// enhancePrompt 做成变量是为了能在测试里截获**真实调用点**传出去的
// EnhanceInput。
//
// 这一轮的教训:只测 compilerImages 本身证明不了它被接上了 —— 把调用点换回
// collectInputImages,那种测试照样全绿(变异校准里真漏过一次)。而这里恰恰是
// 「发给模型的素材」与「证据里描述的素材」必须一致的地方。
var enhancePrompt = service.EnhancePrompt

func collectInputVideos(norm *relaycommon.TaskSubmitReq) []string {
	if norm == nil {
		return nil
	}
	switch norm.TaskType() {
	case "r2va", "r2v", "rv2v":
		return norm.RefVideos()
	}
	return nil
}

// collectInputImages 从请求体里收集输入图,喂给增强模型看。
//
// 顶层的 image / images / input_reference 覆盖图生图与首尾帧;**参考生视频(r2va)的
// 参考图不在顶层**,它在 metadata.src_ref_images 里 —— 顶层的 image 是"首帧",与参考素材
// 是不同的键,调用方混用会让上游的输入形态判定失准,所以两边必须分开收集。
//
// 漏掉 metadata 那一份的后果不是"少看几张图":参考生视频的全部创作意图就在参考素材里,
// 增强模型只能从文字猜,会凭空臆造出与素材打架的描述(见 SendInputImages 的字段注释),
// 而生成模型是看得见素材的。这正是该开关默认为开要防的事故,只是换了个入参位置。
//
// **只收图片**;参考视频走 collectInputVideos,编成 `video_url` part。分开收是因为两者
// 的标号空间是分开的(<Picture N> 与 <Video N>),混在一个列表里会让标号错位。
//
// 参考音频仍然不收:增强模型这一侧没有音频通道,塞进去只会被忽略或整条请求被拒。
// 它的存在通过 buildTaskContext 的文字声明传达(「N 段参考音频,标号 <Audio N>」)。
func collectInputImages(body map[string]any, norm *relaycommon.TaskSubmitReq) []string {
	// **按 task_type 只收生成段真正会用到的那一组**,顺序与 buildTaskContext 的
	// <Picture N> 标号一致。
	//
	// 混着收会同时坏两件事:标号错位(参考图被顶层图往后挤,<Picture 1> 指向了别的素材),
	// 以及把生成段根本不看的素材摆到增强模型面前 —— 它会照着一张不参与生成的图去写。
	// 两者都不报错,只是改写出的提示词描述的是另一个输入。
	if norm != nil {
		switch norm.TaskType() {
		case "r2va", "r2v", "rv2v":
			// 参考族只吃 metadata.src_ref_images;顶层图不在它的输入契约里。
			return norm.RefImages()
		case "i2v", "l2va", "flf2v", "s2v":
			// 帧族只吃顶层条件图,且 images / image / input_reference 是**回落关系**
			// 而不是并集 —— 取并集会让同一张图数两遍,<Picture N> 整体后移。
			return norm.FrameImages()
		}
	}
	// 说不出 task_type(图片聚合、或调用方没显式指定)时尽力收集:顶层在前、参考在后。
	// 这条路径不发标号,所以这里取并集是安全的 —— 宁可多给增强模型看一张,
	// 也别漏掉调用方用非常规别名传的那张。
	out := topLevelImages(body)
	if norm != nil {
		out = append(out, norm.RefImages()...)
	}
	return out
}

// topLevelImages 取顶层的条件图。三个键都收:公共校验把 image 归一进 images,
// 适配器在 images 为空时补 input_reference,这里覆盖调用方可能用的每一种写法。
func topLevelImages(body map[string]any) []string {
	var out []string
	appendVal := func(v any) {
		switch t := v.(type) {
		case string:
			if strings.TrimSpace(t) != "" {
				out = append(out, t)
			}
		case []any:
			for _, item := range t {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					out = append(out, s)
				}
			}
		}
	}
	for _, key := range []string{"image", "images", "input_reference"} {
		if v, ok := body[key]; ok {
			appendVal(v)
		}
	}
	return out
}

// normalizeTaskRequest 把改写后的 body 过一遍 TaskSubmitReq 的解码,拿到归一化的
// metadata / duration。解不出来(图片聚合的请求体就不是这个形状)返回 nil,
// 调用方按"说不出事实"处理 —— 中间件不因为解析失败挡住本能跑通的生成。
func normalizeTaskRequest(body map[string]any) *relaycommon.TaskSubmitReq {
	raw, err := common.Marshal(body)
	if err != nil {
		return nil
	}
	var req relaycommon.TaskSubmitReq
	if err := common.Unmarshal(raw, &req); err != nil {
		return nil
	}
	return &req
}

// buildTaskContext 把本次请求的**既成事实**编成一段给增强模型看的说明。
//
// 增强模型看不到调用方的面板:它只拿到一句"一只猫在窗台打盹",分不出这是首帧生视频
// 还是首尾帧,更不知道有几张参考素材、成片多长。猜错同样不报错,只是默默出差档 ——
// 体验区早就踩过,那边的对策是 buildH3OptimizeContext(`web/classic/src/constants/
// h3Prompt.constants.js`),这里是同一件事的后端版。
//
// **措辞与标号逐字抄自前端那份**(`<Picture 1>` / `<Video 1>` / 两位小数的时长,
// 以及每句里的 "Emit the <X> alignment instruction")。不是风格问题:H3 的 guide 就是
// 用这套标号和这几句指代素材与对齐动作的,自造一套等于让模型去对齐一个它没见过的
// 体系;尤其**丢掉肯定句而留下 T2VA 的否定句**最糟 —— 帧类任务从没被要求发出对齐指令,
// 纯文生却明确说别发。两处将来要一起改。
//
// **唯一的有意分歧是参考音频的条数**:前端那份的入参是布尔量(`hasRefAudio`),写死
// "1 reference audio";而平台后端 R2VA 收最多三段(adaptor.go 的 maxR2VARefAudios),
// 这里按实际条数输出。抄成 1 会让后两段在增强模型眼里不存在。
//
// 与模板的分工:模板(system_prompt)说"产出长什么样",这段说"这一次的输入是什么",
// 所以它**无条件拼上**,运营改写过模板也不例外 —— 事实不该被模板覆盖掉。
//
// 判据只用 metadata.task_type 与素材字段这些**平台统一任务契约**里的东西,不去猜模型;
// 说不出任何事实时返回空串,拼上去等于没拼。
func buildTaskContext(body map[string]any, norm *relaycommon.TaskSubmitReq) string {
	if norm == nil {
		return ""
	}
	// **只用显式的 task_type,不接形态兜底。**
	//
	// 兜底是给编译路径(ir / singlecall)用的,那条路有传输检查兜着;text 这条
	// 是纯文本改写,没有任何地方能校验,少说一句事实比说一句猜的安全 ——
	// 这一段的全部意义就是"陈述既成事实"。
	taskType := norm.TaskType()

	var facts []string
	switch strings.TrimSpace(taskType) {
	case "r2va":
		var parts []string
		if n := len(norm.RefImages()); n > 0 {
			parts = append(parts, fmt.Sprintf("%d reference image(s), labelled %s", n, pictureLabels(n)))
		}
		if n := len(norm.RefVideos()); n > 0 {
			parts = append(parts, fmt.Sprintf("%d reference video(s), labelled %s", n, videoLabels(n)))
		}
		// R2VA 最多收三段参考音频(adaptor.go 的 maxR2VARefAudios),H3 的 guide 按
		// <Audio N> 逐条指代。写死成 1 会让增强模型以为只有一段,后两段在它眼里不存在。
		//
		// **有参考视频时不写号。** 引擎会给带音轨的参考视频先占一个 <Audio> 槽位,
		// 而网关判断不了那段视频有没有音轨 —— 写死 <Audio 1> 就会把音色指到视频自己的
		// 音轨上(不报错,只是人声不对)。口径与 singlecall 的证据一致,见
		// service/aggregate_enhance_singlecall.go 的 buildSingleCallEvidence。
		if n := len(norm.RefAudios()); n > 0 {
			if len(norm.RefVideos()) > 0 {
				parts = append(parts, fmt.Sprintf(
					"%d user-supplied audio reference(s) (voice-timbre reference); refer to them as "+
						"the user-supplied audio reference and do NOT write an <Audio N> index — "+
						"the engine assigns it, and a reference video may take the first slot", n))
			} else {
				parts = append(parts, fmt.Sprintf(
					"%d reference audio(s), labelled %s (voice-timbre reference)", n, audioLabels(n)))
			}
		}
		assets := "none yet"
		if len(parts) > 0 {
			assets = strings.Join(parts, "; ")
		}
		facts = append(facts,
			fmt.Sprintf("Task: full-reference rewrite. Available reference assets: %s.", assets))
	case "flf2v":
		// 关键帧的两张图在顶层 images 里,顺序即首帧、尾帧。只给一张时**不猜**是首是尾
		// ——猜反了模型会朝着错误的方向收敛,而只陈述"有一张关键帧"至少不会误导。
		if countRefs(body["images"]) >= 2 {
			facts = append(facts,
				"Task type: FL2VA. <Picture 1> is the first frame and <Picture 2> is the last frame. Emit the FL2VA alignment instruction, and prefer a single shot.")
		} else {
			facts = append(facts, "Task type: keyframe-driven. <Picture 1> is a keyframe of the shot.")
		}
	case "i2v":
		facts = append(facts,
			"Task type: I2VA. <Picture 1> is the first frame. Emit the I2VA alignment instruction and develop forward from it.")
	case "l2va":
		// l2va 是"只给尾帧、反推开头"。它与 i2v 的输入形态完全一样(都是一张图),
		// 差别只在语义 —— 不说破,增强模型只会按最常见的 i2v 去写"从这张图往下发展",
		// 方向正好反了。这正是 flf2v 分支"只给一张时不猜是首是尾"要回避的歧义,
		// 而 l2va 这里是**知道**的,不该跟着不猜。
		facts = append(facts,
			"Task type: L2VA. <Picture 1> is the LAST frame, not the first. Emit the L2VA alignment instruction and converge onto it at the end.")
	case "t2v":
		facts = append(facts,
			"Task type: T2VA. There is no reference image. Do NOT emit any alignment instruction; begin directly with integrated_multimodal_description.")
	}

	// 时长只认显式的 duration(字符串整数由 TaskSubmitReq 归一化)。
	//
	// **不跟 seconds 回落**,尽管 gpustackplus 会跟:那条回落只对确实读 Seconds 的渠道
	// 成立(见 VideoSecondsFallback 的说明),而聚合展开跑在**选渠道之前**,这里根本
	// 不知道生成段会落到哪个渠道。对 kling/vidu/jimeng 这类忽略 Seconds 的渠道,
	// 跟了就是告诉增强模型"成片 10 秒",而上游按自己的默认出 5 秒 —— 分镜时间点
	// 全部落在片子之外。计费侧对同一件事是设了渠道闸的(videoBillingSeconds 先判
	// TaskPlatform),我们拿不到那个判据,就只能不说。
	//
	// 代价是 gpustackplus + 只给 seconds 的请求会少一条时长约束。少说一句事实,
	// 比说一句错的安全 —— 这一段的全部意义就是"陈述既成事实"。
	if seconds := float64(norm.Duration); seconds > 0 {
		facts = append(facts, fmt.Sprintf(
			"Effective video duration: %.2f seconds. Every cut timestamp must fall strictly inside it.", seconds))
	}

	if len(facts) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n\n---\n\nCurrent request:\n\n")
	for _, f := range facts {
		b.WriteString("- ")
		b.WriteString(f)
		b.WriteString("\n")
	}
	return b.String()
}

// countRefs 数一个素材字段里有几项。单个字符串算一项,数组按非空项数,其余算 0。
func countRefs(v any) int {
	switch t := v.(type) {
	case string:
		if strings.TrimSpace(t) != "" {
			return 1
		}
	case []any:
		n := 0
		for _, item := range t {
			if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
				n++
			}
		}
		return n
	}
	return 0
}

func pictureLabels(n int) string {
	if n > 1 {
		return fmt.Sprintf("<Picture 1>..<Picture %d>", n)
	}
	return "<Picture 1>"
}

func audioLabels(n int) string {
	if n > 1 {
		return fmt.Sprintf("<Audio 1>..<Audio %d>", n)
	}
	return "<Audio 1>"
}

func videoLabels(n int) string {
	if n > 1 {
		return fmt.Sprintf("<Video 1>..<Video %d>", n)
	}
	return "<Video 1>"
}

// GetAggregateExpansion 取本次请求的聚合展开结果;非聚合请求返回 nil。
func GetAggregateExpansion(c *gin.Context) *AggregateExpansion {
	v, ok := common.GetContextKey(c, constant.ContextKeyAggregateExpansion)
	if !ok {
		return nil
	}
	exp, _ := v.(*AggregateExpansion)
	return exp
}

// buildCompilerInput 这一次请求的**结构化事实**,供 IR 编译用。
//
// 和 buildTaskContext 是同一批事实的两种形态:那份是给模型读的英文散文
// (text 模式把它拼进系统提示词),这份是给编译器用的结构体。两份都从
// 归一化后的请求取,不从原始 map 取 —— 原始 map 里 metadata 可能是一个
// JSON 编码的字符串,直接读一条事实都取不到,而且不报错。
//
// 推不出形态时返回 nil:编译 IR 的前提是知道这是什么玩法,
// 靠猜出来的 task_type 会让渲染器把尾帧当首帧。宁可回落到 text。
func buildCompilerInput(body map[string]any, norm *relaycommon.TaskSubmitReq, prompt string, taskType hilo.TaskType) *hilo.CompilerInput {
	if norm == nil {
		return nil
	}
	if taskType == "" {
		return nil
	}

	// **时长只读 Duration,不跟 seconds 回落。**
	//
	// 判据和 buildTaskContext 那边完全一样(见那里的长注释):聚合展开跑在
	// **选渠道之前**,不知道生成段会落到哪个渠道,而 kling/vidu/jimeng 完全
	// 忽略 Seconds。EffectiveDuration 的注释里点名禁止了我们这类调用方。
	//
	// 在编译这条路上后果比 text 那边更重:text 模式只是少说一句事实,而
	// singlecall 会**断言**这个时长 —— 它进 evidence 的
	// task.duration_seconds,传输检查硬要求镜头时间加起来等于它。于是编出
	// 一条对得上"我们以为的时长"的分镜表,而上游按自己的默认出片,每一个
	// 切点都落在成片之外,没有任何地方报错。
	//
	// 不知道时长就不编:它是必填事实,靠猜不如不做。
	duration := float64(norm.Duration)
	if duration <= 0 {
		return nil
	}

	roles := hilo.FrameRolesFromTask(string(taskType), norm.FrameImages(), norm.RefImages())

	in := &hilo.CompilerInput{
		UserRequest:     prompt,
		TaskType:        taskType,
		DurationSeconds: duration,
		GenerateAudio:   readGenerateAudio(body, norm),
	}

	// **顺序必须和素材发给模型的顺序一致:先图后视频。**
	//
	// IR 渲染时 BuildReferenceInventory 按这个顺序发 <Picture N> / <Video N>
	// 标号。这里排错序,模型看到的第二张图会被渲染成 <Picture 1> ——
	// 提示词指着的素材和它描述的不是同一个,而且完全不报错。
	// **按已解析的 taskType 选素材,不能复用 collectInputImages。**
	//
	// 那个函数按**显式** norm.TaskType() 分派,说不出玩法时走"尽力并集"分支
	// (topLevelImages 把 image / images / input_reference 三个键全收),而它
	// 之所以敢取并集,注释写得很清楚:「这条路径不发标号,所以这里取并集是
	// 安全的」。
	//
	// 形态兜底把那个前提打破了 —— 并集分支第一次进入**发 <Picture N> 标号**
	// 的这条路。而推断用的 FrameImages() 是**回落**(images 优先,否则 image,
	// 否则 input_reference),两边口径不一致:调用方同时给了 image 和 images
	// 时,并集会把 image 那张排在最前,于是 image_1 是个谁也没绑定的幽灵
	// (IRBindingRole 返回 ""),真正的首帧滑到 image_2,提示词里每个
	// <Picture N> 都比生成段实际收到的错开一位 —— 全程不报错。
	for i, u := range compilerImages(norm, taskType, body) {
		in.Assets = append(in.Assets, hilo.CompilerAsset{
			AssetID:   fmt.Sprintf("image_%d", i+1),
			MediaType: "image",
			Role:      roles.IRBindingRole(u),
			URL:       u,
		})
	}
	for i, u := range compilerVideos(norm, taskType) {
		in.Assets = append(in.Assets, hilo.CompilerAsset{
			AssetID:   fmt.Sprintf("video_%d", i+1),
			MediaType: "video",
			Role:      "reference", // 只有参考族带视频
			URL:       u,
		})
	}
	// **参考音频也要进证据,但只进"标签"不进内容。**
	//
	// 官方 r2va 的六节里,<Audio N> 是一条正经的 subject 定义(音色参考),
	// 而且官方会把参考视频自带的音轨也算作 <Audio 1>、用户给的音频顺延。
	// 早先这里压根没有音频,于是模型无从知道它存在 —— 用户传了音色参考,
	// 提示词里一个字都不提,H3 只能自己编一条嗓子。这是不报错的那类错。
	//
	// 只发 URL 不发字节:增强模型看到的仍是"有一段参考音频、它是什么角色"。
	// 内容(说了什么、音色如何)反过来由模型**读不到就别说** ——
	// ref-en.txt 对 <Audio N> 的定义本来就是这个写法(描述角色,不转录内容)。
	//
	// 排在视频之后,与单次证据里的 <Audio N> 编号口径一致。
	for i, u := range norm.RefAudios() {
		if strings.TrimSpace(u) == "" {
			continue
		}
		in.Assets = append(in.Assets, hilo.CompilerAsset{
			AssetID:   fmt.Sprintf("audio_%d", i+1),
			MediaType: "audio",
			Role:      "reference",
			URL:       u,
		})
	}
	return in
}

// compilerTaskType 把平台 task_type 归一成编译器认识的那五个之一。
//
// **不认识就返回 false,让调用方跳过编译、直接走 text。**
//
// 下面那个 switch 只认五个值。而平台上真实存在别的 —— 参考族就有
// r2v / rv2v(见 collectInputImages 与 gpustackplus 的适配器),还有 s2v /
// sr / v2v 等一整族别的能力。原样透传进去的后果不是"报个错就完了":
// 这个值会写进 evidence 的 task.type,而传输检查拦下来的**是我们写的
// 字段、不是模型写的**,重修让模型改它也改不掉。客户要为此白等一次完整
// 编译加一轮重修(最多 service.singleCallTimeout),然后才静默回落 text。
//
// r2v / rv2v 语义上就是参考族,归到 r2va;其余不认识的一律跳过。
// **白名单只有一份**：五个玩法词与别名表都在 common.NormalizeCompilerTaskType。
// 这里只做类型转换 + 一个刻意的分歧 —— 续写(continuation)不在编译口径里，
// 见 common.NormalizeCompilerTaskType 的注释（它的首帧是运行时抽出来的，
// 按 i2v 编出来的分镜描述的是一张还不存在的图）。
func compilerTaskType(raw string) (hilo.TaskType, bool) {
	key, ok := common.NormalizeCompilerTaskType(raw)
	if !ok {
		return "", false
	}
	return hilo.TaskType(key), true
}

// readGenerateAudio 这次要不要出声。**漏写 = 要** —— 与 relay/hilo/convert.go
// 的默认一致。
//
// # 必须同时看 metadata
//
// 官方客户端那条路上(/v1/video/minimax-v3/generate),请求进到聚合展开之前
// 已经被 HiloVideoConvert 改写过了:hilo.VideoRequest.ToTaskSubmit 把这个
// 标志**只写进 metadata**(convert.go 的 meta["generate_audio"]),顶层没有。
// 而出厂配置里带 prompt_enhance 的恰恰就是那几个 H3 聚合模型,走的就是这条路。
//
// 只读顶层的后果:客户明确传了 generate_audio:false,这里却读成 true,
// 它进 evidence 的 task.generate_audio,编译器据此写出整段
// overall_soundscape 与同步的音效描述 —— 而生成段实际提交的是
// metadata.generate_audio=false,出来一段无声视频。
//
// 提示词描述的声音根本不存在,而且没有任何地方报错。这正是本函数原注释警告
// 的那种两边不一致,只是方向反了。
func readGenerateAudio(body map[string]any, norm *relaycommon.TaskSubmitReq) bool {
	if v, ok := readBoolAny(body["generate_audio"]); ok {
		return v
	}
	if norm != nil {
		if v, ok := readBoolAny(norm.Metadata["generate_audio"]); ok {
			return v
		}
	}
	return true
}

// readBoolAny 读一个可能被编码成字符串的布尔。
//
// TaskSubmitReq.UnmarshalJSON 会把 metadata 从 JSON 字符串解开,但解开之后
// 里面的值仍可能是调用方写的 "false" 而不是 false —— 只认 bool 会把它当成
// "没写",于是回落到默认的"要出声"。
func readBoolAny(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(strings.TrimSpace(t)) {
		case "true", "1":
			return true, true
		case "false", "0":
			return false, true
		}
	}
	return false, false
}

// compilerImages / compilerVideos 按**已解析的**玩法取素材。
//
// 与 collectInputImages / collectInputVideos 的区别只有一点:那两个按显式
// task_type 分派,这两个按 buildCompilerInput 手上那个(可能是推断出来的)。
// 显式给了 task_type 时两者结果完全一致;缺失时才有分别 —— 见
// buildCompilerInput 里那段说明。
func compilerImages(norm *relaycommon.TaskSubmitReq, taskType hilo.TaskType, body map[string]any) []string {
	// **nil 也要走并集,不能直接返回 nil。**
	//
	// normalizeTaskRequest 在请求体装不进 TaskSubmitReq 时返回 nil —— 图片
	// 聚合正是这种形态(`"image": ["a.png","b.png"]`,而 Image 是 string)。
	// 而 collectInputImages 对 nil 是安全的:它从**原始 body** 里收
	// image / images / input_reference。在这里提前返回 nil,那类请求就从
	// "增强模型看得见素材"变成"一张都看不见",它只能瞎写 —— 正是这个文件
	// 反复警告的那种失败。
	if norm == nil || taskType == "" {
		// 解析不出玩法(图片聚合、或一张帧图分不清首尾):退回原来的尽力并集。
		// 那条路不发 <Picture N> 标号,并集是安全的 —— 见 collectInputImages。
		return collectInputImages(body, norm)
	}
	switch taskType {
	case hilo.TaskR2VA:
		// 参考族只吃 metadata.src_ref_images;顶层图不在它的输入契约里。
		return norm.RefImages()
	case hilo.TaskI2V, hilo.TaskL2VA, hilo.TaskFLF2V:
		// 帧族只吃顶层条件图,且 images / image / input_reference 是**回落
		// 关系**而不是并集 —— 取并集会让同一张图数两遍,<Picture N> 整体后移。
		return norm.FrameImages()
	}
	return nil // t2v 没有输入图
}

func compilerVideos(norm *relaycommon.TaskSubmitReq, taskType hilo.TaskType) []string {
	if norm == nil {
		return nil
	}
	if taskType == "" {
		return collectInputVideos(norm) // 同上:解析不出就退回原来的判据
	}
	if taskType != hilo.TaskR2VA {
		return nil // 只有参考族带视频
	}
	return norm.RefVideos()
}

// resolveCompilerTaskType 这次请求的玩法:显式优先,缺失时按形态兜底。
// 返回 "" 表示判不出来 —— 调用方据此退回不发标号的那条路。
//
// **「没给」和「给了但不支持」要分开。** 给了 ads2v / mv2v / v2v / s2v
// 这类:调用方明确声明了另一种玩法,编译器不支持它,就该跳过 —— 按形态硬推
// 成 t2v 等于给错误的玩法编提示词。
//
// 没给:官方客户端那条路不会走到这里(HiloVideoConvert 显式下发 task_type,
// 见 relay/hilo/convert.go);走到这里的是直连 /v1/video/generations 的
// 集成方 —— 他们此前一律拿不到增强,buildCompilerInput 返回 nil、
// singlecall/ir 立刻回落 text,而且不报错。
func resolveCompilerTaskType(body map[string]any, norm *relaycommon.TaskSubmitReq) hilo.TaskType {
	if norm == nil {
		return ""
	}
	if t, ok := compilerTaskType(norm.TaskType()); ok {
		return t
	}
	if strings.TrimSpace(norm.TaskType()) != "" {
		return "" // 明确声明了别的玩法
	}
	// **metadata 读不出来时不猜。**
	//
	// 判据是「归一化之后读不到」(`norm.Metadata == nil`)，**不是"原始 body 里它不是
	// 对象"**。两者在 metadata 被 JSON 编码成字符串时正好相反：
	// TaskSubmitReq.UnmarshalJSON 会把字符串解开（见 relay/common/relay_info.go 的
	// 那段），`norm.Metadata` 拿到的是真正的内容 —— 此时拒绝推断等于**明明有证据却说没有**，
	// 参考图请求于是被推成 t2v、按帧族提交，引擎回 400。
	//
	// 而"metadata 是数组/数字/坏 JSON"时 UnmarshalJSON 解不出对象，`norm.Metadata`
	// 仍是 nil —— 那种情况才真的没有证据：形态推断会看到"什么素材都没有"推出 t2v，
	// 可那份 metadata 里本来可能装着 task_type、src_ref_images、driver audio……
	// **缺证据不等于证据表明没有**，而这条路产出的提示词会明说 "There is no reference image"。
	//
	// `present && raw != nil` 这两个条件仍然要有：`"metadata": null` 与"没有 metadata 键"
	// 都是**合法的空 meta**（norm.Metadata 同样是 nil），必须照常推断 —— 只写
	// `norm.Metadata == nil` 会把它们一起拒掉，singlecall 静默回落 text 模板。
	if raw, present := body["metadata"]; present && raw != nil && norm.Metadata == nil {
		return ""
	}
	if t, ok := inferCompilerTaskType(norm); ok {
		return t
	}
	return ""
}

// inferCompilerTaskType 在缺 metadata.task_type 时按输入形态兜底。
//
// # 只推无歧义的
//
//	没有任何素材        → t2v
//	两张帧图            → flf2v(顺序即语义:[0] 首帧、[1] 尾帧)
//	只有参考素材        → r2va
//	**一张帧图          → 推不出来,返回 false**
//	**带参考音频        → 推不出来,返回 false**
//
// 一张帧图那条是硬边界,不是偷懒。relay/hilo/frames.go 顶部记着同一类错犯过
// 三次的由来:i2v 与 l2va 的输入形态**完全相同**,一张图到底是首帧还是尾帧,
// 只有 task_type 说得清。猜成 i2v 而实际是尾帧,后果是**视频从结尾往后长,
// 而且不报错**。
//
// 参考音频那条同理:顶层图 + metadata 驱动音频在生成段那边会被解析成 s2v
// (数字人,见 gpustackplus 的输入形态兼容表),而 s2v 根本不在编译器支持的
// 五个玩法里。按图数硬推成 flf2v 就是"猜一个形态",正是本函数拒绝做的事。
//
// # 帧优先于参考,与 ResolveFrameRoles 一致
//
// 那边写着「**首尾帧优先**:帧约束的语义更强(它直接决定画幅),参考图只是
// 风格参考」,并且会把 Refs 清空。这里的顺序必须一样 —— 反过来的话,同时
// 给了帧图和参考图的请求会被判成 r2va,而 FrameRolesFromTask(TaskR2VA, …)
// 压根不看 frameImages,真正的首尾帧语义就凭空消失了。
func inferCompilerTaskType(norm *relaycommon.TaskSubmitReq) (hilo.TaskType, bool) {
	if norm == nil {
		return "", false
	}
	nonEmpty := func(in []string) int {
		n := 0
		for _, u := range in {
			if strings.TrimSpace(u) != "" {
				n++
			}
		}
		return n
	}
	frames := nonEmpty(norm.FrameImages())
	refImgs := nonEmpty(norm.RefImages())
	refVids := nonEmpty(norm.RefVideos())

	// **带了编译器这五个玩法用不到的素材,一律不猜。**
	//
	// 键名必须对齐生成段那张形态表(gpustackplus 的
	// taskTypesCompatibleWithInputs),它判的是**这几个不同的键**:
	//
	//	metadata.audio      + 顶层图 → s2v(数字人)
	//	metadata.video                → sr / v2a
	//	metadata.src_video            → v2v / rv2v / mv2v / ads2v
	//	metadata.reference_audios     → 参考音频
	//
	// 早先这里只查了 RefAudios()(读的是 reference_audios),于是
	// `{images:[a,b], metadata:{audio:…}}` 被推成 flf2v,而生成段解析成
	// s2v —— 编译器照着"首尾帧"编一份提示词,发给一个数字人任务,不报错。
	// 同理 `{metadata:{video:…}}` 会被推成 t2v,而提示词里会断言
	// "There is no reference image",可请求里明明有一段视频。
	//
	// `source_video` 与 `src_video` 都要查：前者是**续写**的源片键，后者是 v2v/rv2v
	// 那一族。少查一个的后果是续写的请求被推成 t2v（它什么帧图/参考素材都没有），
	// 于是增强照"纯文生"写一份没有任何素材描述的分镜。
	if nonEmpty(norm.RefAudios()) > 0 ||
		hasMetadataMaterial(norm.Metadata, "audio", "video", "src_video", "source_video") {
		return "", false
	}

	switch {
	case frames > 0:
		// **有顶层帧图就不推断 —— 不管几张。**
		//
		// 这不是保守,是与生成段的契约对齐。它的名字推断对 H3 帧族写得很死
		// (gpustackplus adaptor.go 的 inferTaskType):
		//
		//	fl2va 分区同时服务 t2va + fl2va 两种玩法,名字给不出是哪一种,
		//	只能给兜底默认 t2v。**带图的直连请求必须显式声明
		//	metadata.task_type**。
		//
		// 线上实测过:两张图 + 无 task_type,我这边推成 flf2v,生成段解析成
		// t2v,然后 400「任务类型 t2v 不接受图片输入」。而增强跑在生成段校验
		// **之前** —— 那次编译白烧并且已经计费。
		//
		// 一张图那条另有理由,同样成立:i2v 与 l2va 的输入形态完全相同,
		// 猜成 i2v 而实际是尾帧,视频会从结尾往后长且不报错。
		return "", false
	case refImgs > 0 || refVids > 0:
		// 参考族可以推:生成段的名字推断对 ref2va 分区直接给 r2va,两边一致。
		return hilo.TaskR2VA, true
	default:
		// 什么素材都没有 → t2v。生成段对 fl2va 分区的兜底默认也是 t2v,一致。
		return hilo.TaskT2V, true
	}
}

// hasMetadataMaterial 这些 metadata 键里有没有装素材。
//
// 只判**有没有**,不判它是什么玩法 —— 玩法由生成段的形态表决定,这里复制
// 那份判断只会漂移。我们要的结论只有一个:出现了编译器管不了的素材,
// 所以不猜。
func hasMetadataMaterial(md map[string]any, keys ...string) bool {
	for _, k := range keys {
		switch v := md[k].(type) {
		case string:
			if strings.TrimSpace(v) != "" {
				return true
			}
		default:
			if len(common.MetadataStringList(md, k)) > 0 {
				return true
			}
		}
	}
	return false
}

// requestedDurationSeconds 客户显式传的时长（秒）。duration 优先，兼容 seconds 字符串。
//
// 只用于"overrides.duration 该不该生效"这一个判断 —— 增强编译器读的是归一化后的
// TaskSubmitReq，两处不要合并：那边还有"不认 seconds 回落"的渠道判据。
func requestedDurationSeconds(body map[string]any) int {
	if v, ok := body["duration"]; ok {
		if n, ok := jsonIntValue(v); ok && n > 0 {
			return n
		}
	}
	if v, ok := body["seconds"]; ok {
		// seconds 既可能是 "10"、10，也可能是 json.Number —— 只认 string 会让
		// overrides.duration 在数字形态下错误生效（客户明明传了时长）。
		if n, ok := jsonIntValue(v); ok && n > 0 {
			return n
		}
	}
	return 0
}

func jsonIntValue(v any) (int, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return int(i), true
		}
		if f, err := n.Float64(); err == nil {
			return int(f), true
		}
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(n, "s"))); err == nil {
			return i, true
		}
	}
	return 0, false
}

// takePromptOptimizer 读出客户请求体顶层的 prompt_optimizer(与 MiniMax 官方同名同位置),
// **并从 body 删除**:它不是生成段引擎的字段,透传下去只会多带一个没人认的键。
//
// 容忍三种写法:true / false / "true" / "false"(表单与部分 SDK 会传字符串)。
// 认不出时返回 nil,等同"客户没表态",继续用配置默认值 —— 静默忽略一个坏值,而不是让请求失败。
func takePromptOptimizer(body map[string]any) *bool {
	if body == nil {
		return nil
	}
	raw, ok := body["prompt_optimizer"]
	if !ok {
		return nil
	}
	delete(body, "prompt_optimizer")
	switch v := raw.(type) {
	case bool:
		out := v
		return &out
	case float64:
		// 有些 SDK 会把布尔序列化成 1/0;与 requestedDurationSeconds 对数字的口径一致。
		if v == 0 || v == 1 {
			b := v == 1
			return &b
		}
		return nil
	case json.Number:
		if i, err := v.Int64(); err == nil && (i == 0 || i == 1) {
			b := i == 1
			return &b
		}
		return nil
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1", "yes":
			t := true
			return &t
		case "false", "0", "no":
			f := false
			return &f
		}
	}
	return nil
}
