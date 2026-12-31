# 全局看板

## 权限

- 「boss」复用管理员角色：`role >= 10`（普通管理员、超级管理员）。不需要新字段，不改变现有角色/分组含义。
- 页面路由 `/console/global-dashboard` 用 `AdminRoute`；旧 `/console/boss-dashboard` 保留跳转。
- 所有读接口和渠道名单写接口都走 `middleware.AdminAuth()`；只做了前端隐藏不算权限控制。
- 硅基同步器的入库接口走单独的共享密钥 `BOSS_DASHBOARD_SYNC_TOKEN`
  （`X-Boss-Dashboard-Sync-Token`），只能写硅基每日快照，不能读看板或修改配置。

## 口径

时间范围按北京时间自然日，默认昨天，单次最多 92 天（与收入对账报表同限制）。

看板合计 = **MaaS平台（原 new-api）非火山 + 910B硅基流动 + 火山引擎**。

- **new-api**：直接聚合 `logs` 里 `type = consume` 的记录，按 `prompt_tokens` /
  `completion_tokens` / `quota` / 行数出总量和按日趋势。不能使用 `quota_data`：
  该表只有用户、模型和小时维度，没有 `channel_id`，无法把火山渠道剔掉。
  其中 `request_count` 实际是 `LogTypeConsume` 日志行数：异步任务的差额结算可能追加消费日志，
  不等价于真实请求次数，因此界面按「调用/消费记录数」展示。
- **火山渠道剔除**：只剔除管理员在「火山渠道名单」里勾选的渠道 ID，不按渠道类型猜。
  这是为了让类似 OpenAI 兼容类型的渠道也能由管理员决定算不算火山。
  注意 `GetBossNewAPIUsage` 用一条 SQL 同时算出全量和名单小计，再做差；
  分两次查询会在高流量下因为新日志写入而相减出负数。
- **910B硅基流动**：来自独立同步器写入的每日 × 渠道 × 模型快照，独立相加。
  用户已确认它和 new-api 不重叠。面板只提供网页/会话登录（OIDC + Cap），
  因此用无头 Chromium 登录后调用页面自己的 `/api/router/channel-statistics`。
  「观测图表」页当前上游返回 `metricstore_not_exist`，不能用，所以按天请求调用统计接口。
  面板数据是近实时的，不是 T+1：实测查询今天 00:00 至当前时刻有数据，且 20 秒内请求数和
  Token 数继续增长。看板的“最近同步”时间取决于同步器 cron 的执行频率，而不是面板口径。
  仓库提供 `run-sync.sh` 和每小时一次的 `boss-silinex-sync.cron`；部署时把 cron 行按实际路径
  加入 crontab，环境变量放在仓库外。同步器按北京时间切日，cron 的机器时区不影响日期口径。
  入库会为每个上报日期（即使 `rows` 为空）写一条 `boss_silicon_sync_days` 覆盖记录，
  因此零消耗与未同步可以区分；查询按日返回 `synced`，未同步日期在明细中显示“未同步”。
  入库接口要求 `rows` 字段显式存在且必须是数组，缺失、`null`、非法数字或非整数都会被拒绝；
  同步器也会对上游每个数字字段做非空、非负整数校验，异常时整轮失败且不覆盖旧快照。
