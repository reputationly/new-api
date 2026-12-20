# 全局看板

## 权限

- 「boss」复用管理员角色：`role >= 10`（普通管理员、超级管理员）。不需要新字段，不改变现有角色/分组含义。
- 页面路由 `/console/boss-dashboard` 用 `AdminRoute`。
- 所有读接口和渠道名单写接口都走 `middleware.AdminAuth()`；只做了前端隐藏不算权限控制。
- 硅基同步器的入库接口走单独的共享密钥 `BOSS_DASHBOARD_SYNC_TOKEN`
  （`X-Boss-Dashboard-Sync-Token`），只能写硅基每日快照，不能读看板或修改配置。

## 口径

时间范围按北京时间自然日，默认最近 30 天，单次最多 92 天（与收入对账报表同限制）。

看板合计 = **MaaS平台（原 new-api）非火山 + 910B硅基流动 + 火山引擎**。

- **new-api**：直接聚合 `logs` 里 `type = consume` 的记录，按 `prompt_tokens` /
  `completion_tokens` / `quota` / 行数出总量和按日趋势。不能使用 `quota_data`：
  该表只有用户、模型和小时维度，没有 `channel_id`，无法把火山渠道剔掉。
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
  - 看板统一按 T+1 口径展示：今天不纳入火山引擎汇总，选择「今天」时火山引擎为空并显示 T+1 提示；
    如果选中的区间包含今天，火山引擎只统计到昨天。

## 已实现

- 管理员看板页面：日期快捷范围 / 自定义日期、来源汇总、new-api 明细、硅基模型明细、
  火山账户明细、按日消耗、火山渠道名单配置、火山账户管理。
- `GET /api/boss-dashboard/overview?start_date=YYYY-MM-DD&end_date=YYYY-MM-DD`
- `GET /api/boss-dashboard/config`：返回已选渠道 ID 和渠道选项（只有 id/name/type/status/tag，不返回 Key）。
- `PUT /api/boss-dashboard/config`：保存火山渠道名单（写到 option
  `boss_dashboard_setting.volcano_channel_ids`）。
- `POST /api/boss-dashboard/silicon/ingest`：同步器入库，按日期整日替换，不累加。
- `GET /api/boss-dashboard/volcano/accounts`、`POST /api/boss-dashboard/volcano/accounts`、
  `PUT /api/boss-dashboard/volcano/accounts/:id`、`DELETE /api/boss-dashboard/volcano/accounts/:id`：
  火山账户管理；AK 只显示掩码，SK 不回显。
- `POST /api/boss-dashboard/volcano/accounts/:id/sync`、`POST /api/boss-dashboard/volcano/sync`：
  立即同步单个或所有启用账户的最近 92 天。两边独立成功/失败：成功的一边落库，失败只更新错误，
  不用空数据覆盖旧快照。
- 数据表 `boss_silicon_usage_daily`，唯一键 `(stat_date, channel_id, channel_model_id)`。
- 数据表 `boss_volcano_accounts`、`boss_volcano_usage_daily`、`boss_volcano_bill_daily`；
  火山日表唯一键 `(account_ref_id, stat_date)`。
- 火山 SK 用 `BOSS_DASHBOARD_ENCRYPT_KEY`（64 位 hex）加密落库；未设置时从 `CryptoSecret` 派生。
- `scripts/boss-silinex-sync/`：独立同步器，环境变量保存账密，`--days=N`、`--dry-run`。

## 当前阶段未包含 / 已知边界

- 火山客户端、签名、分页和金额汇总已用 mock 响应测试；请求签名与火山官方 Go SDK 的固定向量一致。
  已用真实测试账号的 AK/SK 调通 `GetInferenceUsage` 与 `ListBillDetail`：测试账号最近 92 天内
  两天有调用，合计 214,109 Token、29 次请求、火山引擎金额 ¥11.06；同日金额与产品月度汇总一致。
- new-api 的历史汇总依赖 `logs` 保留；如果历史日志被清理，new-api 的旧日期数据无法还原。
- 底层 GetInferenceUsage 是近实时、账单金额是 T+1；看板为了口径一致，选择今天时统一不展示火山引擎，
  选择跨今天的区间时火山引擎统计到昨天并给出提示。看板仍应分别显示同步时间。
- 硅基面板的调用次数、失败次数来自它自己的统计口径，与 new-api 的消费日志不是同一条计数链路，不能直接按比例解释。
