package model

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/dto"
	commonRelay "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/service/mediastore"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"gorm.io/gorm"
)

type TaskStatus string

func (t TaskStatus) ToVideoStatus() string {
	var status string
	switch t {
	case TaskStatusQueued, TaskStatusSubmitted:
		status = dto.VideoStatusQueued
	case TaskStatusInProgress:
		status = dto.VideoStatusInProgress
	case TaskStatusSuccess:
		status = dto.VideoStatusCompleted
	case TaskStatusFailure:
		status = dto.VideoStatusFailed
	default:
		status = dto.VideoStatusUnknown // Default fallback
	}
	return status
}

const (
	TaskStatusNotStart   TaskStatus = "NOT_START"
	TaskStatusSubmitted             = "SUBMITTED"
	TaskStatusQueued                = "QUEUED"
	TaskStatusInProgress            = "IN_PROGRESS"
	TaskStatusFailure               = "FAILURE"
	TaskStatusSuccess               = "SUCCESS"
	TaskStatusUnknown               = "UNKNOWN"
)

type Task struct {
	ID        int64                 `json:"id" gorm:"primary_key;AUTO_INCREMENT"`
	CreatedAt int64                 `json:"created_at" gorm:"index"`
	UpdatedAt int64                 `json:"updated_at"`
	TaskID    string                `json:"task_id" gorm:"type:varchar(191);index"` // 第三方id，不一定有/ song id\ Task id
	Platform  constant.TaskPlatform `json:"platform" gorm:"type:varchar(30);index"` // 平台
	UserId    int                   `json:"user_id" gorm:"index"`
	Group     string                `json:"group" gorm:"type:varchar(50)"` // 修正计费用
	ChannelId int                   `json:"channel_id" gorm:"index"`
	// TokenId 由 BeforeSave 钩子从 PrivateData.TokenId 镜像而来，作为真列用于企业子账户「仅看绑定 key 的任务」过滤（设计 §4.5）。
	TokenId int `json:"token_id" gorm:"index;column:token_id"`
	// APIProtocol 同样由 BeforeSave 从 Properties 镜像而来（手法与上面的 TokenId 一致）：
	// 记录这条任务是经哪套对外协议提交的，空值表示本仓原生 / OpenAI 兼容那条路。
	//
	// 为什么必须是真列：MiniMax v2 的列表接口要按「是否经该协议提交」过滤并给出精确的
	// total 与分页，而这个标记本身存在 Properties 这个 JSON 列里，三种数据库的 JSON
	// 查询语法互不兼容（PostgreSQL 的 json 列连 LIKE 都不支持）。没有真列就只能
	// 「取最近 N 行回来在 Go 里筛」，而那个 N 会被该用户的**全部**任务（体验区 / Suno /
	// MJ …）消耗掉——混用账号下 v2 任务全部落在窗口之外时，列表会静默返回空。
	APIProtocol string     `json:"api_protocol,omitempty" gorm:"type:varchar(20);index;column:api_protocol"`
	Quota       int        `json:"quota"`
	Action      string     `json:"action" gorm:"type:varchar(40);index"` // 任务类型, song, lyrics, description-mode
	Status      TaskStatus `json:"status" gorm:"type:varchar(20);index"` // 任务状态
	FailReason  string     `json:"fail_reason"`
	SubmitTime  int64      `json:"submit_time" gorm:"index"`
	StartTime   int64      `json:"start_time" gorm:"index"`
	FinishTime  int64      `json:"finish_time" gorm:"index"`
	Progress    string     `json:"progress" gorm:"type:varchar(20);index"`
	Properties  Properties `json:"properties" gorm:"type:json"`
	Username    string     `json:"username,omitempty" gorm:"-"`
	// 禁止返回给用户，内部可能包含key等隐私信息
	PrivateData TaskPrivateData `json:"-" gorm:"column:private_data;type:json"`
	Data        json.RawMessage `json:"data" gorm:"type:json"`

	// PipelineClaimStage 已经**抢下**的后置段序号（0 = 未抢）。
	//
	// 流水线推进的互斥必须落在库上：读 Stage → 提交子任务 → 回写 Stage2TaskID 这三步
	// 之间有一个窗口，两个推进者（同进程的两条路径、或换主瞬间的两个 master）同时进来
	// 就会**重复提交、重复计费**。JSON 列没法跨库做比较，所以单开一个整型列，用
	// `WHERE pipeline_claim_stage < ?` 这种条件更新做比较并交换（见 ClaimPipelineStage）。
	PipelineClaimStage int `json:"-" gorm:"column:pipeline_claim_stage;not null;default:0"`
}

// ClaimPipelineStage 抢下"提交第 stage 段"的权利。返回 true 表示这一轮由调用方提交。
//
// 单条 SQL 的比较并交换（CAS），跨进程同样成立：`pipeline_claim_stage < stage`
// 只会让一个更新匹配到行。抢不到就说明别人已经在提交了 —— 调用方必须**直接返回**，
// 不能"再试一次"，重试正是重复计费本身。
//
// 抢到之后即使提交失败也不回滚：那一段的商业结论是"按已有成品交付"（见
// service.advancePlaygroundStage），下一轮本来就不该再试。
func ClaimPipelineStage(taskID int64, stage int) (bool, error) {
	if taskID <= 0 || stage <= 0 {
		return false, nil
	}
	res := DB.Model(&Task{}).
		Where("id = ? AND pipeline_claim_stage < ?", taskID, stage).
		Update("pipeline_claim_stage", stage)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}

// BeforeSave 把 PrivateData.TokenId 镜像到真列 token_id，覆盖 Insert/Update/UpdateWithStatus 三条写路径。
// token_id 仅在任务创建时（controller/relay.go）写入 PrivateData，后续轮询的 Update 携带的 PrivateData 不变，镜像幂等。
func (t *Task) BeforeSave(tx *gorm.DB) error {
	// 仅在 PrivateData.TokenId 有值时镜像；为空时不动 token_id，避免「部分结构体 + Select("*") 存盘」
	// 误把已有的非零 token_id 清零（评审护栏，现实路径都会加载完整 task，此处兜底未来新增写路径）。
	if t.PrivateData.TokenId != 0 {
		t.TokenId = t.PrivateData.TokenId
	}
	// api_protocol 同理：只在 Properties 里确实带了协议快照时才动它，没有快照就不碰。
	//
	// 软删是三态里最容易写错的一态：**必须在这里把列清空**。只在删除处清列是不够的——
	// 快照还在 Properties 里，下一次落盘会被这个钩子照着 `!= nil` 重新写回去，
	// 任务就从 v2 列表里「复活」了。
	if t.Properties.MiniMaxV2 != nil {
		if t.Properties.MiniMaxV2.Deleted {
			t.APIProtocol = ""
		} else {
			t.APIProtocol = TaskAPIProtocolMiniMaxV2
		}
	}
	// 火山方舟 v3 兼容层同理（软删也必须在这里清列，否则下一次落盘会被照着 `!= nil`
	// 重新写回去，任务从方舟列表里「复活」）。
	if t.Properties.ArkV3 != nil {
		if t.Properties.ArkV3.Deleted {
			t.APIProtocol = ""
		} else {
			t.APIProtocol = TaskAPIProtocolArkV3
		}
	}
	return nil
}

// TaskAPIProtocolMiniMaxV2 是 api_protocol 列在「经 MiniMax v2 官方协议提交」时的取值。
// 定义在 model 包是为了让 BeforeSave 用得上——relay/minimaxv2 依赖 model，反向依赖不成立。
const TaskAPIProtocolMiniMaxV2 = "minimax_v2"

