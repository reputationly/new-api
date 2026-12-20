package moderation

import (
	"context"
	"strings"

	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"
	"github.com/QuantumNous/new-api/setting/system_setting"
)

// 内容审核。见 docs/content-moderation-design.md §6。

type Action string

const (
	ActionPass   Action = "pass"
	ActionBlock  Action = "block"
	ActionReview Action = "review" // 放行但入人工复核队列
	ActionMask   Action = "mask"   // 仅文本：替换命中词后放行
	ActionError  Action = "error"  // 审核未能完成，处置交给 §6.4 的 fail 策略
)

// Stage 审核阶段。
const (
	StagePrompt     = "prompt"
	StageInputMedia = "input_media" // 第二期
	// StageOutput 产物（我们生成的图片/视频）。第三期，§12.4。
	//
	// 与 input_media 分开记：产物违规是模型的问题，输入违规是用户的问题，
	// 统计、申诉、退费口径都不同——混在一列里事后拆不开。
	StageOutput = "output"
)

// Modality 模态。
const (
	ModalityText  = "text"
	ModalityImage = "image" // 第二期
	// ModalityVideo 视频。判定本身仍是逐帧走图片模型（§12.1），单独记一个模态是为了
	// 让记录页能分清「用户传了张图」和「用户传了段视频、我们抽了三帧」——
	// 两者的覆盖率完全不同，混在一起看会高估视频这条路的可信度。
	ModalityVideo = "video"
)

// Verdict 单层审核的判定结果。
type Verdict struct {
	Action     Action
	Categories []string
	Score      float64 // Qwen3Guard-Gen 不提供分数，此字段对 L1 恒为 0（§4.1.1）
	Provider   string
	Detail     string // JSON，落库用；只含脱敏内容，不得带原文（§10）
	// Words L0 命中的关键词。只进 moderation_log 和管理端，
	// 绝不能回显给用户——那等于送一个免费的绕过探测器（§9.2.2）。
	Words []string
	// Reason 模型给出的归因理由，可空（只有部分 dialect 提供，见 textJudgement.Reason）。
	//
	// 与 Result.Reason 不是一回事，别弄混：这里是**模型的判定依据**，进 detail 列给
	// 运营复核用；Result.Reason 是**给用户看的拒绝文案**，只到类别不带细节（§9.2.2）。
	// 把这一份漏给用户就等于告诉对方「我们的模型是这样想的」，是个绕过教程。
	Reason string
	// Dialect 出这条判定的判定协议。L0（关键词）为空。
	// 落 detail 列，用于按模型分组统计准召——切换审核模型时唯一的归因依据。
	Dialect string
}

// Moderator 一层审核。第一期只有 L0（进程内关键词）。
type Moderator interface {
	Name() string
	// Dialect 这一层用的判定协议，进程内的层（L0）返回空串。
	//
	// 在接口上而不是只在 Verdict 里：runChain 在调用失败时会**合成**一条
	// ActionError 的 Verdict，那条记录同样需要能归因到具体模型——而 fail-open
	// 开着时，判定服务挂掉期间每个请求都会落一条这样的记录。
	Dialect() string
	ModerateText(ctx context.Context, normalized string) (*Verdict, error)
}

// Request 一次审核请求。字段既是审核输入，也是 moderation_log 的来源。
type Request struct {
	Texts []string // 待审文本（各平台字段不同，见 §7.A 的提取器）

	UserId    int
	TokenId   int
	ChannelId int
	Username  string
	Group     string
	ModelName string
	TaskId    string
	RequestId string

	// PriorityText 最新一轮用户输入。**L1 只审这一段，不再扫全文**（§6.3 二）——
	// 它是替换而不是追加，历史与 tool_result 模型完全看不到，那部分只由 L0 的全文
	// 关键词扫描兜底。空值时（任务提交等非对话链路）L1 退回扫全文。
	//
	// 这个区别对判断「关键词表够不够用」是关键的，见 l1_qwen3guard.go 里的完整说明。
	PriorityText string

	Stage    string // 零值按 prompt
	Modality string // 零值按 text
	// SyncEvidence 产物审核命中后会立即删除主 OBS 对象；取证上传必须先完成，
	// 否则 uploadEvidence 去下载原图时对象已经不在。只对少量拦截请求同步这条路，
	// 不能影响正常请求的延迟。
	SyncEvidence bool
}

