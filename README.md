<div align="center">

# nmVerify

**一站式 Telegram 入群验证与智能群组管理平台**

结合 Telegram Mini App 交互式入群审核、AI 上下文反垃圾审查、精细化消息管控与多群统一可视化后台，帮助社群管理员高效拦截广告号、机器人与恶意刷屏。

[![CI Verify](https://github.com/kj163kj/telegram_bot/actions/workflows/verify.yml/badge.svg)](https://github.com/kj163kj/telegram_bot/actions/workflows/verify.yml)
![Go](https://img.shields.io/badge/Backend-Go-00ADD8?logo=go&logoColor=white)
![React](https://img.shields.io/badge/Frontend-React%2018-61DAFB?logo=react&logoColor=1a1a1a)
![Telegram Mini App](https://img.shields.io/badge/Telegram-Mini%20App-26A5E4?logo=telegram&logoColor=white)
![Docker Compose](https://img.shields.io/badge/Deploy-Docker%20Compose-2496ED?logo=docker&logoColor=white)

[核心特性](#-核心特性) · [系统架构](#-系统架构) · [快速部署](#-快速部署docker-compose) · [界面预览](#-免部署界面预览) · [日常维护](#-升级与备份) · [安全特性](#-安全设计)

</div>

---

## ✨ 项目简介

**nmVerify** 是一套专为 Telegram 社群打造的自托管（Self-hosted）入群验证与群管系统。

新成员申请入群时，可通过 **Telegram Mini App** 或网页完成阅读群规、人机验证、题库随机作答及指定频道关注核验；入群后，系统继续提供 **AI 语义反垃圾**、**关键词/正则拦截与自动回复**、**19 类消息自动清理**、**加权防刷屏**、**定时宵禁/权限切换** 以及 **举报与申诉复核工单** 等完整治理能力。

所有功能均通过一套同时适配桌面端（三栏工作台）与移动端的 Web 管理后台集中配置，无需记忆复杂的机器人命令。

---

## 🚀 核心特性

### 🛡️ 交互式入群验证（Mini App & Web）
- **四种验证流程自由切换**：支持 `须知 + 人机验证 + 答题`、`须知 + 人机验证`、`仅人机验证` 与 `自动批准` 模式。
- **两种入群方式**：每个群可在「入群相关设置 → 入群方式」中选择 **Telegram 入群审批**（入群申请通过验证后批准）或 **进群后禁言验证**（不开启入群审批，新成员进群即被禁言，验证通过后解禁；未通过、超时或被管理员拒绝则移出群组，冷却期内不能再进群）。两种方式共用同一套验证、冷却与通知配置。
- **主流人机验证支持**：内置 **Cloudflare Turnstile**、**Google reCAPTCHA v3** 与 **hCaptcha**，可在后台切换；切换或修改密钥时须先用新配置完成一次验证，通过后才会保存并用于入群申请。
- **随机抽题题库**：支持全局默认题库与单群独立题库，自定义每次抽题数量、最低答对题数、验证有效期与失败冷却时间。
- **频道联动**。将超级群设为频道的[原生讨论组](https://core.telegram.org/api/discussion)。Telegram 自动转发并置顶频道新帖，群内对该帖的回复会出现在频道评论区。可在后台设置是否保留新帖的评论区和群内置顶，并在频道新帖下方添加自定义链接按钮。普通转发和评论仍按群规则处理。
- **强制关注核验**：可要求申请者先加入指定公开/私有频道或群组后再自动放行。
- **高度可定制文案**：支持 Markdown 格式入群须知，以及带自定义按钮与变量占位符的群内/私聊欢迎语。

### 🧠 AI 智能审查与精细化群管
- **AI 上下文反垃圾**：支持接入 **OpenAI** / **Anthropic** 兼容模型，结合最近群聊上下文与自定义规则提示词识别引流、诈骗与骚扰发言，支持自动处罚或转入人工复核。
  - **关键词筛选**：可设白名单（命中则跳过 AI）或黑名单（命中才送 AI）。匹配方式与关键词回复一致：关键词支持模糊 / 精准匹配，也可改用正则表达式，并可在后台试匹配。
- **关键词检测与自动回复**：支持普通关键词与正则表达式、模糊/精准匹配；命中后可执行警告、禁言、踢出、封禁，或发送支持 HTML / Markdown 与内联按钮的自动回复。
- **全面消息管控**：
  - **19 类消息自动删除**：按需清理入群系统消息、外部链接、贴纸、Premium 贴纸、语音、视频、转发、故事、外部引用、联系人卡片等。
  - **反马甲与长文限制**：一键拦截以频道身份发送的消息，按字数阈值自动清理并处罚超长刷屏文本。
  - **加权发言频率限制**：支持为文本、媒体、文件、语音、贴纸分别设置计分权重，在滑动时间窗口内精准识别并禁言刷屏账号。
- **定时权限限制**：支持按星期与时间段（可自定义时区）自动收紧或恢复群成员的发言、媒体、投票、链接预览等 14 项细分权限。
- **退群联动保护**：支持自定义退群提醒模板，并可开启退群后自动临时/永久封禁，防止恶意账号反复进退刷屏。
- **/dban 删除历史消息**：`/dban` 封禁并删除被回复的消息；`/dban 数字` 删除该用户在本群最近的对应条数消息；`/dban all` 删除其在本群的全部消息（单次最多 20000 条）。历史消息由「清理账号」读取、机器人通过 Bot API 删除，需要该账号已登录且在本群。
- **注销账号清理**：按群设定间隔，定期清除「已移除用户」列表和群成员中已注销的 Telegram 账号。由超级管理员在后台登录的 Telegram 用户账号（自行申请的 api_id / api_hash，设备显示为 iPad）只读取成员列表并找出已注销的账号，移出和解封由机器人通过 Bot API 执行。

### ⚖️ 群内指令与复核申诉闭环
- **完备的群管指令集**。内置 `/mute`、`/unmute`、`/warn`、`/unwarn`、`/ban`、`/dban`、`/kick`、`/unban` 与 `/report`（成员举报），每条指令均可独立配置可用角色与通知方式。`/dban` 仅通过回复消息触发，封禁发送者并删除被回复的消息，加数字或 `all` 可一并删除其历史消息。全部指令的用法见 [指令使用教程](docs/COMMANDS.md)。
- **统一工单与数据看板**：集中展示入群验证、群管处罚与 AI 审查统计趋势，内置 **复核、举报与申诉** 工单队列及异常任务追踪，所有处置全程留痕可审计。

### 🖥️ 多群统一后台与个性化体验
- **多方式安全登录**：支持 **账号密码**、**Passkey 通行密钥（WebAuthn 指纹/面容/硬件密钥）** 以及 **Telegram 官方登录 / Mini App 内免密登录**。
- **多群分级管理**：支持群组置顶与拖拽排序、单群独立继承或覆盖全局默认配置、批量配置预览与一键下发，以及新群接入审批（防拉群保护）。
- **品牌外观定制**：支持自定义站点名称、上传专属 Logo 与自定义网页字体，支持配置机器人群内通知定时自删。

---

## 🏗️ 系统架构

生产环境极其轻量，仅由 **3 个应用容器** 组成，直接复用你现有的 MySQL 数据库与 HTTPS 反向代理（如 Nginx、Caddy 或 1Panel OpenResty），无需额外部署 Redis 或消息队列：

```mermaid
flowchart LR
    User["Telegram 用户 / 管理员"] -->|"HTTPS"| Proxy["反向代理 (Nginx / Caddy / 1Panel)"]
    TG["Telegram 官方服务器"] -->|"HTTPS Webhook"| Proxy

    Proxy -->|"/ (静态页面)"| FE["telegram-verify-frontend (:80)"]
    Proxy -->|"/api/* (业务接口)"| API["telegram-verify-api (:8000)"]
    Proxy -->|"/webhook/* (机器人事件)"| BOT["telegram-verify-bot (:8443)"]

    API --> DB[("MySQL 8.0+")]
    BOT --> DB
    API -.->|"配置变更即时通知"| BOT
```

| 服务容器 | 默认宿主机回环端口 | 职责说明 |
| --- | --- | --- |
| `telegram-verify-frontend` | `127.0.0.1:28080` | 提供响应式管理后台与 Telegram Mini App 入群验证前端 |
| `telegram-verify-api` | `127.0.0.1:28000` | 处理后台管理、Passkey / Telegram 登录认证与验证答题接口 |
| `telegram-verify-bot` | `127.0.0.1:28443` | 接收 Telegram Webhook、按群并发调度群管规则与后台定时任务 |

---

## 📦 快速部署（Docker Compose）

### 前置准备
1. **Docker** 与 **Docker Compose v2**
2. **MySQL 8.0+** 数据库（已创建空库及对应账号）
3. **已解析的域名与 HTTPS 反向代理**（Telegram Webhook 与 Mini App 均强制要求 HTTPS）
4. 从 [@BotFather](https://t.me/BotFather) 创建的 **Telegram Bot Token**，以及任一人机验证服务（推荐免费的 [Cloudflare Turnstile](https://www.cloudflare.com/products/turnstile/)）的 Site Key 与 Secret Key

### 第 1 步：配置环境变量

克隆仓库并复制环境变量模板：

```bash
git clone https://github.com/kj163kj/telegram_bot.git
cd telegram_bot
cp .env.docker.example .env
```

编辑 `.env` 文件，填写核心数据库与安全密钥配置：

```env
# 至少 32 字节的高强度随机字符串（可用 openssl rand -hex 32 生成）
JWT_SECRET=请替换为至少32字节的随机密钥（少于 32 字节或保留默认值时 API 拒绝启动）

# 空数据库首次启动时自动创建的超级管理员账号（密码长度需为 16-72 字节）
INITIAL_ADMIN_USERNAME=admin
INITIAL_ADMIN_PASSWORD=请替换为16至72字节的强密码

# MySQL 连接信息
MYSQL_HOST=你的MySQL主机或容器名
MYSQL_PORT=3306
MYSQL_DATABASE=telegram_bot
MYSQL_USER=telegram_bot
MYSQL_PASSWORD=你的数据库密码

# Docker 外部网络名称（1Panel 环境保持默认 1panel-network 即可）
ONEPANEL_NETWORK=1panel-network
```

> [!TIP]
> **Bot Token、公开站点 URL、人机验证密钥与 AI API Key 无需写进 `.env`**。容器启动后，直接登录网页后台通过可视化向导填写即可，保存后立即生效。

### 第 2 步：启动容器服务

如果你使用的是 **1Panel**，外部网络 `1panel-network` 已默认存在；若为纯手动 Docker 环境，请先创建对应网络（并确保若使用容器化 MySQL 时处于同一网络）：

```bash
# 非 1Panel 环境首次部署时创建外部网络（已存在可跳过）
docker network inspect 1panel-network >/dev/null 2>&1 || docker network create 1panel-network

# 构建并后台启动三个服务容器
docker compose up -d --build --remove-orphans
docker compose ps
```

### 第 3 步：配置 HTTPS 反向代理

在你的反向代理（Nginx / Caddy / 1Panel 网站设置）中启用 HTTPS，并将以下路径转发至对应服务（请保留原始请求 URI）：

**方式 A：反向代理与本项目在同一 Docker 网络内（如 1Panel）**
```text
/          ->  http://telegram-verify-frontend:80
/api/      ->  http://telegram-verify-api:8000
/webhook/  ->  http://telegram-verify-bot:8443
```

**方式 B：宿主机反向代理转发至本地回环端口**
```text
/          ->  http://127.0.0.1:28080
/api/      ->  http://127.0.0.1:28000
/webhook/  ->  http://127.0.0.1:28443
```

**必须同步设置 `TRUSTED_PROXY_CIDRS`**：API 只信任来自这些地址的 `X-Forwarded-For`，并据此按真实客户端 IP 做登录与验证限流。
- 方式 A：填写反向代理容器的 IP（`docker inspect` 查看）。
- 方式 B：经 Docker 端口映射到达 API 的请求，来源地址是 Docker 网桥网关而不是 `127.0.0.1`，需要追加网关的 `/32` 地址，例如 `127.0.0.0/8,::1/128,172.18.0.1/32`（网关可用 `docker network inspect 1panel-network` 查看）。

漏配时所有请求会被当作同一个 IP：任何人连续输错密码都会让全部后台登录、全部验证用户一起被限流。不要填写 `0.0.0.0/0` 或整段网段，否则客户端可以伪造 IP。反向代理须用 `$proxy_add_x_forwarded_for` 或覆盖方式设置 `X-Forwarded-For`。

### 第 4 步：完成网页首次配置向导

1. 浏览器访问 `https://你的域名/admin`，使用 `.env` 中设置的 `INITIAL_ADMIN_USERNAME` 与 `INITIAL_ADMIN_PASSWORD` 登录。
2. 根据页面弹出的**首次配置向导**依次填入：
   - **Telegram Bot Token**
   - **公开站点地址**（例如 `https://verify.example.com`）
   - **人机验证密钥**（Turnstile / reCAPTCHA v3 / hCaptcha 的 Site Key 与 Secret）
3. 点击保存后，Bot 会自动向 Telegram 注册加密 Webhook 并开始工作。
4. 将机器人拉入你的 Telegram 群组（须为超级群组）并赋予**管理员权限**（管理群组、删除消息、封禁用户、邀请用户/审批入群请求），即可在后台「管理群」中看到该群并启用各项功能！入群方式默认是 **Telegram 入群审批**，需要在群组设置中开启**批准新成员（Approve new members）**；若选择 **进群后禁言验证**，则无需开启。
   - 进群后禁言验证不会处理管理员手动拉进群的成员，也不会处理通过入群申请进群的成员（入群申请仍按原流程验证）。如需让所有新成员都经过验证，请关闭普通成员的「添加成员」权限。

> 使用注销账号清理时：先在 https://my.telegram.org/apps 申请 api_id 与 api_hash，填入「总设置 → 系统配置 → Telegram API」（清理账号和本地 Bot API 共用），再由超级管理员在同一页的「清理账号」登录一个 Telegram 用户账号（建议使用专门的管理账号），把它加入要清理的群并设为管理员；再在群的「注销账号清理」中开启并设置间隔。执行清理时该账号只读取成员和已移除用户列表，登录会话加密保存在数据库中（密钥由 `JWT_SECRET` 派生，更换后需重新登录）。

#### 绑定频道与评论区

频道联动只用 Bot API。无需在后台登录「清理账号」，也无需为此配置用户 API 凭据。

1. 在 Telegram 客户端打开频道，进入「编辑 → 讨论」，选择目标超级群并确认。请先确认群聊历史适合向频道读者开放。若已开启加入频道验证，请关联同一频道。
2. 在后台「管理群 → 选择群组 → 频道联动」查看结果。打开页面或刷新时，Bot 通过 [getChat](https://core.telegram.org/bots/api#getchat) 读取当前关联的频道 ID。开启加入频道验证时，Bot 还须是验证频道的管理员。
3. 超级管理员可在此页开启「启用频道联动」。群管理员可以查看状态。开关默认关闭，Telegram 仍会自动转发、置顶并开启评论。换绑或解除关联请在 Telegram 中操作，随后刷新页面。设置按群组与频道分别保存，新频道不会继承其他频道的按钮。
4. 「联动设置 → 频道评论区」控制之后发布的新帖。总开关关闭时跟随 Telegram。开启联动后，默认保留评论。若确认关闭评论，Bot 会[删除新帖在本群中的自动转发副本](https://core.telegram.org/api/discussion)，频道原帖和历史消息保留。Bot 需要群内[删除消息权限](https://core.telegram.org/bots/api#deletemessage)。副本删除后无法恢复，重新开启仅对之后发布的帖子生效。评论关闭期间群内置顶暂停，频道原帖按钮仍可使用。
5. 「群内自动置顶」默认开启，保留 Telegram 的原生置顶。关闭此选项需要 Bot 有群内置顶权限，Bot 仅[取消对应新帖的置顶](https://core.telegram.org/bots/api#unpinchatmessage)，保留评论区和其他置顶。
6. 打开「自定义按钮」，填写按钮文字和跳转链接，选择每行数量并预览，点击「保存并开启」。支持最多 8 个按钮，每行 1 至 4 个，链接可用 `https://`、`http://` 和 `tg://`。Bot 须有频道编辑消息权限，才能[修改原帖下方的按钮](https://core.telegram.org/bots/api#editmessagereplymarkup)。关闭按钮会保留配置，删除全部按钮会同时关闭此项。

联动设置只处理保存后新发布的帖子。Bot 不扫描历史消息，不处理旧帖编辑，也不移除旧帖的按钮或置顶。Telegram 时间戳精确到秒，为避免误改旧帖，保存当秒的帖子也会跳过。相册、系统消息以及已有按钮的帖子不会被添加按钮。部署时会自动执行数据库迁移 `056_discussion_settings.sql` 和 `057_discussion_comments.sql`。

关闭加入频道验证时，联动独立生效。以后在「入群相关设置 → 加入频道」开启验证时，须使用同一频道并确认加入链接。私有频道请提供对应的邀请链接。修改全局默认值、恢复继承和批量操作也会检查最终生效的目标。若在 Telegram 客户端改绑导致目标不一致，机器人会暂停自动放行，请同步更新入群验证目标和加入链接。

> 本地 Bot API（可选）：填好「总设置 → 系统配置 → Telegram API」后开启「启用本地 Bot API」，机器人会在容器内运行 Telegram 官方的 Bot API 服务器，直连机器人所属的数据中心，不再绕经 api.telegram.org。停用后最长约 10 分钟收不到消息（官方服务器在机器人退出后 10 分钟内拒绝它重新登录）。

> 之后在「总设置 → 人机验证」切换验证码供应商或修改密钥时，后台会先用填入的配置弹出一次验证；服务端按入群申请的同一套规则（含公开站点地址的域名）核验通过后才保存，否则入群申请继续使用原配置。因此请通过公开站点地址打开后台进行修改。首次配置向导不需要这一步，初始化完成后也不能再通过向导修改已可用的人机验证配置。

---

## 👀 免部署界面预览

想在正式部署前先体验管理后台的完整界面与交互？仓库内置了一个**仅限本机回环访问**的零依赖预览服务（仅需 Python 3 与前端构建产物，无需 Go、MySQL 或 Docker）：

```bash
# 1. 构建前端静态资源（仅首次或修改前端后需要）
cd frontend && npm ci && npm run build && cd ..

# 2. 启动本地 Mock 预览服务
python tools/preview/preview_server.py --enable-demo-login --port 5173
```

打开浏览器访问 <http://127.0.0.1:5173/admin/login>，输入演示账号 `admin`、密码 `admin` 即可浏览全部后台功能页面。

> [!NOTE]
> 该预览脚本固定绑定 `127.0.0.1` 且打包时完全隔离在生产镜像之外，不会对线上部署造成任何影响。详情参见 [`tools/preview/README.md`](./tools/preview/README.md)。

---

## 🔄 升级与备份

### 升级版本
拉取最新代码后重新构建启动即可，内置数据库迁移会自动平滑补齐新增表与字段，不会破坏已有业务数据：

```bash
# 升级前请先备份 MySQL 数据库与上传资源卷
git pull
docker compose up -d --build --remove-orphans
```

### 数据持久化与注意事项
- **业务数据**：全部存储在外部 MySQL 数据库中，请通过数据库常规策略定期备份。
- **自定义外观文件**：后台上传的自定义 Logo 与字体保存在 Docker 命名卷 `appearance_uploads` 中。

> [!WARNING]
> 日常维护或重启时**切勿执行 `docker compose down -v`**，`-v` 参数会清空上传的自定义图标与字体卷。生产更新时若需强制使所有历史后台登录会话失效，可轮换 `.env` 中的 `JWT_SECRET`。

---

## 🔒 安全设计

- **拒绝弱口令默认启动**：空数据库初始化强制校验 16–72 字节强密码，无任何硬编码默认密码；登录接口内置按账号与来源 IP 的速率限制。
- **高强度身份认证**：原生支持 WebAuthn / Passkey 无密码硬件级登录，以及基于官方签名校验的 Telegram Login / Mini App 身份认证。
- **Webhook 签名鉴权**：自动启用 Telegram 官方 `X-Telegram-Bot-Api-Secret-Token` 校验（可自定义 `TELEGRAM_WEBHOOK_SECRET` 或由系统从 `JWT_SECRET` 自动派生），未授权请求在入队前直接拦截。
- **AI 出站防 SSRF 保护**：AI 审查请求只能通过 HTTPS `443` 端口访问公网地址，严禁访问内网与保留地址（域名解析结果同样校验）。默认不限制域名；如需限定，可在 `.env` 的 `AI_ALLOWED_HOSTS` 中填写允许的完整主机名（逗号分隔）。
- **本地端口隔离**：Docker Compose 暴露端口默认仅绑定 `127.0.0.1`，避免绕过反向代理直接暴露至公网。

---

## 🛠️ 参与开发与测试

欢迎提交 Issue 反馈问题或发起 Pull Request 参与改进！

<details>
<summary>点击展开本地开发、健康检查与自动化测试指南</summary>

### 目录结构

```text
├── frontend/          # React 18 + Vite 前端（管理后台与 Mini App 验证页）
├── go-backend/        # Go 后端源码（cmd/api 管理接口与 cmd/bot 机器人引擎）
├── tools/preview/     # 仅限本机的零依赖前端预览 Mock 服务
├── docs/              # 运维手册、恢复指南与设计归档文档
├── Dockerfile.go      # Go 后端多阶段构建镜像定义
└── docker-compose.yml # 生产环境编排配置
```

### 前端本地开发与 E2E 测试

```bash
cd frontend
npm ci
npm run dev        # 启动本地开发服务（默认仅监听 127.0.0.1）
npm run build      # 生产构建检查
npm run test:e2e   # 运行桌面端与移动端 Playwright 端到端测试
```

### 后端单元测试与竞态检查

后端使用 Go 1.27 构建：

```bash
cd go-backend
go test ./...
go vet ./...
go test -race ./internal/auth ./internal/bot ./internal/telegram
```

如需运行依赖真实 MySQL 的集成测试，请务必指向**新建的独立测试空库**（切勿连接生产或业务数据库，并保持 `-p 1` 串行执行）：

```bash
cd go-backend
NMVERIFY_RUN_MYSQL_TESTS=1 go test -p 1 -count=1 ./...
```

### 服务健康检查接口

- API 存活 / 就绪检查：`GET /api/health`、`GET /health`、`GET /health/ready`
- Bot 存活 / 就绪检查：`GET http://telegram-verify-bot:8443/health`、`GET http://telegram-verify-bot:8443/health/ready`

</details>

---

## 📄 许可协议

本项目源码公开，采用 [PolyForm Noncommercial License 1.0.0](LICENSE)，**禁止商用**：

- **可以**：个人使用、学习、自行搭建和修改；原版和修改版都可以分发，但同样只能用于非商业用途。
- **不可以**：任何商业用途，例如收费代搭建、出售源码或安装包、提供付费托管服务。
- **必须保留署名**：分发原版或修改版时，须附上许可协议全文或其链接，并保留下面这一行：

```text
Required Notice: Copyright 2026 kj163kj (https://github.com/kj163kj/telegram_bot)
```

以上只是摘要，以 [LICENSE](LICENSE) 原文为准。第三方依赖、MiSans 字体等第三方内容不在本协议范围内，按各自的许可使用。