// TaskAPIProtocolArkV3 是 api_protocol 列在「经火山方舟 v3 官方协议提交」时的取值
// （/api/v3/contents/generations/tasks）。与 MiniMaxV2 完全同构，理由见上。
const TaskAPIProtocolArkV3 = "ark_v3"

// TaskAPIProtocolImage 标记「经异步图片协议提交」的任务
// （docs/image-async-task-design.md §7）。图片与视频共用同一个 platform（渠道类型
// 数字），任务列表要区分二者只能靠这个带索引的真列。
//
// 与 MiniMaxV2 不同，它不经 BeforeSave 从 Properties 镜像：那套镜像是为了让软删能
// 清空列（v2 的删除是协议侧软删），图片没有这个需求，提交时直接写列即可。
const TaskAPIProtocolImage = "image"

func (t *Task) SetData(data any) {
	b, _ := common.Marshal(data)
	t.Data = json.RawMessage(b)
}

func (t *Task) GetData(v any) error {
	return common.Unmarshal(t.Data, &v)
}

type Properties struct {
	Input string `json:"input"`
	// Prompt 是任务提交时解析出的提示词，日志详情用来回查「这张图 / 这段视频是用
	// 什么提示词生成的」。聚合模型会先把请求里的 prompt 改写成增强后的版本，所以
	// 这里存的是实际下发给生成段的那份；用户原文在 PrivateData.Aggregate 里。
	// 旧任务没有这个字段，反序列化为空。
	Prompt            string `json:"prompt,omitempty"`
	UpstreamModelName string `json:"upstream_model_name,omitempty"`
	OriginModelName   string `json:"origin_model_name,omitempty"`
	// MiniMaxV2 是 MiniMax v2 官方协议兼容层的提交快照，仅经 /v2/video_generation 提交的
	// 任务写入（其存在本身就是「这是一个 v2 任务」的判据，列表接口据此筛选）。
	// Properties 是 gorm:"type:json" 列，加字段无需迁移，老行反序列化成零值。
	MiniMaxV2 *MiniMaxV2Properties `json:"minimax_v2,omitempty"`
	// ArkV3 是火山方舟 v3 协议兼容层的提交快照，仅经 /api/v3/contents/generations/tasks
	// 提交的任务写入（其存在本身就是「这是一个方舟任务」的判据）。
	ArkV3 *ArkV3Properties `json:"ark_v3,omitempty"`
	// RequestPath 提交时的请求路径（如 /pg/images/generations）。
	//
	// 延迟记账的任务提交时不写消费日志，结算那条在轮询期生成、没有 gin context，
	// 冻结在这里才让最终日志仍能显示「请求路径」——否则同一单的日志比同步请求
	// 少一列，排障时看不出它是从哪个入口进来的。
	RequestPath string `json:"request_path,omitempty"`
	// SyncMode 标记这条记录来自同步端点（出生即终态，不经轮询）。
	// 只为排查留档，不参与任何筛选、也不在任务日志里展示——对用户来说
	// 「我调 API 出了图，日志里有一条已完成的图片任务」，走同步还是异步是网关内部的事。
	SyncMode bool `json:"sync_mode,omitempty"`
	// Continuation 是续写(video-extension)的预处理快照：源片多长、生成段请求多少秒、
	// 客户要的最终总时长。交付物是"源片 + 生成段"拼起来的整段，所以这三个数缺一不可
	// —— 回显要它、对账要它、排障("为什么只出了一半")也要它。
	Continuation *ContinuationProperties `json:"continuation,omitempty"`
	// H3 是 MiniMax H3 的时长快照。H3 的交付帧数按 17n+5 栅格向上吸附（请求 1 s
	// 实际出 1.625 s），所以"客户付的时长"与"产物的时长"不是一个数，两者都要留档：
	// 响应用它回显真实交付时长，对账用它解释"为什么账单比请求多/少"。
	//
	// 放 Properties（json 列，加字段无迁移）：只在 H3 引擎族的任务上写，其它任务是 nil。
	H3 *H3Properties `json:"h3,omitempty"`
	// QueueAhead / EstimatedStartSeconds 排队回显，与上面几个「提交时冻结」的字段不同，
	// 它们每轮轮询都会被覆盖：还要等几次生成、大约多少秒。任务进终态时由轮询侧清空。
	//
	// 放 Properties 而不是新开列：这是易失展示数据，重启后无需保留，而 Properties 是
	// json 列，加字段不需要迁移、老行反序列化成 nil。
	// 指针类型区分 0（下一个就是我）与 nil（说不准），见 gpustackplus.statusResponse。
	QueueAhead            *int `json:"queue_ahead,omitempty"`
	EstimatedStartSeconds *int `json:"estimated_start_seconds,omitempty"`
}

// ContinuationProperties 续写(源片 + 生成段拼接)的快照。
type ContinuationProperties struct {
	// SourceRef 客户端给的源片引用(task:<id> / URL / data:)，排障时对得上"他到底传了什么"。
	SourceRef string `json:"source_ref,omitempty"`
	// SourceSeconds 源片时长(ffprobe 实测，非客户端声称)。
	SourceSeconds float64 `json:"source_seconds,omitempty"`
	// GenerateSeconds 生成段请求秒数 = ceil(总时长) − ceil(源时长)。
	GenerateSeconds int `json:"generate_seconds,omitempty"`
	// TotalSeconds 客户要的最终总时长(官方 duration 语义)。
	TotalSeconds int `json:"total_seconds,omitempty"`
	// FirstFrameBytes 首帧 data URI 的字节数，只用于排障(不回显内容)。
	FirstFrameBytes int `json:"first_frame_bytes,omitempty"`
	// ConcatDone 生成段是否已经拼回源片、作为整段交付。
	// 轮询重试会重复进入拼接分支，靠它(last)与产物文件(兜底)双重幂等。
	ConcatDone bool `json:"concat_done,omitempty"`
	// MergedPath 拼接产物在共享存储上的路径(排障用；对外只给签名 URL)。
	MergedPath string `json:"merged_path,omitempty"`
	// ConcatError 拼接失败的原因。失败**不判任务失败**：生成段已经烧了 GPU，
	// 降级交付生成段，把原因记在这里 —— 客户端能从 metadata.continuation 看到。
	ConcatError string `json:"concat_error,omitempty"`
}

// H3Properties MiniMax H3 的时长快照（见 Properties.H3 的说明）。
type H3Properties struct {
	// RequestedSeconds 客户请求的秒数（整数）。空/0 = 他没指定，走引擎默认档。
	RequestedSeconds int `json:"requested_seconds,omitempty"`
	// DeliveredSeconds 按 17n+5 栅格吸附后的真实交付秒数（如 1 s → 1.625）。
	DeliveredSeconds float64 `json:"delivered_seconds,omitempty"`
	// Frames 对齐后的帧数，排障时与引擎侧的数字对得上。
	Frames int `json:"frames,omitempty"`
}

// MiniMaxV2Properties 冻结 v2 查询接口要回显的请求维度与用量。
//
// 必须在提交时冻结：查询发生在几百秒后的轮询之后，那时请求体早已不在，Task.Data 里
// 存的是**上游提交响应**（task_id/status），不含分辨率、比例、时长。
//
// Duration 一个字段同时服务两处：task.duration 的回显，以及 usage.output_seconds
// （两者对我们恒等——官方把 17n+5 帧对齐藏起来，回填的就是请求值）。
// usage.input_seconds 不落盘：它只有 0 与「未知」两种取值，由 InputVideoCount 推出。
type MiniMaxV2Properties struct {
	Resolution      string `json:"resolution,omitempty"`
	Ratio           string `json:"ratio,omitempty"`
	Duration        int    `json:"duration,omitempty"`
	InputImageCount int    `json:"input_image_count,omitempty"`
	InputVideoCount int    `json:"input_video_count,omitempty"`
	// Deleted 是 v2 协议侧的软删标记：任务从 v2 的查询与列表里消失（与官方 DELETE 的
	// 可观测行为一致），但**行本身保留**。
	//
	// 不能硬删：同一行还背着六个与 v2 协议无关的功能——`/v1/videos/{id}/content`
	// （我们自己发出去的 content.url）、任务下载、分享链接的公开解析、remix 的原任务、
	// 以及 `task:<task_id>` 产物引用展开。删行等于替用户把这些一并掐断，而官方那边
	// 「删记录」只是从他们的任务列表里移除，两者的爆炸半径完全不是一回事。
	Deleted bool `json:"deleted,omitempty"`
}

