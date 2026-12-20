# 910B硅基流动看板同步器

把 `https://sp.sr.silinex.work/tokens-plateform/` 的「调用统计」按天同步到 new-api 的 boss 看板。

面板只提供 OIDC 登录（带 Cap 人机验证），没有长期 API Token，所以这里用无头 Chromium 完成登录，再调用页面自己的统计接口。账号密码只从环境变量读取，不落盘、不进代码、也不写入 new-api。

## 前置条件

1. new-api 设置环境变量 `BOSS_DASHBOARD_SYNC_TOKEN`，值是一段足够长的随机串，例如 `openssl rand -hex 32`。
2. 当前目录安装依赖：`npm install`。
3. 准备好 Chromium：
   - 推荐 `npm run install-browser` 安装 Playwright 自带 Chromium；或
   - 系统已有 Chrome/Chromium 时，把可执行文件路径放进 `BOSS_SILICON_CHROMIUM_PATH`。

## 运行

```bash
export SILINEX_BASE_URL='https://sp.sr.silinex.work/tokens-plateform/'
export SILINEX_USERNAME='...'
export SILINEX_PASSWORD='...'
export NEW_API_BASE_URL='https://你的-new-api-地址'
export BOSS_DASHBOARD_SYNC_TOKEN='和 new-api 环境变量相同的随机串'
export BOSS_SILICON_CHROMIUM_PATH='/usr/bin/chromium'   # 可选，未装 Playwright 浏览器时用

node sync.mjs --days=30
```

也可以用 `SILINEX_SYNC_DAYS=30` 代替 `--days=30`。默认同步最近 30 天（含今天），最多 92 天，与看板查询上限一致。首次同步可用 `--days=92` 补历史。

只验证登录和抓取、不写 new-api 时加 `--dry-run`（此时不需要 `NEW_API_BASE_URL` 和 `BOSS_DASHBOARD_SYNC_TOKEN`）。

同步器会：

- 用 OIDC 账号登录，遇到 Cap 安全验证时在浏览器内完成；
- 对每个自然日请求 `channel-statistics`（模型维度），金额单位之外的 Token、调用、失败数等全部保留；
- 把每天的渠道 × 模型行整体替换写入 new-api。同一天重跑不会累加。
- 以 `Asia/Shanghai` 切日，和看板口径一致。当天数据可能仍在上游汇总中，重复同步会覆盖为最新。

## 定时运行

按约定每小时跑一次（当天数据会随上游汇总更新）。仓库已提供可直接使用的
`run-sync.sh` 和 `boss-silinex-sync.cron`：

1. 在目标机器把环境变量写到 `/etc/new-api/boss-silinex-sync.env`（`chmod 600`）；
   路径不同时用 `BOSS_SILINE_SYNC_ENV_FILE` 指定。
2. 把 `boss-silinex-sync.cron` 里那一行加入 `crontab -e`，并把 `/path/to/new-api`
   换成实际部署目录。
3. cron 使用精简的 `PATH`；如果 `node` 不在默认路径里，在 env 文件里补上
   `PATH=...` 或把 `run-sync.sh` 里的 `node` 换成绝对路径。

`boss-silinex-sync.cron` 的默认周期是 `0 * * * *`（每小时一次）。同步器自己按
`Asia/Shanghai` 切日，cron 所在机器时区不影响统计日期。若一次同步可能超过 1 小时，
可按文件里的说明用 `flock -n` 避免重叠执行。

`boss-silinex-sync.env` 放在仓库外并限制权限，里面包含上面的环境变量。不要把真实账号密码
或同步密钥写进本目录的 README、脚本或 git 提交。

## 常见问题

- **401 / 返回 HTML**：登录会话失效或上游接口变了，脚本会直接失败，不会用空数据覆盖已有快照。
- **上游字段异常**：`channel-statistics` 返回的任何数字字段缺失、为空或不是非负整数时，
  整轮同步失败并写日志，不会把异常值当作 0 写入 new-api。
- **找不到 Chromium**：执行 `npm run install-browser`，或设置 `BOSS_SILICON_CHROMIUM_PATH` 指向已安装的浏览器。
- **new-api 入库失败**：确认 new-api 与同步器使用相同的 `BOSS_DASHBOARD_SYNC_TOKEN`，且 `NEW_API_BASE_URL` 指向实际服务。
- **面板只显示“暂无数据”**：确认当前账号在面板里确实有对应日期的调用量；`observability` 页当前上游会报 `metricstore_not_exist`，同步器没有使用它。
