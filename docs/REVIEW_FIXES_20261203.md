# 2026-12-03 代码审查修复

授权范围：CR-001 至 CR-009 全部；允许修改测试；允许调整配置（须可回滚）；
允许对生产执行只读核查。

基线提交：`de7a04aabbf4d18386d77cf406eeb1abdfb39f85`。
修复分支：`fix/review-cr001-cr009-20261203`。

## 生产只读核查（2026-12-03）

| 核查项 | 结果 | 结论 |
| --- | --- | --- |
| 失败的 Telegram 更新 | 锁会话失效 130 条（2026-11-30 23:06 至 12-01 18:33），迟到 28 条，结果未知 4 条，其他 1 条 | CR-003 已实际发生；CR-002 确认 |
| 迟到更新明细 | 20 条与较新更新相差 2 秒内；全部为成员变动（23）和入群申请（5）；高峰 16 条/秒 | Telegram 并发投递导致乱序 |
| `TRUSTED_PROXY_CIDRS` | `127.0.0.0/8,::1/128,172.18.0.1/32`；OpenResty 为 host 网络，经端口映射到达 API，来源为网关 172.18.0.1 | 生产配置正确，CR-004 只补文档 |
| 管理员账号 | 2 个，无 `tg_` 账号 | 当前无占位密码账号；启动时仍会核对一次 |
| 内容任务耗时（48 小时） | 78 个，平均 6.6 秒，最长 31 秒；AI 平均 7.1 至 9.5 秒 | 耗时主要是单次 AI 调用，不增加并行预取 |
| 动作账本清理 | 7.15 万行，尚无超过 90 天的记录；执行计划估算代价 5e6 | 2027-01-08 起才有可清理数据，提前改写 |
| 公网路径 | `/api/uploads/appearance/` 返回目录列表；`/metrics` 由前端返回首页 | 关闭目录列表；`/metrics` 不对公网开放，不改 |
| `JWT_SECRET` | 64 字符 | 可以强制最少 32 字符 |

## 修复与回归测试

| 编号 | 修复 | 回归测试 |
| --- | --- | --- |
| CR-001 | Telegram 自动创建的账号改用随机不可用密码；任何角色未完成首登都不能用密码登录或重新验证；被提升的账号也走首登流程设置密码；启动时一次性替换遗留的固定占位密码（`admin_logs` 记录，`settings` 标记 `telegram_placeholder_passwords_rotated`） | `TestMySQLAccountWithoutOwnPasswordRefusesPasswordLogin`、`TestMySQLTelegramCreatedAccountHasNoKnownPassword`、`TestMySQLPlaceholderPasswordsRotatedOnce` |
| CR-002 | `setWebhook` 设置 `max_connections=1`，Telegram 按顺序投递；Webhook 检查任务报告其他取值；迟到更新拒绝重试并在失败任务列表中标出，提示人工处理后归档。迟到判定规则（2026-11-07 的 CR-006）不变 | `TestMySQLModerationCommand`（注册参数）、`TestMySQLLateUpdateRetryIsRefused` |
| CR-003 | 每 5 秒主动探测锁会话；失效时 Bot 和 API 退出（返回错误），由 `restart: unless-stopped` 重启；API 就绪检查报告锁不可用 | `TestMySQLLostLockSessionIsReported`、`TestMySQLAPIExitsWhenLockSessionIsLost`、`TestMySQLBotExitsWhenLockSessionIsLost` |
| CR-004 | README 和 `.env.docker.example` 说明经 Docker 端口映射时须信任网关 `/32` | 文档 |
| CR-005 | 失败次数按“账号 + 客户端 IP”统计（10 次/分钟），登录成功清零；每个 IP 所有密码校验 20 次/分钟；表满时淘汰最旧记录；Telegram 登录按真实 IP 限流（20 次/分钟）；429 带 `Retry-After` | `TestLoginRateLimit`、`TestLoginSuccessClearsFailures`、`TestLoginAttemptsPerClientAreBounded`、`TestLoginTableFullEvictsOldest`、`TestTelegramLoginLimitedPerClientIP` |
| CR-006 | 新增指标 `nmverify_content_oldest_wait_seconds`、`nmverify_content_max_group_backlog`、`nmverify_content_max_latency_seconds_1h`；按数据不做并行预取 | `TestMySQLContentQueueMetrics` |
| CR-007 | 仅 MySQL 1062 报“已存在”；最后一个超级管理员保护返回自己的提示；其他错误返回 500；`changeUsername` 不再解引用空账号 | `TestMySQLAccountErrorsAreNotAllReportedAsDuplicates`、`TestDuplicateKeyOnlyMatchesUniqueViolations` |
| CR-008 | 账本清理中 quiz 令牌和验证完成记录的保护条件改为主键查找，保留原比较条件，清理范围不变 | `TestMySQLLedgerRetentionVerificationGuards`；执行计划为单行主键查找 |
| CR-009 | 上传目录不再列出内容；API 拒绝默认或少于 32 字符的 `JWT_SECRET`；后台 Telegram 登录数据有效期 24 小时改为 1 小时，并从地址栏清除；前端返回 `nosniff`、`Referrer-Policy` 和只允许本站与 Telegram Web 嵌入的 `frame-ancestors` | `TestUploadsDoNotListDirectories`、`TestJWTSecretMustBeStrong`、`TestAdminTelegramLoginDataExpiresWithinAnHour`；用 serve 14.2.4 实测响应头 |