// ArkV3Properties 冻结火山方舟 v3 查询接口要回显的请求参数。
//
// 冻结是必需的：调用方提交完立刻查询是常规用法，而那一刻任务还没被轮询过，Task.Data
// 里只有上游的提交响应（一个 id），分辨率、比例、时长一个都没有。轮询跑起来后，
// **上游回执里的实际值优先于这里的请求值**（比如 ratio=adaptive 时实际出的比例、
// duration=-1 时模型自选的秒数），见 arkv3.BuildTask。
//
// 指针字段区分「没传」与「显式传了 0 / false」：官方 generate_audio 默认 true、
// watermark 默认 false，回显一个我们自己编的默认值会与实际产物不符。
type ArkV3Properties struct {
	Resolution            string   `json:"resolution,omitempty"`
	Ratio                 string   `json:"ratio,omitempty"`
	Duration              int      `json:"duration,omitempty"`
	Frames                int      `json:"frames,omitempty"`
	Seed                  *int     `json:"seed,omitempty"`
	GenerateAudio         *bool    `json:"generate_audio,omitempty"`
	Draft                 *bool    `json:"draft,omitempty"`
	Tools                 []string `json:"tools,omitempty"` // 只存 tool 的 type
	SafetyIdentifier      string   `json:"safety_identifier,omitempty"`
	Priority              *int     `json:"priority,omitempty"`
	ServiceTier           string   `json:"service_tier,omitempty"`
	ExecutionExpiresAfter int      `json:"execution_expires_after,omitempty"`
	OmniReferenceTaskType string   `json:"omni_reference_task_type,omitempty"`
	OutputFormat          string   `json:"output_format,omitempty"`
	// Deleted 是方舟协议侧的软删标记，语义与 MiniMaxV2Properties.Deleted 完全一致
	// （任务从本协议的查询与列表里消失，但行保留 —— 同一行还背着产物代理、下载、
	// 分享链接等与本协议无关的功能）。
	Deleted bool `json:"deleted,omitempty"`
}

func (m *Properties) Scan(val interface{}) error {
	bytesValue, _ := val.([]byte)
	if len(bytesValue) == 0 {
		*m = Properties{}
		return nil
	}
	return common.Unmarshal(bytesValue, m)
}

func (m Properties) Value() (driver.Value, error) {
	if m == (Properties{}) {
		return nil, nil
	}
	return common.Marshal(m)
}

type TaskPrivateData struct {
	Key            string `json:"key,omitempty"`
	UpstreamTaskID string `json:"upstream_task_id,omitempty"` // 上游真实 task ID
	ResultURL      string `json:"result_url,omitempty"`       // 任务成功后的结果 URL（视频地址等）
	// PipelineLabels 聚合流水线两段的日志标签(aggregate_model / pipeline_stage / aggregate_task_id)。
	// 提交日志在任务落库之前写,结算与退款日志在之后写,所以标签存进私有数据随任务走。
	// 只用于使用日志的展示归类,不参与任何金额计算。
	PipelineLabels map[string]string `json:"pipeline_labels,omitempty"`
	// ScoreABC 音乐引擎随成品写出的 ABC 乐谱（YuE2 的 <stem>.abc 旁挂），对外经
	// metadata.score_abc 原样返回，调用方改完作为 metadata.abc 交回即可重渲染。
	// 只存文本（实测 0.5~2.5 KB，读取封顶 64 KiB），不落 OBS：它要被编辑后回传，
	// 内联比再签一个下载地址省一跳。见 service/music_score.go。
	ScoreABC string `json:"score_abc,omitempty"`
	// 计费上下文：用于异步退款/差额结算（轮询阶段读取）
	BillingSource  string `json:"billing_source,omitempty"`  // "wallet" / "subscription" / "points_wallet"
	SubscriptionId int    `json:"subscription_id,omitempty"` // 订阅 ID，用于订阅退款
	PointsConsumed int    `json:"points_consumed,omitempty"` // 混扣任务提交结算时的积分抵扣量(quota unit)，轮询期退款/重算按原路调整
	CreditConsumed int    `json:"credit_consumed,omitempty"` // 提交结算时由授信承担的量(quota unit)，轮询期退款须原路冲销欠款
	// ArkVideoWebSearchCount 是结算时从方舟视频回执里看到的联网搜索次数。
	// 只在成功任务上有值，供 taskBillingOther 写日志；单价冻结在 BillingContext。
	ArkVideoWebSearchCount int `json:"ark_video_web_search_count,omitempty"`
	// 套餐权益任务的资金拆分。不记的话轮询期退款会落到钱包分支——退还一笔
	// 从未从钱包扣过的钱（凭空送真钱），而消耗掉的算力点批次纹丝不动。
	// 与上面积分、授信那两条是完全同构的套利通道。
	EntitlementCounterId int                 `json:"entitlement_counter_id,omitempty"` // 次数计数器，失败全额退款时归还 1 次
	EntitlementSpent     []ComputePointSpend `json:"entitlement_spent,omitempty"`      // 算力点在各批次上的拆分，退款须原路退回
	// EntitlementDiscount 权益的消耗折扣系数。必须持久化而不是用
	// totalSpent/billed 反推：totalSpent = ceil(billed × discount)，billed 小的时候
	// 这一次 ceil 会把比值整个抬高（billed=1、discount=0.5 时反推出 1.0 而非 0.5），
	// 再乘上 delta 就是成倍的多扣/多退。
	EntitlementDiscount float64 `json:"entitlement_discount,omitempty"`
	TokenId             int     `json:"token_id,omitempty"` // 令牌 ID，用于令牌额度退款
	// TokenName 提交时的令牌名，供异步结算写日志用。**不能靠 TokenId 回查 tokens 表**：
	// 体验区（/pg）用的是 playgroundSetupContext 造的内存临时令牌，从未入库、Id 恒为 0，
	// 回查必然落空，日志「令牌」列就空着。真实令牌也可能在任务完成前被删掉。
	TokenName string `json:"token_name,omitempty"`
	// ClientIp 提交任务时的客户端 IP，供异步结算 / 退款日志使用（轮询阶段没有请求上下文）。
	// PrivateData 是 json:"-"，不会出现在任何对外响应里。
	ClientIp string `json:"client_ip,omitempty"`
	// ClientUserAgent 同 ClientIp：提交时客户端的 User-Agent。
	ClientUserAgent string `json:"client_user_agent,omitempty"`
	// RequestParams 管理员使用日志需要的请求参数快照（如异步图片的尺寸/像素）。
	// 与 ClientIp 同理：提交后请求体不再保留，而延迟记账的终值日志发生在轮询期；
	// 只用于 admin_info.request_params 展示，不参与计费。
	RequestParams  map[string]interface{} `json:"request_params,omitempty"`
	BillingContext *TaskBillingContext    `json:"billing_context,omitempty"` // 计费参数快照（用于轮询阶段重新计算）
	// BilledUsage 异步图片任务结算时落下的引擎实测用量快照。对外查询端点
	// （GET /v1/images/generations/{id}）要回真实 usage；结算发生在轮询期，
	// 那时回执早已不在，只能随任务存。旧任务没有这项，回显退化为占位值。
	BilledUsage *TaskBilledUsage `json:"billed_usage,omitempty"`
	// PersistRetryCount 上游已完成但成品落 OBS 失败的重试次数（轮询阶段递增，
	// 超限才判失败退款，避免瞬时 OBS 抖动丢弃已渲染成品）。见 task_polling.go。
	PersistRetryCount int `json:"persist_retry_count,omitempty"`
	// ModerationDeferCount 本轮轮询预算不足导致产物审核延期的累计轮数；
	// 与 PersistRetryCount 分开计数，超限后失败退款，避免一直被推迟。
	ModerationDeferCount int `json:"moderation_defer_count,omitempty"`
	// Cancelled 标记该任务是被用户主动取消的（异步图片的 DELETE 端点，见
	// docs/image-async-task-design.md §5.5）。任务表本身没有 CANCELLED 状态——
	// 加第八态要动状态机、ToOpenAIVideo 映射和前端所有状态展示，收益不抵改动面。
	// 取消复用 FAILURE 终态，靠这个布尔在响应层渲染成 "cancelled"。
	//
	// 用布尔而不是比对 FailReason 文案：文案会因 i18n / 措辞调整而变，
	// 比对字符串的判据会在某次无关改动后静默失效。
	Cancelled bool `json:"cancelled,omitempty"`

	// Aggregate 聚合(编排)模型的流水线状态与过程记录。非聚合任务为 nil。
	Aggregate *TaskAggregateInfo `json:"aggregate,omitempty"`
}