// Result 审核的最终结果。
type Result struct {
	Action     Action
	Categories []string
	Provider   string
	// Reason 面向用户的中文原因，已按类别映射到可展示的措辞。
	// 只到类别，不含命中片段（§9.2.2）。
	Reason string
	// Blocked 是否应当拒绝。observe 模式下恒为 false，即使 Action 是 block。
	Blocked bool
}

// keywordActive L0 是否生效。
//
// 两个开关都要满足：
//   - KeywordEnabled 是本模块的开关；
//   - ShouldCheckPromptSensitive 是现网既有的「敏感词检查」总开关，运营早就在用它。
//     忽略它意味着一个已经关掉敏感词检查的站点，只要开了内容审核就会被重新拦，
//     那不是升级，是行为倒退。
func keywordActive(s *system_setting.ModerationSettings) bool {
	return s.KeywordEnabled && setting.ShouldCheckPromptSensitive()
}

// Active 报告当前配置下这次请求是否会真正进入审核链。
//
// 调用方据此决定要不要构造送审文本（CombineText 对大请求不便宜）。
// 必须由本包回答：调用方自己拼条件必然漏——上一版就是拿 legacy 的
// ShouldCheckPromptSensitive 当总闸，结果运营把 mode 调成 blocking 之后，
// 同步链路依然一条记录都不产生，而任务链路照跑，两条路悄悄给出不同结果。
func Active(group, modelName string, channelID ...int) bool {
	s := system_setting.GetModerationSettings()
	if s.ModelFilter.Match(modelName) &&
		s.ResolveInputTextMode(group, channelID...) != system_setting.ModerationModeOff {
		return true
	}
	return keywordActive(s) &&
		s.ResolveKeywordMode(group, channelID...) != system_setting.ModerationModeOff
}

