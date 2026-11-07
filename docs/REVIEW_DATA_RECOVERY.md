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

## 验证边界

缓存回归使用同步屏障安排加载与失效的先后，不依赖随机调度。
管理员恢复测试在指定隔离数据库的一条连接上创建同名临时表，
关闭连接即可清除，不修改该数据库的持久业务表。