## 未修改及原因

- CR-002 方案 2（普通消息不按迟到处理）：生产迟到失败全部是成员变动和入群申请，
  且主要由并发投递引起。先观察 `max_connections=1` 的效果，失败仍持续时再评估。
- CR-006 并行预取：耗时主要是单次 AI 调用，排队很少；收益不足以抵消复杂度和额外 AI 调用。
- API `/metrics`：公网代理只转发 `/api`、`/webhook` 和 `/`，不可访问。
- 后台令牌存放在 localStorage：改用 Cookie 需要同时处理 CSRF，改动面大，不在本次范围。

## 部署与回滚

- 需要发布 API、Bot 和前端；没有数据库迁移，生产 `.env` 无需修改。
- Bot 启动时重新调用 `setWebhook`，`max_connections` 立即变为 1。
  回滚到旧版本时，旧代码的 `setWebhook` 不带该参数，恢复为 Telegram 默认值 40。
- 首次启动会替换遗留的固定占位密码，并写入 `settings` 标记，这是一次性数据变化。
  回滚不会恢复旧占位密码；这类账号原本就不应使用密码登录，可通过 Telegram 登录后在首登流程设置密码。
- 代码回滚使用 `git revert`；`settings` 中的标记行可以保留。
- 锁会话失效时服务会退出并由 Docker 重启。如果 MySQL 长时间不可用，容器会反复重启，这是预期行为。

## 验证结果

验证环境：Go 1.27.3 容器，隔离的 MySQL 8.4.6 测试库 `nmverify_integration`；前端在 Playwright 1.64.0 容器内断网运行。

| 检查 | 结果 |
| --- | --- |
| `go vet ./...` | 通过 |
| `go test -count=1 -p 1 ./...`，启用 MySQL | 18 个包全部通过 |
| `go test -race -count=1 -p 1`（api、bot、database、auth、config、web） | 通过 |
| `npm run build` | 通过 |
| Playwright 桌面和移动视口 | 84 项全部通过 |
| 前端响应头（serve 14.2.4，`/`、`/admin`、静态资源） | 三个响应头齐全，SPA 路由正常 |
| 账本清理执行计划（隔离库） | quiz 令牌和验证完成记录均为单行主键查找 |
| 锁名长度 | 所有命名空间加摘要不超过 MySQL 的 64 字符上限（最长的 `restriction` 正好 64） |
