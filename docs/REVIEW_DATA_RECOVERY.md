# 数据升级与受控恢复：CR014、CR017、CR018

本说明不授权任何生产数据库变更。先在独立环境验证，保存可恢复备份，
由有权限的维护者审查具体账户或配置记录后执行。不要复制真实凭据到工单、
日志、SQL 脚本或版本库。

## CR014：缓存失效

`Delete`、`Clear` 和显式 `Set` 会废弃该键正在进行的加载。
后续请求使用新的加载标识，不等待旧任务；旧任务完成时不能发布其结果，
包括错误结果，而是重新读取当前缓存或重新加载。单个键失效不会废弃其他键的加载。

此机制不取消已经发出的 SQL 或外部请求，也不撤销已经基于旧配置启动的业务操作。
跨进程通知失败仍依赖现有 TTL 收敛。无需数据库迁移或手工清缓存。

## CR017：旧默认管理员的一次性恢复

如果尚未完成新增迁移，先确认迁移账号具有所需 DDL 权限。
生产 MySQL 开启 binlog 且 `log_bin_trust_function_creators=0` 时，
迁移 037 的触发器创建还需要管理员权限。本次发布用一次性管理员连接完成迁移，
再由原应用账号启动服务；未调整应用授权或全局 MySQL 安全设置。
具体执行和备份记录见 `PRODUCTION_RELEASE.md`。

正常启动不会用 `INITIAL_ADMIN_*` 覆盖已有账号，也不会重新激活正常禁用的账号。
空管理员表仍按现有规则要求显式初始化凭据，但已经消费过旧账号恢复授权的库
不能通过清空管理员表重用遗留初始化凭据。

如果仍使用默认弱凭据的旧 `admin` 是唯一可用超管，启动会返回明确错误并回滚
本次初始化事务，不再默默提交一个没有可用超管的状态。旧版已禁用该弱账号的库
也可使用下述恢复流程。应用继续拒绝默认弱密码登录。

恢复必须同时满足：

- 没有其他活动的 `super_admin`，并且存在仍保留默认弱密码哈希的旧 `admin`。
- 操作者为这次恢复显式设置 `NMVERIFY_RECOVER_LEGACY_ADMIN=1`。
- `INITIAL_ADMIN_USERNAME` 是数据库中从未占用的新用户名，包括大小写等价的名字。
- `INITIAL_ADMIN_PASSWORD` 是明确提供的 16–72 字节强密码。
- `settings.legacy_admin_recovery_completed` 尚未标记完成。

新账号、旧账号禁用、完成标记和 `admin_logs` 中的 `legacy_admin_recovery`
事件在同一个事务内提交。审计内容只有旧/新账号 ID，不包含密码或哈希。
后续启动不会重复创建账号；即使恢复开关和凭据遗留在环境中，也不会重新激活、
覆盖或重建后来被禁用/删除的替代账号。不要删除或改写恢复完成标记来绕过此限制。
存在正常可用超管时，尚未使用的恢复开关会被拒绝，要求移除误配的开关。

操作流程：

1. 在经批准的维护窗口停止 API/Bot 写入，备份数据库并验证隔离恢复；
   不停止数据库服务。确认这是旧弱账号迁移问题，而非正常账号被授权禁用。
2. 用只读 SQL 检查管理员状态和恢复记录。不要查询或输出 `password_hash`：

   ```sql
   SELECT id, username, role, active FROM admins ORDER BY id;
   SELECT `key`, value FROM settings
   WHERE `key` = 'legacy_admin_recovery_completed';
   SELECT id, event_type, result, details_json, created_at
   FROM admin_logs
   WHERE event_type = 'legacy_admin_recovery'
   ORDER BY id DESC;
   ```

3. 通过维护进程的安全环境输入准备新用户名和密码。恢复开关只传给本次独立启动，
   不写入长期 `.env` 或共享 Compose 配置。本仓库的 Compose 不自动转发该开关。
   已准备好这三个环境变量时，可以用下面的形式显式转发；命令不包含凭据值：

   ```sh
   docker compose run --rm --no-deps \
     -e NMVERIFY_RECOVER_LEGACY_ADMIN \
     -e INITIAL_ADMIN_USERNAME \
     -e INITIAL_ADMIN_PASSWORD api
   ```

   该命令执行正常 API 启动，不是自动退出的恢复命令。迁移和 bootstrap 成功后，
   从另一个维护终端只读核对完成标记、新超管及唯一恢复审计，再终止这个临时 API
   进程。不要在它仍运行时启动正式服务。
4. 移除维护进程中的恢复开关及临时凭据，按常规方式启动正式 API/Bot；
   登录核验新账号，确认旧账号保持禁用，正常账号凭据未变化。
5. 如果新账号后来被禁用/删除，或不存在旧默认弱账号，不能使用本流程解锁。
   应另行审查授权与备份，使用有记录的账号恢复程序。

## CR018：新升级按字节识别覆盖，已升级库只审计