- **火山账户**：用户确认只统计方舟大模型相关费用，Token 与金额都要，且可能多个账户。
  账户级数据包含直接使用火山官方 API Key（绕过 new-api）的消耗，因此总量用账户级官方数据，
  new-api 里同时调用火山的渠道要从 new-api 汇总中剔除，避免重复。
  每个账户独立保存 AK、加密后的 SK 与启用状态：
  - Token 用方舟 `GetInferenceUsage`（账号级、北京时间日粒度）；单次最多 31 天，内部按 31 天切片；
  - 金额用费用中心 `ListBillDetail`（`GroupPeriod=1` 按日、`Product` 为方舟推理产品白名单；
    实测测试账号额外确认了 `Doubao-SeedAudio`，已加入，共 8 个），
    对 `PayableAmount` 按 1e-6 元的整数汇总，翻页用 `NextToken + MaxResults` 游标（不用 offset，
    避免大账户翻到 offset 上限）；不含 `ark_subscription` 和 ECS/TOS 等非方舟产品；
  - 账号停用后不再进入合计；单独点击同步仍可查历史。
  - 金额是 T+1 财务口径，与 Token 用量分别记录同步时间。
  - 账户身份不用手填：`GetInferenceUsage` 返回的官方 AccountID 会自动绑定到本地账户，
    `account_id` 唯一索引阻止同一火山账号被多个 AK 重复统计；更新 AK/SK 后先置
    `identity_pending`，下一次同步必须返回同一个 AccountID，否则不写入快照。
    凭证更新会递增 `credential_version`；同步任务拿锁后重新读取账户，并在带行锁的快照写入
    事务中校验版本。若期间账户被编辑或删除，旧任务以 `ErrBossVolcanoAccountChanged` 失败，
    不能写入用量、账单、同步时间或覆盖新凭证状态。
  - 看板统一按 T+1 口径展示：今天不纳入火山引擎汇总，选择「今天」时火山引擎为空并显示 T+1 提示。
    “完整统计到”由最近一次用量和账单都成功的同步时间推断：取两者中较早的北京时间日期再减一天，
    只有不晚于这一天的快照才进入汇总。每个账户还保存用量/账单各自的覆盖起点；
    顶部、每日趋势和启用账户明细统一使用所有启用账户共同完整的 `[complete_from, complete_through]`。
    任一启用账户缺少覆盖起点或完整截止日时，这两个字段为空，顶部不展示可能误导的“完整”数字并提示。
    停用账户不进入合计，单独查看时使用自己的覆盖区间。
  - 上游响应会校验 `Fields`、`DataCount`、账单 `List`、`NextToken`、每页 `Total` 与累计原始行数、
    重复游标、跨 31 天切片的 AccountID 一致性，以及返回日期必须属于当前请求切片；
    结构异常或解析失败时该次同步报错，不会用空数组覆盖已有快照。
  - 主节点每天北京时间 08:00 自动同步所有启用账户；节点在 08:00 后启动时，如果有启用账户
    当天还没有完成用量和账单同步（或身份待验证），会补跑一次。若主同步有失败账户，
    北京时间 08:15 和 09:00 只重试这些失败账户，不重复请求已经成功的账户。手动同步入口仍保留，
    同一进程内用账户锁串行；跨副本依靠 `credential_version` 条件写保证旧任务不能覆盖新状态。

## 已实现

- 管理员看板页面：日期快捷范围（近 7 / 30 / 92 天均不包含今天，从昨天向前数）/ 自定义日期、来源汇总、new-api 明细、硅基模型明细、
  火山账户明细、按日消耗、火山渠道名单配置、火山账户管理。
- 按日消耗下方新增可配置图表：标题与四色显示名称 / 数据源 / 显隐均为全局配置；默认 2D/3D
  视图切换按浏览器存储，3D 为默认值。3D 使用「日期为 X 轴、数值为 Y 轴、系列为深度轴」的
  三维分类柱状图，深度顺序固定为超算二期 → 智算三期 → 转售 token → 全量，配置弹窗带实时预览。
  图表直接复用 overview 的按日数据；启用火山账户后超出共同完整覆盖区间的日期、硅基未同步日期
  不画成零值，任一启用来源不完整时「全量」不绘制、表格合计标注「数据不完整」。日期较多时按
  实际溢出横向滚动并固定 Y 轴，数值单位按量级自动切换万 / 亿 / 万亿；3D 长日期范围不会裁掉柱顶。