// Moderate 审核入口。返回值永不为 nil。
//
// 调用位置必须在预扣费之前——这不是约定，是「审核拒绝不扣款」的结构性保证（§9.1）。
func Moderate(ctx context.Context, req *Request) *Result {
	pass := &Result{Action: ActionPass}
	if req == nil || len(req.Texts) == 0 {
		return pass
	}

	s := system_setting.GetModerationSettings()
	textMode := s.ResolveInputTextMode(req.Group, req.ChannelId)

	// 被 ModelFilter 排除的模型只跳过 L1 模型层，不能把整个 mode 改成 off：
	// 那样 observe 分组遇到范围外模型时，L0 会从「只记录」变成「拦截」。
	// 模型范围过滤与 L0 的关键词模式各自判断。
	modelMode := system_setting.ModerationModeOff
	if s.ModelFilter.Match(req.ModelName) && textMode != system_setting.ModerationModeOff {
		modelMode = textMode
	}
	keywordMode := system_setting.ModerationModeOff
	if keywordActive(s) {
		keywordMode = s.ResolveKeywordMode(req.Group, req.ChannelId)
	}
	if modelMode == system_setting.ModerationModeOff && keywordMode == system_setting.ModerationModeOff {
		return pass
	}

	joined := strings.Join(req.Texts, "\n")
	normalized := Normalize(joined)
	if normalized == "" {
		return pass
	}

	policy := s.ResolveInputTextPolicy(req.Group, req.ChannelId)

	// 优先段单独归一化：它是全文的一部分，但要作为独立的一段先判，
	// 所以不能靠从 normalized 里切子串（归一化会改变长度与内容，位置对不上）。
	outcome := runChain(ctx, normalized, modelMode, keywordMode, s, policy, Normalize(req.PriorityText))
	verdict := outcome.verdict
	if verdict == nil {
		return pass
	}

	result := &Result{
		Action:     verdict.Action,
		Categories: verdict.Categories,
		Provider:   verdict.Provider,
	}
	// 每层都可以是独立的 observe：只有产出这条 verdict 的那一层是 blocking，
	// 才算真拦。channel / 分组可以给 L0、L1、L2 配不同的模式。
	enforcing := outcome.mode == system_setting.ModerationModeBlocking
	result.Blocked = verdict.Action == ActionBlock && enforcing
	if result.Blocked {
		result.Reason = ReasonText(verdict.Categories)
	}
	detailMode := outcome.mode

	// 审核没能完成时的处置（§6.4、§15.8）。
	//
	// 原设计是 fail-close（拒绝），理由是拿短暂拒绝换「不漏审」这条合规底线。
	// 业务侧后来给了明确结论：GPUStack 升级、模型挂掉这类**我方运维事件**不该变成
	// 用户可见的全站拒绝——那条理由成立的前提是故障短暂，而计划内升级本身就要几分钟
	// 到几十分钟。于是改成可配置，默认放行（FailOpen）。
	//
	// 放行不等于静默：每一次都计数、都落库，运行态页面上看得见。**这不是「审核通过」，
	// 是「审核没做」**，两者在记录里必须分得开——所以 Action 仍然是 error 而不是 pass。
	//
	// 文本这条路放开时还有 L0 关键词层兜底（进程内，不受模型服务故障影响）；
	// 图片那条路没有任何兜底，见 media.go 里同一处的说明。
	//
	// 只在 blocking 下才谈得上拒绝：observe 期本来就不拒任何请求。
	if outcome.blockingError != nil {
		if s.FailOpen {
			RecordFailOpen()
		} else {
			verdict = outcome.blockingError
			detailMode = system_setting.ModerationModeBlocking
			result.Blocked = true
			result.Reason = "内容审核服务暂时不可用，请稍后重试"
			result.Action = verdict.Action
			result.Provider = verdict.Provider
			result.Categories = verdict.Categories
			// 计数供运行态展示：管理端要能分清「审核挂了在拒绝」和「用户都在违规」，
			// 这两件事在日志和记录页上长得一样（§6.5 四）。
			RecordFailClose()
		}
	}

	// 落库要原文和归一化两份，不能只给归一化那份：
	// Normalize 会转小写、折叠空白、把同形字映射成拉丁字母，喂给检测器正合适，
	// 但存进 ContentEnc 就成了「取证材料是被我们改写过的版本」。
	// 页面上那一列写的是「原文」，就得真是原文。
	// pass 抽样仍以「输入文本模型层是否开启」为准，保持旧的 mode=off 不样样
	// 落 pass 记录的口径；具体层模式写进 detail 供排查。
	recordLog(req, verdict, joined, normalized, modelMode, policy, result.Blocked, detailMode)
	return result
}

// runChain 按 L0→L3 顺序执行。
//
// 短路规则带模式条件（§6.1）：
//   - blocking 下任一层判 block 即短路，不再调用后续层——关键词表本来就是「确定要拦」
//     的名单，再花一次 GPU 调用复核既无意义又是纯粹的时延浪费。
//   - observe 下不短路，整条链跑完。否则关键词命中的那批内容永远拿不到 L1 判定，
//     而「关键词表误杀了多少」正是灰度期最该回答的问题，observe 就白做了。
type chainOutcome struct {
	verdict *Verdict
	// mode 是产出 verdict 的那一层的模式。
	mode system_setting.ModerationMode
	// blockingError 某层以 blocking 模式运行但审核异常。FailOpen=false 时它要把
	// 请求拒掉，即使更早的 observe 层已经产出了一条 block。
	blockingError *Verdict
}

type moderatorPlan struct {
	moderator Moderator
	mode      system_setting.ModerationMode
}