// TaskAggregateInfo 一次聚合模型调用的流水线状态,随任务持久化。
//
// 它落在 TaskPrivateData(`json:"-"`)里,**不会出现在任何对外响应中** —— 这正是要的:
// 增强后的提示词、内部各段的模型名都属于内部编排,不该暴露给集成方。但客户报
// "生成的东西跟我写的不一样"时,这份记录是唯一能解释清楚的证据,所以必须留。
type TaskAggregateInfo struct {
	// PublicModel 客户实际调用的聚合模型名。任务本身记的是展开后的生成段模型
	// (计费与日志都按它走),只有这里留着对外那个名字,用于响应回显与排障。
	PublicModel string `json:"public_model,omitempty"`

	// Stage 流水线进度:1=生成段进行中,2=超分段进行中。0 表示没有后续段。
	Stage int `json:"stage,omitempty"`

	// UpscaleModel/UpscaleTarget 超分段配置。为空表示这条流水线不含超分。
	UpscaleModel  string `json:"upscale_model,omitempty"`
	UpscaleTarget string `json:"upscale_target,omitempty"`
	// UpscaleDelivered 超分段计费与日志采用的档位(见 common.AggregateUpscale.DeliveredSize)。
	// 空 = 回落到 UpscaleTarget。
	UpscaleDelivered string `json:"upscale_delivered,omitempty"`
	// UpscaleSRRatio 超分段下发的倍率(见 common.AggregateUpscale.SRRatio)。nil = 4.0。
	// 超分段是轮询时才提交的,那时手上只有任务里存的这份,所以必须随任务落库。
	UpscaleSRRatio *float64 `json:"upscale_sr_ratio,omitempty"`

	// Stage2TaskID 超分子任务的**本站**任务 id。父任务靠它去查第二段的进度。
	//
	// 父任务**不接管**第二段的上游轮询身份 —— 那条路走不通:轮询按上游 task id 建索引
	// (taskM[upstreamID]),父任务一旦换上子任务的上游 id,两条记录就在同一个 key 上撞车,
	// 而未完成任务按 id 升序遍历、后来者覆盖先前者,id 更大的子任务必然胜出,父任务
	// 于是永远不被轮询,一直卡到超时被判失败并退款。所以父任务保留自己的上游身份,
	// 改为**等待**子任务:见 service 侧的 syncAggregatePipelineParents。
	Stage2TaskID string `json:"stage2_task_id,omitempty"`

	// Stage1NFSPath 生成段产物在共享 NFS 上的路径。超分段失败时用它降级交付 ——
	// 生成段已经真实烧掉 GPU 并计费,不能因为第二段失败就把成品也丢了。
	Stage1NFSPath string `json:"stage1_nfs_path,omitempty"`

	// Source 这条流水线是谁的：
	//   "aggregate" —— 聚合模型（客户调的是聚合名，两段都以客户令牌自调用、各自计费）；
	//   "playground" —— 体验区（后置段由服务端用内部令牌提交，见 service/pipeline_token.go）。
	//
	// 必须区分：两者的**结算口径不同**（聚合父任务只结生成段，体验区同样只结生成段，
	// 但子段的身份来源不同），而且排障时"这条是哪条链路"是第一手信息。
	Source string `json:"source,omitempty"`

	// PostStages 体验区那条链路声明的后置段（sr → v2a）。聚合链路用 Upscale* 那组
	// 字段描述唯一的一段超分，这里为空。
	PostStages []common.PostStage `json:"post_stages,omitempty"`

	// Stage1ResultURL 生成段成品落盘到 OBS 之后的占位符(obs://…),推进到超分段成功时写入。
	//
	// 只服务于日志里「生成段」那一行:它的进度视为完成,下载取这里。对外 API 的整体任务
	// 不读它 —— 整体成片仍是超分后的 ResultURL。为空 = 没能落盘,或没过内容审核,
	// 那一行就不提供下载。
	Stage1ResultURL string `json:"stage1_result_url,omitempty"`

	// —— 生成段回执里的计费依据 ——
	//
	// 父任务代表的是**生成段**,它的价钱必须按生成段的实际用量算。但流水线推进后,
	// 任务最终到达成功态时手上只剩**超分段**的回执 —— 拿它算价会把生成段按超分后的
	// 分辨率计费(2K 档被付两遍)。而完全不算又更糟:预扣只是个粗略锚点
	// (relay/video_billing.go 明说"结算是差额的,预扣准不准不影响最终金额"),
	// 视频计费矩阵的单价**只在结算侧**才会被查出来(RecalculateTaskQuotaByVideoMatrix),
	// 跳过等于按不含分辨率/时长维度的 ModelRatio 收费。
	//
	// 所以在推进的那一刻把生成段回执的计费依据留下来,结算时用它们。
	Stage1AdaptorQuota   int            `json:"stage1_adaptor_quota,omitempty"`
	Stage1BillableTokens int            `json:"stage1_billable_tokens,omitempty"`
	Stage1TotalTokens    int            `json:"stage1_total_tokens,omitempty"`
	Stage1Resolution     string         `json:"stage1_resolution,omitempty"`
	Stage1VideoToolUsage map[string]int `json:"stage1_video_tool_usage,omitempty"`

	// CallerKey 客户本次请求的令牌,供后台提交超分段时以同一身份自调用 ——
	// 计费/限流/日志因此与客户自己调一次超分完全一致(分段计费)。
	//
	// 明文存储的权衡:与同结构里已有的 Key(渠道上游 key)同性质,且 TaskPrivateData
	// 整体不外泄。换来的是超分段不必手写一份算价与路由逻辑(那份必然与主链路漂移)。
	CallerKey string `json:"caller_key,omitempty"`

	// 增强段的过程记录。EnhancedPrompt 不回传客户,只用于排障对照。
	EnhanceModel    string `json:"enhance_model,omitempty"`
	OriginalPrompt  string `json:"original_prompt,omitempty"`
	EnhancedPrompt  string `json:"enhanced_prompt,omitempty"`
	EnhanceDegraded bool   `json:"enhance_degraded,omitempty"`
	EnhanceReason   string `json:"enhance_reason,omitempty"`
	// EnhanceMode 实际走的模式。配的是 singlecall 而这里是 text,说明
	// 编译失败、回落了 —— 光看 EnhancedPrompt 看不出这一点。
	EnhanceMode string `json:"enhance_mode,omitempty"`
	// ContentPlan singlecall 产出的生产记录。客户说"生成的跟我写的不一样"
	// 时,这份记录能指出模型当时把哪些内容当成了 must_keep。
	ContentPlan string `json:"content_plan,omitempty"`
	// EnhanceUncertainties 模型自己标出的未决点。**不是错误**。
	EnhanceUncertainties []string `json:"enhance_uncertainties,omitempty"`
	// CompilerRevision 编译器提示词的版本。同步上游新版后,对比两条任务
	// 的产出要靠它区分 —— 否则只能按提交时间猜。
	CompilerRevision string `json:"compiler_revision,omitempty"`
	// EnhanceFallbackReason singlecall / ir 失败并**回落 text** 的原因。
	//
	// **和 EnhanceReason 不是一回事**:那个只在整个增强都失败、用回原始
	// 提示词时才有值。这里记的是"高级模式没跑成、退到了文本改写",而它
	// 此前只进日志不进库 —— 于是 enhance_mode 显示 text 时说不出为什么,
	// 排查只能去翻 docker logs。线上第一次验证就栽在这上面。
	EnhanceFallbackReason string `json:"enhance_fallback_reason,omitempty"`
	// EnhanceFellBack 这次**确实回落**了(不等于增强失败)。
	//
	// 为什么要单独一个布尔量:enhance_degraded 的语义是"用的是原始提示词",
	// 而回落 text 时改写其实成功了、prompt 也写回了 —— 于是线上出现
	// "enhance_mode=text + enhance_fallback_reason 有值 + enhance_degraded=false"
	// 这种自相矛盾的记录,统计"配置的档位达成率"时没法用。
	EnhanceFellBack bool `json:"enhance_fell_back,omitempty"`
	// EnhanceSkipped 配置里把增强段关掉了(enabled:false 或整块不存在)。
	//
	// 与 EnhanceFellBack / EnhanceDegraded 三者分工:
	//   EnhanceSkipped  配置就不要这一段(原始输入直接进生成段);
	//   EnhanceFellBack 要了但没跑成、退到了文本改写;
	//   EnhanceDegraded 彻底没用上,生成段收到的是客户原文。
	EnhanceSkipped bool `json:"enhance_skipped,omitempty"`
	// EnhanceSource 这次「增强与否」是谁定的:client 或 config。
	EnhanceSource string `json:"enhance_source,omitempty"`
}