- `GET /api/boss-dashboard/overview?start_date=YYYY-MM-DD&end_date=YYYY-MM-DD`
- `GET /api/boss-dashboard/config`：返回已选渠道 ID 和渠道选项（只有 id/name/type/status/tag，不返回 Key）。
- `PUT /api/boss-dashboard/config`：保存火山渠道名单（写到 option
  `boss_dashboard_setting.volcano_channel_ids`）。
- `GET /api/boss-dashboard/chart-config`：返回图表标题、四色系列配置和统一的数据源枚举。
- `PUT /api/boss-dashboard/chart-config`：校验并保存图表配置（写到 option
  `boss_dashboard_setting.chart`）；数据源只接受 `maas`、`silicon`、`volcano`、`total`。
- `POST /api/boss-dashboard/silicon/ingest`：同步器入库，按日期整日替换，不累加。
- `GET /api/boss-dashboard/volcano/accounts`、`POST /api/boss-dashboard/volcano/accounts`、
  `PUT /api/boss-dashboard/volcano/accounts/:id`、`DELETE /api/boss-dashboard/volcano/accounts/:id`：
  火山账户管理；AK 只显示掩码，SK 不回显。
- `POST /api/boss-dashboard/volcano/accounts/:id/sync`、`POST /api/boss-dashboard/volcano/sync`：
  立即同步单个或所有启用账户的最近 92 天。两边独立成功/失败：成功的一边落库，失败只更新错误，
  不用空数据覆盖旧快照。
- 数据表 `boss_silicon_usage_daily`，唯一键 `(stat_date, channel_id, channel_model_id)`；
  `boss_silicon_sync_days` 记录每个成功覆盖的自然日及其同步时间、行数。
- 数据表 `boss_volcano_accounts`、`boss_volcano_usage_daily`、`boss_volcano_bill_daily`；
  火山日表唯一键 `(account_ref_id, stat_date)`。账户表还保存 `credential_version`、
  `usage_coverage_start`、`bill_coverage_start`，用于并发版本校验和历史覆盖提示。
- 旧版看板升级兼容：建唯一索引前先把重复/空 `account_id` 临时改为唯一占位值，
  AutoMigrate 完成后再规范化为 NULL；旧账户和快照不删除，重复绑定中保留最早账户、
  其余停用并提示管理员核对。
- 火山 SK 用 `BOSS_DASHBOARD_ENCRYPT_KEY`（64 位 hex）加密落库；未设置时从 `CryptoSecret` 派生。
- `scripts/boss-silinex-sync/`：独立同步器，环境变量保存账密，`--days=N`、`--dry-run`。
- 火山每日同步由 new-api 主节点内置任务触发（`common.IsMasterNode`），不依赖 cron 或管理员
  登录态；多副本不会各自重复请求上游。

## 当前阶段未包含 / 已知边界

- 火山客户端、签名、分页和金额汇总已用 mock 响应测试；请求签名与火山官方 Go SDK 的固定向量一致。
  已用真实测试账号的 AK/SK 调通 `GetInferenceUsage` 与 `ListBillDetail`：测试账号最近 92 天内
  两天有调用，合计 214,109 Token、29 次请求、火山引擎金额 ¥11.06；同日金额与产品月度汇总一致。
- new-api 的历史汇总依赖 `logs` 保留；如果历史日志被清理，new-api 的旧日期数据无法还原。
- 底层 GetInferenceUsage 是近实时、账单金额是 T+1；看板为了口径一致，选择今天时统一不展示火山引擎。
  “完整到某天”只表示该自然日结束后用量和账单都同步成功，不代表上游有更强的计费结算 SLA；
  看板仍应分别显示同步时间。
- 硅基面板的调用次数、失败次数来自它自己的统计口径，与 new-api 的消费日志不是同一条计数链路，不能直接按比例解释。
- new-api 汇总会在 `logs` 上按所选日期范围实时聚合，最多 92 天；上线前应使用生产等量数据做
  `EXPLAIN` 和耗时测试，再决定是否需要按日/渠道预聚合或缓存。
