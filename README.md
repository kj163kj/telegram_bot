# nmVerify Telegram 群管理与入群验证

后端使用 Go 1.27.3 构建。生产 Compose 仅运行三个容器：

- `telegram-verify-api`：后台管理、Passkey、Telegram 登录和 Mini App 验证 API
- `telegram-verify-bot`：Telegram webhook、群管理业务和后台任务
- `telegram-verify-frontend`：现有管理后台与验证前端

MySQL 和反向代理继续使用 1Panel 已有服务。项目只部署上述三个容器，不额外部署数据库、缓存、消息队列或反向代理容器。

## 1Panel 部署

确认 1Panel Docker 网络存在：

```bash
docker network inspect 1panel-network
```

创建环境文件：

```bash
cp .env.docker.example .env
```

必须填写：

```env
JWT_SECRET=至少 32 字节的随机字符串
MYSQL_HOST=1Panel-MySQL-容器名
MYSQL_PORT=3306
MYSQL_DATABASE=telegram_bot
MYSQL_USER=telegram_bot
MYSQL_PASSWORD=数据库密码
ONEPANEL_NETWORK=1panel-network
```

Bot Token、站点 URL、Captcha 参数和 AI Key 不写在 `.env`，首次登录后台后直接配置。空数据库首次启动会创建所有表和迁移记录，并初始化：

```text
INITIAL_ADMIN_USERNAME=admin
INITIAL_ADMIN_PASSWORD=自行生成的随机密码（16-72 字节）
```

空数据库必须显式配置以上环境变量后才能启动，不再提供默认密码。已有数据库启动时会自动禁用仍使用 `admin / 123456` 的旧账号；管理员列表保留该账号供审计。

密码登录按账号及连接来源限制为每分钟 10 次尝试。生产更新时建议轮换 `JWT_SECRET`，使旧后台会话失效。

AI 出站请求只允许 HTTPS 443 端口，拒绝内网、保留地址、重定向及带查询参数的 URL。默认允许 `api.openai.com,api.anthropic.com`；使用自定义服务时在 `.env` 的 `AI_ALLOWED_HOSTS` 中填写逗号分隔的完整主机名（不支持通配符）。现有数据库内的模型也受出站校验保护。

Telegram webhook 使用官方 `secret_token` / `X-Telegram-Bot-Api-Secret-Token` 认证。`TELEGRAM_WEBHOOK_SECRET` 可配置为 32-256 位随机字母数字及 `_`、`-`；留空时从至少 32 字节的 `JWT_SECRET` 派生独立密钥。未认证请求在解析和入队前即被拒绝。

启动服务：

```bash
docker compose config
docker compose up -d --build --remove-orphans
docker compose ps
```

默认宿主机端口：

```env
API_PORT=28000
BOT_PORT=28443
FRONTEND_PORT=28080
```

这些端口只绑定 `127.0.0.1`。容器内部端口分别为 API `8000`、Bot `8443`、前端 `80`。

## 反向代理

1Panel 网站使用 HTTPS，并保留原始 URI：

```text
/          -> http://telegram-verify-frontend:80
/api/      -> http://telegram-verify-api:8000
/webhook/  -> http://telegram-verify-bot:8443
```

无法通过容器名访问时，使用宿主机回环端口：

```text
/          -> http://127.0.0.1:28080
/api/      -> http://127.0.0.1:28000
/webhook/  -> http://127.0.0.1:28443
```

健康检查：

```text
GET /api/health
GET /health
GET telegram-verify-bot:8443/health
```

`/metrics` 仅供容器网络和本机监控使用。`pprof` 默认关闭，需要临时诊断时设置 `ENABLE_PPROF=true`，诊断完成后立即关闭。

## 数据兼容

Go 服务沿用现有 MySQL 表、管理员、Passkey、题库、验证 token、群组设置、CF 参数和 AI Key。嵌入式迁移只增加兼容表、字段和索引，不删除或重命名已有业务列。

Telegram Update 先持久化到 `telegram_update_queue`，再按 chat 分片处理：同群严格有序，不同群并行。永久 Telegram 400 不重试，429 遵循 `retry_after`，网络和 5xx 最多重试 8 次，失败后进入 `failed` 状态。完成与失败记录默认保留 24 小时用于去重和排查。

API 修改配置后会调用 Bot 的内部缓存失效接口；`INTERNAL_API_TOKEN` 留空时，两个服务会从 `JWT_SECRET` 派生同一个内部令牌。即使内部调用暂时失败，配置也会在 `CONFIG_CACHE_TTL` 到期后自动收敛。

后台任务包括消息自删、验证超时、定时限制和 Telegram 管理员同步。任务使用 MySQL 行锁、lease 或命名锁避免多实例重复执行。

## 验证与测试

构建镜像时会运行 Go 测试；依赖 MySQL 的集成用例默认跳过，需按下文单独启用：

```bash
docker build -f Dockerfile.go -t nmverify-go .
```

本地使用 Go 1.27.3，与生产镜像和 CI 保持一致：

```bash
cd go-backend
go test ./...
go vet ./...
go test -race ./internal/auth ./internal/bot ./internal/telegram
go test -bench=. ./internal/bot
```

MySQL 集成测试必须使用隔离数据库：

```bash
NMVERIFY_RUN_MYSQL_TESTS=1 go test -p 1 -count=1 ./...
```

每次集成测试使用新建的独立测试数据库（名称以 `review_` 开头，或 CI 的
`nmverify_integration`），并显式设置 `MYSQL_HOST`、`MYSQL_PORT`、
`MYSQL_USER`、`MYSQL_PASSWORD` 和 `MYSQL_DATABASE`，不要使用业务数据库。
同一次运行中的测试包会修改全局设置，必须保留 `-p 1`；并行运行不同工作树时，
分别使用不同的测试数据库。默认 `go test ./...` 未启用 MySQL 测试时不受此限制。
前端开发服务默认仅监听 `127.0.0.1`；确需局域网调试时再显式指定 `--host`。

### 后台前端预览（本地）

没有 Go / MySQL / Docker 运行时也想查看管理后台界面时，可用仅限本地的预览工具：

```bash
python tools/preview/preview_server.py --enable-demo-login
# 打开 http://127.0.0.1:5173/admin/login ，账号密码均为 admin
```

该工具只绑定 `127.0.0.1`，演示登录默认关闭（需显式 `--enable-demo-login`），
且不进入任何生产镜像。详见 `tools/preview/README.md`。
`admin / admin` **仅用于本地预览，切勿在生产环境启用**；生产管理员仍由
`INITIAL_ADMIN_PASSWORD`（16-72 字节，无默认值）初始化。

## 更新与备份

更新前备份 1Panel MySQL 数据库和 `appearance_uploads` Volume，然后执行：

```bash
docker compose up -d --build --remove-orphans
docker compose logs --tail=200 api bot
```

不要对生产项目执行 `docker compose down -v`，否则会删除上传文件 Volume。数据库数据由 1Panel MySQL 独立持久化和备份。