func runChain(
	ctx context.Context,
	normalized string,
	textMode system_setting.ModerationMode,
	keywordMode system_setting.ModerationMode,
	s *system_setting.ModerationSettings,
	policy *system_setting.ModerationPolicy,
	priority string,
) chainOutcome {
	var worst *Verdict
	var worstMode system_setting.ModerationMode
	var blockingError *Verdict

	for _, p := range activeModerators(textMode, keywordMode, s, policy, priority) {
		v, err := p.moderator.ModerateText(ctx, normalized)
		if err != nil {
			// 审核未能完成不是「通过」。判成 ActionError，由 Moderate 里的 fail-close
			// 收口（§6.4）——这里不直接拒绝，是因为 observe 期不该因审核故障拒请求。
			v = &Verdict{
				Action:   ActionError,
				Provider: p.moderator.Name(),
				Dialect:  p.moderator.Dialect(),
				Detail:   err.Error(),
			}
		}
		if v == nil {
			continue
		}
		if p.mode == system_setting.ModerationModeBlocking &&
			v.Action == ActionError && blockingError == nil {
			blockingError = v
		}
		if worst == nil || severity(v.Action) > severity(worst.Action) ||
			(severity(v.Action) == severity(worst.Action) &&
				p.mode == system_setting.ModerationModeBlocking &&
				worstMode != system_setting.ModerationModeBlocking) {
			worst = v
			worstMode = p.mode
		}
		if p.mode == system_setting.ModerationModeBlocking && v.Action == ActionBlock {
			// 真的拦下来后不需要 fail-close 收尾，前面层的一次 error 不能让结果变弱。
			return chainOutcome{verdict: v, mode: p.mode}
		}
	}
	return chainOutcome{verdict: worst, mode: worstMode, blockingError: blockingError}
}

// activeModerators 按配置装配生效的层。
//
// L1 与 L0 各自用自己的模式（同一个分组/渠道上可以一个 observe 一个 blocking）。
// 审 L1 的模型范围过滤在 Moderate / ModerateMedia 外面做，本函数只认已经算好的模式。
func activeModerators(
	textMode system_setting.ModerationMode,
	keywordMode system_setting.ModerationMode,
	s *system_setting.ModerationSettings,
	policy *system_setting.ModerationPolicy,
	priority string,
) []moderatorPlan {
	var chain []moderatorPlan
	if keywordMode != system_setting.ModerationModeOff {
		chain = append(chain, moderatorPlan{moderator: keywordModerator{}, mode: keywordMode})
	}
	if textMode != system_setting.ModerationModeOff && len(s.TextEndpoints()) > 0 {
		strictness := system_setting.StrictnessStandard
		if policy != nil && policy.Strictness != "" {
			strictness = policy.Strictness
		}
		chain = append(chain, moderatorPlan{moderator: textModerator{
			strictness: strictness,
			policy:     policy,
			priority:   priority,
			// dialect 由启用的文本节点决定（同模态下保证唯一，见
			// validateModerationEndpoints）。这是「换审核模型不用改代码」的落点。
			dialect: resolveTextDialect(s.TextDialect()),
		}, mode: textMode})
	}
	return chain
}

func severity(a Action) int {
	switch a {
	case ActionBlock:
		return 4
	case ActionError:
		return 3
	case ActionReview:
		return 2
	case ActionMask:
		return 1
	default:
		return 0
	}
}

// judgedPreview 取「模型实际判定的那段文本」的预览，与 Preview 一致时返回空。
//
// 只认 L1：L0 是全文扫描的 AC 自动机，它判的就是 Preview 那段；L2 判的是图片，
// 没有对应文本。写反了比不写更糟——运营会拿一段模型没看过的文字去复核。
func judgedPreview(req *Request, v *Verdict, raw string) string {
	if v == nil || v.Provider != "L1" {
		return ""
	}
	// **审核失败的记录不填这一列。** runChain 在 L1 调用出错时会合成一条
	// `{Action: ActionError, Provider: "L1"}`（连不上节点、全部节点被冻结、
	// 隔板满、总预算超时都算），那次调用**根本没发出去**，模型什么都没读到。
	// 填了就是在说「模型读了这段」，而这一列的全部价值就是让人据它复核。
	//
	// 这不是边角情况：fail-open 开着时，判定服务挂掉或升级期间**每一个请求**
	// 都会落一条 error 记录。
	if v.Action == ActionError {
		return ""
	}
	// **判据必须与 L1 完全一致**：L1 的闸门是 Normalize(PriorityText) != ""
	// （l1_qwen3guard.go 里 `if m.priority != ""` 才换 scanTarget）。
	// 用 TrimSpace 判断会在一种输入上说谎：最新一轮只由零宽字符组成时，
	// Normalize 会把它剥成空串、L1 实际扫的是全文，而 TrimSpace 不认零宽字符是空白，
	// 于是这一列会声称「模型判的是那段隐形字符」。写反比不写更糟。
	if Normalize(req.PriorityText) == "" {
		return ""
	}
	pt := strings.TrimSpace(req.PriorityText)
	if pt == raw {
		// 与全文同源，不重复存。
		return ""
	}
	return model.TruncatePreview(pt)
}