// HasUpscale 该流水线是否还有一段超分要跑。
func (a *TaskAggregateInfo) HasUpscale() bool {
	return a != nil && a.UpscaleModel != ""
}

// AdvancedPastStage1 这条流水线是否已推进到后置段(之后的任何终态都算)。
//
// 推进之后日志里的这一行代表生成段:进度视为完成,下载取 Stage1ResultURL。
// 对外 API 的整体视图不看这个判断,见 controller 侧的日志投影。
//
// 判据从「Stage == 2」放宽成「Stage >= 2」：体验区的链最多有 sr、v2a 两段，
// 第三段（Stage=3）时这一行同样代表生成段，卡死在 ==2 会让日志与下载在配音期间
// 突然"回到"生成段还没完成的样子。
func (a *TaskAggregateInfo) AdvancedPastStage1() bool {
	return a != nil && a.Stage >= 2 && a.Stage2TaskID != ""
}

// IsPlaygroundPipeline 这条流水线来自体验区（后置段由服务端用内部令牌提交）。
func (a *TaskAggregateInfo) IsPlaygroundPipeline() bool {
	return a != nil && a.Source == TaskPipelineSourcePlayground
}

// NextPostStage 取**当前该跑的**那一后置段：Stage=1 时取第 1 段，Stage=2 时取第 2 段。
// 返回 false 表示已经跑完（或这条流水线没有声明后置段）。
func (a *TaskAggregateInfo) NextPostStage() (common.PostStage, bool) {
	if a == nil || len(a.PostStages) == 0 {
		return common.PostStage{}, false
	}
	idx := a.Stage - 1
	if idx < 0 || idx >= len(a.PostStages) {
		return common.PostStage{}, false
	}
	return a.PostStages[idx], true
}

// HasMorePostStages 当前这一段之后还有没有要跑的段（决定子段成功后是收尾还是继续推进）。
//
// **必须与 NextPostStage 同源**，不能各写一份索引算术。曾经写成 `len > Stage`，
// 而 NextPostStage 用的是 `Stage-1`，两者差一：sr→v2a 两段链在 sr 成功时
// Stage=2、len=2，`2 > 2` 判成"没有下一段"，于是配音段永远不被提交（而且不报错，
// 只是静默交付 sr 版成片）。现在直接问 NextPostStage，这类错位不可能再发生。
func (a *TaskAggregateInfo) HasMorePostStages() bool {
	_, ok := a.NextPostStage()
	return ok
}

// 流水线来源（TaskAggregateInfo.Source）。
const (
	TaskPipelineSourceAggregate  = "aggregate"
	TaskPipelineSourcePlayground = "playground"
)

// TaskBilledUsage 异步图片任务结算时保留的引擎实测用量（对外回显用，不参与计算）。
type TaskBilledUsage struct {
	PromptTokens     int `json:"prompt_tokens,omitempty"`
	CompletionTokens int `json:"completion_tokens,omitempty"`
	ImageTokens      int `json:"image_tokens,omitempty"`
}

// TaskBillingContext 记录任务提交时的计费参数，以便轮询阶段可以重新计算额度。
type TaskBillingContext struct {
	PricingCurrency string             `json:"pricing_currency,omitempty"`
	ModelSourceRate float64            `json:"model_source_rate,omitempty"`
	ModelPrice      float64            `json:"model_price,omitempty"`       // 模型单价
	GroupRatio      float64            `json:"group_ratio,omitempty"`       // 分组倍率
	ModelRatio      float64            `json:"model_ratio,omitempty"`       // 模型倍率
	OtherRatios     map[string]float64 `json:"other_ratios,omitempty"`      // 附加倍率（时长、分辨率等）
	OriginModelName string             `json:"origin_model_name,omitempty"` // 模型名称，必须为OriginModelName
	PerCallBilling  bool               `json:"per_call_billing,omitempty"`  // 按次计费：跳过轮询阶段的差额结算

	// CompletionRatio / ImageRatio 是提交时冻结的分量倍率（¥/1M 口径的价目系数，
	// 相对 ModelRatio）。按量计费的异步图片任务用它把引擎实测的输入/输出/图片
	// token 折成同一口径的金额，同时供日志显示「输出价格」。
	//
	// 必须冻结而不是结算时重查：任务可能跑几分钟，期间运营改价会让同一单的
	// 提交侧（预扣）与结算侧（实收）用两个价。
	CompletionRatio float64 `json:"completion_ratio,omitempty"`
	ImageRatio      float64 `json:"image_ratio,omitempty"`

	// DeferredUsage 标记「提交时不记账、拿到实测用量后记一条终值」。
	//
	// 与 VideoBilling.Mode=token 那条判据并存：token 模式的视频矩阵按用量结算，
	// 按量计费的异步图片任务同样如此（引擎报 4096/16384 tokens，而提交时只有
	// 25 万 token 这个粗锚点）。冻结成标记而不是结算时重新判断，是为了让存量
	// 任务在发布后仍按提交时那套口径走完，不出现「提交记了账、结算又记一次」。
	DeferredUsage bool `json:"deferred_usage,omitempty"`

	// PriceUnit 标记这份冻结价的口径："cny" = 人民币（新任务）。
	// 空值表示历史美元口径（1 quota = ¥1e-9 之前的任务），迁移会补齐为 "cny"。
	PriceUnit string `json:"price_unit,omitempty"`

	// TimeRule 是提交时命中的时段折扣，紧凑表示如「深夜档:×0.7」。
	//
	// 必须冻结：GroupRatio 本身已经冻结了含时段系数的终值，但结算发生在几百秒后的
	// 异步轮询里，那时重新解析会得到**结算时刻**的时段——夜里 07:59 提交、08:01 出片
	// 的任务，日志会标成没打折，而钱是按打折扣的。只存展示串，不参与任何计算。
	TimeRule string `json:"time_rule,omitempty"`

	// VideoBilling 命中「视频计费矩阵」时的冻结单价与维度。nil（旧任务、未配置的模型）
	// 时轮询阶段走原有的 ModelRatio × OtherRatios 路径。
	VideoBilling *TaskVideoBilling `json:"video_billing,omitempty"`
	// ArkVideoWebSearchPrice 是提交时冻结的 Seedance web_search 单价（¥/千次）。
	// nil 表示提交时没找到配置；结算侧按 0 计费并 SysError，绝不重读 live 配置。
	ArkVideoWebSearchPrice *float64 `json:"ark_video_web_search_price,omitempty"`
}