当前迁移器的 `schema_migrations` 只保存版本号、文件名和执行时间，
没有 SQL 摘要校验。遇到已记录的版本会跳过，不会因为文件内容改变而重跑。
因此此次修改 018 的比较表达式只影响尚未执行 018 的库：
`CAST(g.value AS BINARY) <> CAST(s.value AS BINARY)` 能保留大小写、重音、
尾随空格以及 Unicode 组合形式不同的群组值。

不新增自动重分类历史数据的迁移。仅凭版本 18 的记录无法区分当时执行的是
旧比较表达式还是本次修正后的表达式，也无法判断用户后来是否主动恢复过继承。
**不得删除迁移记录重跑 018，不得按当前默认值与存储值的差异批量设置覆盖标记。**
合法继承行也会保留旧默认值，因此当前差异不是历史覆盖的充分证据。

以下审计 SQL 全部只读，不输出配置内容、密码、哈希或密钥。
建议先在隔离恢复副本执行，并将数据库名、备份时间和应用版本记录在审查单中。

```sql
SELECT version, name, applied_at
FROM schema_migrations
WHERE version = 18;

-- 候选清单，不代表这些行应当改成覆盖。
SELECT g.chat_id,
       g.`key`,
       g.is_override,
       (s.`key` IS NOT NULL) AS has_current_default,
       (g.value = s.value) AS equal_under_current_collation,
       OCTET_LENGTH(g.value) AS stored_bytes,
       OCTET_LENGTH(s.value) AS current_default_bytes
FROM group_settings AS g
LEFT JOIN settings AS s ON s.`key` = g.`key`
WHERE g.is_override = 0
  AND (s.`key` IS NULL
       OR CAST(g.value AS BINARY) <> CAST(s.value AS BINARY))
ORDER BY g.chat_id, g.`key`;
```

存在迁移 018 **之前**的可信备份时，将其恢复到隔离实例的
`backup_before_018` schema；下面的当前表也应来自待修复库的隔离副本。
该备份必须包含同一时间点的 `settings` 和 `group_settings`，不能混用不同时间备份。
如果实际恢复 schema 不同，先审查并替换标识符，再执行查询：

```sql
SELECT old_g.chat_id,
       old_g.`key`,
       g.is_override AS current_override,
       (old_s.`key` IS NULL) AS default_was_missing,
       (old_g.value = old_s.value) AS formerly_equal_under_collation,
       (CAST(g.value AS BINARY) = CAST(old_g.value AS BINARY))
           AS stored_value_unchanged_since_backup,
       OCTET_LENGTH(old_g.value) AS historical_group_bytes,
       OCTET_LENGTH(old_s.value) AS historical_default_bytes
FROM backup_before_018.group_settings AS old_g
LEFT JOIN backup_before_018.settings AS old_s
       ON old_s.`key` = old_g.`key`
JOIN group_settings AS g
     ON g.chat_id = old_g.chat_id AND g.`key` = old_g.`key`
WHERE g.is_override = 0
  AND (old_s.`key` IS NULL
       OR CAST(old_g.value AS BINARY) <> CAST(old_s.value AS BINARY))
ORDER BY old_g.chat_id, old_g.`key`;
```

逐项补偿流程：

1. 为每个候选保留备份来源、迁移时间、群 ID、配置键及相关变更记录。
   历史字节差异只能证明备份时存在差异，不能证明今天仍应覆盖。
2. 核对备份之后的配置变更和群负责人意图，尤其是“恢复默认/继承”的操作。
   没有足够证据时保留现状并标记待人工确认，不自动推断。
3. 在隔离副本中重放拟修复的单项配置，验证其有效值与业务效果；
   受控查看历史配置内容，不将其写入审计 SQL 输出或公开报告。
4. 批准后通过现有版本化群组配置 API 提交**明确的单项值**，
   带刚读取的 `expected_version`，使事务同时维护覆盖标记和配置版本，
   并使用既有缓存失效通知。遇到版本冲突重新审查，不能强制覆盖。
   不使用只改 `is_override`、不更新版本且不失效缓存的裸 SQL。
5. 记录操作人、批准依据、前后版本及验证结果。回滚也使用版本化 API；
   恢复原来的继承关系时显式选择 `inherit`，不要将旧默认值固化为覆盖。

## 验证边界

缓存回归使用同步屏障安排加载与失效的先后，不依赖随机调度。
管理员恢复测试在指定隔离数据库的一条连接上创建同名临时表，
关闭连接即可清除，不修改该数据库的持久业务表。
018 回归同样在连接内临时表上执行嵌入式迁移的 DDL/DML 和生产使用的版本跳过逻辑，
验证字节差异及已执行版本不重放。新测试仅接受显式指定的 `review_` 开头数据库
或 CI 的 `nmverify_integration`。

完整 MySQL 测试中的 `TestMySQLDuplicateDurationPreservesOverrides` 会另外创建并清理
一个带测试前缀的临时 schema，因此全量测试必须使用可丢弃的独立 MySQL 实例，
不能仅修改业务实例的默认数据库名就直接运行。按 README 和 CI 使用 `-p 1`
串行运行，避免不同测试包相互改写全局配置。

代码回归不会执行生产恢复、历史补偿或真实备份审计；这些操作仍按上文逐项核实。