// recordLog 异步落一条审核记录。
//
// 这是 §1.0 那个盲区的补丁：在此之前关键词拦截不产生任何 DB 记录，
// 运营查「某用户说他发不出去」时一无所获。
func recordLog(
	req *Request,
	v *Verdict,
	raw string,
	normalized string,
	mode system_setting.ModerationMode,
	policy *system_setting.ModerationPolicy,
	enforced bool,
	detailModes ...system_setting.ModerationMode,
) {
	if v.Action == ActionPass {
		// mode=off 时 L0 仍然跑（关键词拦截是现网既有行为，不该被「审核默认关闭」带走），
		// 但既然没有任何灰度在观测，pass 抽样就只是噪音：从没开过审核的部署也会持续攒记录。
		// 真正的 L0 拦截照记不误——补 §1.0 那个盲区本来就与 mode 无关。
		if mode == system_setting.ModerationModeOff {
			return
		}
		if !model.ShouldSampleModerationPass() {
			return
		}
	}

	detailMode := mode
	if len(detailModes) > 0 {
		detailMode = detailModes[0]
	}
	model.RecordModerationLog(buildLogEntry(req, v, raw, normalized, mode, policy, enforced, detailMode))
}

// buildLogEntry 组装一条待落库的审核记录。
//
// 从 recordLog 里抽出来是为了让「某个字段有没有被填」可以被**行为测试**钉住。
// 上一版靠读源码 grep 那次调用，而 grep 与标识符拼写耦合：给 raw 改个名、
// 把 verdict 提取成变量、调整字段顺序，都会让 CI 红着说「这一列没接线」，
// 而实际上它接得好好的。
func buildLogEntry(
	req *Request,
	v *Verdict,
	raw string,
	normalized string,
	mode system_setting.ModerationMode,
	policy *system_setting.ModerationPolicy,
	enforced bool,
	detailModes ...system_setting.ModerationMode,
) *model.ModerationLog {
	detailMode := mode
	if len(detailModes) > 0 {
		detailMode = detailModes[0]
	}
	stage := req.Stage
	if stage == "" {
		stage = StagePrompt
	}
	modality := req.Modality
	if modality == "" {
		modality = ModalityText
	}
	policyName := ""
	if policy != nil {
		policyName = policy.Name
	}

	entry := &model.ModerationLog{
		UserId:     req.UserId,
		TokenId:    req.TokenId,
		ChannelId:  req.ChannelId,
		Username:   req.Username,
		Group:      req.Group,
		Policy:     policyName,
		TaskId:     req.TaskId,
		RequestId:  req.RequestId,
		ModelName:  req.ModelName,
		Source:     model.ModerationSourceSelf,
		Stage:      stage,
		Modality:   modality,
		Action:     string(v.Action),
		Enforced:   enforced,
		Categories: strings.Join(v.Categories, ","),
		Words:      truncateWords(v.Words),
		Score:      v.Score,
		Provider:   v.Provider,
		Detail:     buildDetail(v, detailMode),
		// 模型实际读到的那段。只在 L1 出判定、且它判的不是全文时才有值——
		// L1 只审最新一轮用户输入，而 Preview 是全量拼接文本的开头，两者可以
		// 完全不重叠。不存这一份，复核时看到的文字里可能一个字都不是模型判的。
		JudgedPreview: judgedPreview(req, v, raw),
	}
	// 必须在 Action 与 Enforced 都已赋值之后调用：
	// 全文留存看的是「真拦下来了吗」，不是「判成 block 了吗」（§10.1）。
	entry.SetModerationContent(raw, normalized)
	return entry
}