// TaskVideoBilling 视频计费矩阵在提交时冻结的结果。
//
// 冻结是必需的：视频任务的结算发生在几百秒后的异步轮询里，那时既没有 gin context
// 也没有请求体，无从重新解析分辨率 / 秒数 / 是否含视频输入。
//
// UnitPrice 单位是**人民币**——token 模式为 ¥/百万 tokens，per_call 模式为 ¥/次。
// 定价配置本身就是人民币价，后端不碰汇率。
type TaskVideoBilling struct {
	TokenPrices   *ratio_setting.VideoPriceEntry `json:"token_prices,omitempty"`
	Mode          string                         `json:"mode,omitempty"`
	UnitPrice     float64                        `json:"unit_price,omitempty"`
	Resolution    string                         `json:"resolution,omitempty"`
	Seconds       int                            `json:"seconds,omitempty"`
	HasVideoInput bool                           `json:"has_video_input,omitempty"`
	// DeliveredSeconds 真实交付秒数（仅 H3 这类有帧栅格的引擎族填写）。
	// 与 Seconds（请求值）分开存：按秒计价的模型要用它算钱，而 per_call 的列名
	// 仍然是整数秒的请求档位。0 = 该引擎族没有栅格偏差，等价于 Seconds。
	DeliveredSeconds    float64 `json:"delivered_seconds,omitempty"`
	PreconsumeTokensEst int64   `json:"preconsume_tokens_est,omitempty"`
}

// GetUpstreamTaskID 获取上游真实 task ID（用于与 provider 通信）
// 旧数据没有 UpstreamTaskID 时，TaskID 本身就是上游 ID
func (t *Task) GetUpstreamTaskID() string {
	if t.PrivateData.UpstreamTaskID != "" {
		return t.PrivateData.UpstreamTaskID
	}
	return t.TaskID
}

// PublicModelName 返回**调用方提交的那个模型名**，供各协议兼容层回显与筛选。
//
// 聚合（编排）模型会在 middleware.Distribute 里被展开成生成段模型，
// Properties.OriginModelName 存的是展开后那个内部名字（计费与日志都按它走，见
// applyAggregateExpansion）；对外那个名字只留在 PrivateData.Aggregate.PublicModel。
//
// 直接读 OriginModelName 的两个后果都不报错：回显给调用方一个它从没提交过的内部
// 流水线模型名，以及按提交名做 filter.model 一条都筛不到、静默返回空列表。
//
// OpenAI 兼容那条链路（/v1/videos）由 relay.applyAggregateModelEcho 在响应体上做同一
// 件事 —— 它改写的是各渠道适配器已经渲染好的 JSON，而各协议兼容层自己渲染响应、不经过
// 那一刀，所以规则放在这里给它们共用。非聚合任务 Aggregate 为 nil，行为不变。
func (t *Task) PublicModelName() string {
	if agg := t.PrivateData.Aggregate; agg != nil && strings.TrimSpace(agg.PublicModel) != "" {
		return agg.PublicModel
	}
	if t.Properties.OriginModelName != "" {
		return t.Properties.OriginModelName
	}
	return t.Properties.UpstreamModelName
}

// GetResultURL 获取任务结果 URL（视频地址等）
// 新数据存在 PrivateData.ResultURL 中；旧数据回退到 FailReason（历史兼容）
func (t *Task) GetResultURL() string {
	if t.PrivateData.ResultURL != "" {
		return t.PrivateData.ResultURL
	}
	return t.FailReason
}

// GenerateTaskID 生成对外暴露的 task_xxxx 格式 ID
func GenerateTaskID() string {
	key, _ := common.GenerateRandomCharsKey(32)
	return "task_" + key
}

func (p *TaskPrivateData) Scan(val interface{}) error {
	bytesValue, _ := val.([]byte)
	if len(bytesValue) == 0 {
		return nil
	}
	return common.Unmarshal(bytesValue, p)
}

func (p TaskPrivateData) Value() (driver.Value, error) {
	b, err := common.Marshal(p)
	if err != nil {
		return nil, err
	}
	// 全零时存 NULL，语义与此前的 `p == TaskPrivateData{}` 一致：所有字段都带
	// omitempty，全零必然序列化成 "{}"。
	//
	// 改判序列化结果而不是结构体相等，是因为结构体里一旦出现切片/map（本次加的
	// EntitlementSpent 就是），== 直接编译不过。判 "{}" 对以后新增字段天然免疫。
	if string(b) == "{}" {
		return nil, nil
	}
	return b, nil
}

// SyncTaskQueryParams 用于包含所有搜索条件的结构体，可以根据需求添加更多字段
type SyncTaskQueryParams struct {
	Platform       constant.TaskPlatform
	ChannelID      string
	TaskID         string
	UserID         string
	Action         string
	Status         string
	StartTimestamp int64
	EndTimestamp   int64
	UserIDs        []int
	// TokenIds 非空时限定 token_id ∈ 集合，供企业子账户「仅看绑定 key 的任务」只读视图使用（设计 §4.5）。
	TokenIds []int
}

func InitTask(platform constant.TaskPlatform, relayInfo *commonRelay.RelayInfo) *Task {
	properties := Properties{}
	privateData := TaskPrivateData{}
	if relayInfo != nil && relayInfo.ChannelMeta != nil {
		if relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeGemini ||
			relayInfo.ChannelMeta.ChannelType == constant.ChannelTypeVertexAi {
			privateData.Key = relayInfo.ChannelMeta.ApiKey
		}
		if relayInfo.UpstreamModelName != "" {
			properties.UpstreamModelName = relayInfo.UpstreamModelName
		}
		if relayInfo.OriginModelName != "" {
			properties.OriginModelName = relayInfo.OriginModelName
		}
	}

	// 使用预生成的公开 ID（如果有），否则新生成
	taskID := ""
	if relayInfo.TaskRelayInfo != nil && relayInfo.TaskRelayInfo.PublicTaskID != "" {
		taskID = relayInfo.TaskRelayInfo.PublicTaskID
	} else {
		taskID = GenerateTaskID()
	}

	t := &Task{
		TaskID:      taskID,
		UserId:      relayInfo.UserId,
		Group:       relayInfo.UsingGroup,
		SubmitTime:  time.Now().Unix(),
		Status:      TaskStatusNotStart,
		Progress:    "0%",
		ChannelId:   relayInfo.ChannelId,
		Platform:    platform,
		Properties:  properties,
		PrivateData: privateData,
	}
	return t
}

func TaskGetAllUserTask(userId int, startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB.Where("user_id = ?", userId)

	if len(queryParams.TokenIds) > 0 {
		query = query.Where("token_id IN ?", queryParams.TokenIds)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		// 假设您已将前端传来的时间戳转换为数据库所需的时间格式，并处理了时间戳的验证和解析
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Omit("channel_id").Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func TaskGetAllTasks(startIdx int, num int, queryParams SyncTaskQueryParams) []*Task {
	var tasks []*Task
	var err error

	// 初始化查询构建器
	query := DB

	// 添加过滤条件
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}

	// 获取数据
	err = query.Order("id desc").Limit(num).Offset(startIdx).Find(&tasks).Error
	if err != nil {
		return nil
	}

	return tasks
}

func GetTimedOutUnfinishedTasks(cutoffUnix int64, limit int) []*Task {
	var tasks []*Task
	err := DB.Where("progress != ?", "100%").
		Where("status NOT IN ?", []string{TaskStatusFailure, TaskStatusSuccess}).
		Where("submit_time < ?", cutoffUnix).
		Order("submit_time").
		Limit(limit).
		Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

// videoTaskActions 视频类任务的 action 取值。定义在 constant 包，与
// constant.IsVideoTaskAction 同源 —— 两处各写一份必然漂移（加一个视频 action 时
// 只改其中一处，另一处就静默漏掉那批任务）。
var videoTaskActions = constant.VideoTaskActions

// CountUserUnfinishedVideoTasks 统计该用户仍在途的视频任务数（已提交但未落终态）。
//
// 体验区的并发闸靠它：前端那道闸只在当前这个玩法 tab 内有效，切 tab（组件带 key
// 重建）、开第二个浏览器标签页、刷新页面都会让它归零，唯有这里查库是准的。
// user_id / status / action 三列都有索引。
func CountUserUnfinishedVideoTasks(userId int) (int64, error) {
	var count int64
	err := DB.Model(&Task{}).
		Where("user_id = ?", userId).
		Where("status IN ?", []string{TaskStatusSubmitted, TaskStatusQueued, TaskStatusInProgress}).
		Where("action IN ?", videoTaskActions).
		Count(&count).Error
	return count, err
}

func GetAllUnFinishSyncTasks(limit int) []*Task {
	var tasks []*Task
	var err error
	// get all tasks progress is not 100%
	err = DB.Where("progress != ?", "100%").Where("status != ?", TaskStatusFailure).Where("status != ?", TaskStatusSuccess).Limit(limit).Order("id").Find(&tasks).Error
	if err != nil {
		return nil
	}
	return tasks
}

func GetByOnlyTaskId(taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("task_id = ?", taskId).First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskId(userId int, taskId string) (*Task, bool, error) {
	if taskId == "" {
		return nil, false, nil
	}
	var task *Task
	var err error
	err = DB.Where("user_id = ? and task_id = ?", userId, taskId).
		First(&task).Error
	exist, err := RecordExist(err)
	if err != nil {
		return nil, false, err
	}
	return task, exist, err
}

func GetByTaskIds(userId int, taskIds []any) ([]*Task, error) {
	if len(taskIds) == 0 {
		return nil, nil
	}
	var task []*Task
	var err error
	err = DB.Where("user_id = ? and task_id in (?)", userId, taskIds).
		Find(&task).Error
	if err != nil {
		return nil, err
	}
	return task, nil
}

// ListTasksByProtocol 按 api_protocol 真列取某用户的任务，返回该条件下的总数与一页数据。
//
// statuses 为空表示不限状态；非空时取交集（官方状态词与内部 TaskStatus 是一对多的，
// 换算由调用方做）。分页与计数都在 SQL 里完成，结果精确，没有扫描窗口。
func ListTasksByProtocol(userId int, protocol string, statuses []TaskStatus, offset, limit int) ([]*Task, int64, error) {
	// 每次重新构建条件，而不是复用同一个 *gorm.DB 链：Count 与 Find 共用一条链时
	// GORM 会把上一次的语句状态带进来。
	scoped := func() *gorm.DB {
		q := DB.Model(&Task{}).Where("user_id = ? and api_protocol = ?", userId, protocol)
		if len(statuses) > 0 {
			q = q.Where("status in ?", statuses)
		}
		return q
	}

	var total int64
	if err := scoped().Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if total == 0 || limit <= 0 || int64(offset) >= total {
		return nil, total, nil
	}
	var tasks []*Task
	if err := scoped().Order("id desc").Offset(offset).Limit(limit).Find(&tasks).Error; err != nil {
		return nil, 0, err
	}
	return tasks, total, nil
}

// ListAllTasksByProtocol 取某用户该协议下的任务（最多 limit 条，id 倒序）。
//
// 只服务「还要按模型名过滤」那条路径——模型名在 Properties 这个 JSON 列里，跨库筛不了，
// 只能取回来在 Go 里筛。候选集已被 api_protocol 收窄到该协议自己的任务，量级与
// 「该用户的全部任务」不是一回事；即便如此，取满 limit 仍由调用方显式报错，不静默截断。
func ListAllTasksByProtocol(userId int, protocol string, statuses []TaskStatus, limit int) ([]*Task, error) {
	if limit <= 0 {
		return nil, nil
	}
	q := DB.Where("user_id = ? and api_protocol = ?", userId, protocol)
	if len(statuses) > 0 {
		q = q.Where("status in ?", statuses)
	}
	var tasks []*Task
	if err := q.Order("id desc").Limit(limit).Find(&tasks).Error; err != nil {
		return nil, err
	}
	return tasks, nil
}

func (Task *Task) Insert() error {
	var err error
	err = DB.Create(Task).Error
	return err
}

type taskSnapshot struct {
	Status               TaskStatus
	Progress             string
	StartTime            int64
	FinishTime           int64
	FailReason           string
	ResultURL            string
	PersistRetryCount    int
	ModerationDeferCount int
	Data                 json.RawMessage
}

func (s taskSnapshot) Equal(other taskSnapshot) bool {
	return s.Status == other.Status &&
		s.Progress == other.Progress &&
		s.StartTime == other.StartTime &&
		s.FinishTime == other.FinishTime &&
		s.FailReason == other.FailReason &&
		s.ResultURL == other.ResultURL &&
		s.PersistRetryCount == other.PersistRetryCount &&
		s.ModerationDeferCount == other.ModerationDeferCount &&
		bytes.Equal(s.Data, other.Data)
}

func (t *Task) Snapshot() taskSnapshot {
	return taskSnapshot{
		Status:               t.Status,
		Progress:             t.Progress,
		StartTime:            t.StartTime,
		FinishTime:           t.FinishTime,
		FailReason:           t.FailReason,
		ResultURL:            t.PrivateData.ResultURL,
		PersistRetryCount:    t.PrivateData.PersistRetryCount,
		ModerationDeferCount: t.PrivateData.ModerationDeferCount,
		Data:                 t.Data,
	}
}

func (Task *Task) Update() error {
	var err error
	err = DB.Save(Task).Error
	return err
}

// UpdateWithStatus performs a conditional UPDATE guarded by fromStatus (CAS).
// Returns (true, nil) if this caller won the update, (false, nil) if
// another process already moved the task out of fromStatus.
//
// Uses Model().Select("*").Updates() instead of Save() because GORM's Save
// falls back to INSERT ON CONFLICT when the WHERE-guarded UPDATE matches
// zero rows, which silently bypasses the CAS guard.
func (t *Task) UpdateWithStatus(fromStatus TaskStatus) (bool, error) {
	result := DB.Model(t).Where("status = ?", fromStatus).Select("*").Updates(t)
	if result.Error != nil {
		return false, result.Error
	}
	return result.RowsAffected > 0, nil
}

// UpdateBillingFields 只写回差额结算改动的两列：quota（实收）与 private_data（积分/授信实付）。
//
// 结算发生在任务落终态**之后**（task_polling 先 CAS 存盘再结算），不能走 UpdateWithStatus——
// 库里状态已是终态，CAS 条件永远不成立；也不整行 Select("*") 覆盖，只动结算碰过的列。
// 用 UpdateColumns 跳过 BeforeSave 钩子，避免它顺手改写 token_id / api_protocol。
func (t *Task) UpdateBillingFields() error {
	if t.ID == 0 {
		return nil
	}
	return DB.Model(&Task{}).Where("id = ?", t.ID).UpdateColumns(map[string]any{
		"quota":        t.Quota,
		"private_data": t.PrivateData,
	}).Error
}

// TaskBulkUpdate performs an unconditional bulk UPDATE by upstream task_id strings.
// Same caveats as TaskBulkUpdateByID — no CAS guard.
func TaskBulkUpdate(taskIds []string, params map[string]any) error {
	if len(taskIds) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("task_id in (?)", taskIds).
		Updates(params).Error
}

// TaskBulkUpdateByID performs an unconditional bulk UPDATE by primary key IDs.
// WARNING: This function has NO CAS (Compare-And-Swap) guard — it will overwrite
// any concurrent status changes. DO NOT use in billing/quota lifecycle flows
// (e.g., timeout, success, failure transitions that trigger refunds or settlements).
// For status transitions that involve billing, use Task.UpdateWithStatus() instead.
func TaskBulkUpdateByID(ids []int64, params map[string]any) error {
	if len(ids) == 0 {
		return nil
	}
	return DB.Model(&Task{}).
		Where("id in (?)", ids).
		Updates(params).Error
}

type TaskQuotaUsage struct {
	Mode  string  `json:"mode"`
	Count float64 `json:"count"`
}

// TaskCountAllTasks returns total tasks that match the given query params (admin usage)
func TaskCountAllTasks(queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{})
	if queryParams.ChannelID != "" {
		query = query.Where("channel_id = ?", queryParams.ChannelID)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.UserID != "" {
		query = query.Where("user_id = ?", queryParams.UserID)
	}
	if len(queryParams.UserIDs) != 0 {
		query = query.Where("user_id in (?)", queryParams.UserIDs)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}

// TaskCountAllUserTask returns total tasks for given user
func TaskCountAllUserTask(userId int, queryParams SyncTaskQueryParams) int64 {
	var total int64
	query := DB.Model(&Task{}).Where("user_id = ?", userId)
	if len(queryParams.TokenIds) > 0 {
		query = query.Where("token_id IN ?", queryParams.TokenIds)
	}
	if queryParams.TaskID != "" {
		query = query.Where("task_id = ?", queryParams.TaskID)
	}
	if queryParams.Action != "" {
		query = query.Where("action = ?", queryParams.Action)
	}
	if queryParams.Status != "" {
		query = query.Where("status = ?", queryParams.Status)
	}
	if queryParams.Platform != "" {
		query = query.Where("platform = ?", queryParams.Platform)
	}
	if queryParams.StartTimestamp != 0 {
		query = query.Where("submit_time >= ?", queryParams.StartTimestamp)
	}
	if queryParams.EndTimestamp != 0 {
		query = query.Where("submit_time <= ?", queryParams.EndTimestamp)
	}
	_ = query.Count(&total).Error
	return total
}
func (t *Task) ToOpenAIVideo() *dto.OpenAIVideo {
	openAIVideo := dto.NewOpenAIVideo()
	openAIVideo.ID = t.TaskID
	openAIVideo.Status = t.Status.ToVideoStatus()
	openAIVideo.Model = t.Properties.OriginModelName
	openAIVideo.SetProgressStr(t.Progress)
	openAIVideo.CreatedAt = t.CreatedAt
	openAIVideo.CompletedAt = t.UpdatedAt
	// 取消的任务终态就是 FAILURE，判定必须先于下面的失败分支。
	if t.PrivateData.Cancelled {
		openAIVideo.Status = dto.VideoStatusCancelled
	}
	if t.Status == TaskStatusFailure {
		// 失败原因必须随查询回显：体验区（/pg/videos/:id）与 /v1/videos/:id 都只读这份
		// OpenAI 格式响应，不带 error 的话前端只能退回「生成失败」这类通用文案，真正的
		// 上游原因（参考音过长、文本超限……）就只剩任务日志里能看到。
		if reason := t.FailReason; reason != "" {
			openAIVideo.Error = &dto.OpenAIVideoError{Message: reason}
		}
		// GetResultURL 对老数据会回退到 FailReason（历史上这列兼作结果地址），
		// 失败任务本就没有产物，别把错误文案当成 url 发出去。
		return openAIVideo
	}
	// 排队回显：体验区只读这份 OpenAI 格式响应，不带就只能显示笼统的「任务排队中…」。
	// 仅在未完成时下发——完成的任务没有队列位置，回 0 会被读成「马上开始」。
	if t.Status != TaskStatusSuccess {
		if n := t.Properties.QueueAhead; n != nil {
			openAIVideo.SetMetadata("queue_ahead", *n)
		}
		if s := t.Properties.EstimatedStartSeconds; s != nil {
			openAIVideo.SetMetadata("estimated_start_seconds", *s)
		}
	}
	// obs:// 占位符 → 实时签名 URL（§5.4）；非 obs 引用原样返回。
	openAIVideo.SetMetadata("url", mediastore.ResolveResultURL(context.Background(), t.GetResultURL()))
	// H3 这类带帧栅格的引擎：交付时长 ≠ 请求时长（1 s 实际出 1.625 s）。
	// `seconds` 保持 OpenAI 的整数语义（客户买的就是它），真实值放 metadata ——
	// 加字段对存量客户端安全，而把 `seconds` 改成 "1.625" 会让按整数解析的客户端炸。
	// 续写：交付的是"源片 + 生成段"整段，客户端要知道自己拿到的是拼好的片子。
	// 只回三个数，不回源片引用（可能带签名、也可能是 data URI）。
	if c := t.Properties.Continuation; c != nil {
		meta := map[string]any{
			"source_seconds":   c.SourceSeconds,
			"generate_seconds": c.GenerateSeconds,
			"total_seconds":    c.TotalSeconds,
			"concat_done":      c.ConcatDone,
		}
		if c.ConcatError != "" {
			meta["concat_error"] = c.ConcatError
		}
		openAIVideo.SetMetadata("continuation", meta)
	}
	if h3 := t.Properties.H3; h3 != nil && h3.DeliveredSeconds > 0 {
		if strings.TrimSpace(openAIVideo.Seconds) == "" && h3.RequestedSeconds > 0 {
			openAIVideo.Seconds = strconv.Itoa(h3.RequestedSeconds)
		}
		openAIVideo.SetMetadata("duration_seconds", h3.DeliveredSeconds)
		openAIVideo.SetMetadata("frames", h3.Frames)
		if h3.RequestedSeconds > 0 {
			openAIVideo.SetMetadata("requested_seconds", h3.RequestedSeconds)
		}
	}
	if t.PrivateData.ScoreABC != "" {
		openAIVideo.SetMetadata("score_abc", t.PrivateData.ScoreABC)
	}
	return openAIVideo
}
