# 后台前端预览（PREVIEW ONLY）

本地预览管理后台前端，用于在没有 Go / MySQL / Docker 运行时的机器上查看界面。
它把已构建好的 `frontend/dist` 静态资源和一套**内存 mock** 的 `/api` 接口一起提供出来。

> [!WARNING]
> 这是**仅限本地预览**的工具，**绝不能用于生产环境**。

## 生产安全保证

- **只在回环地址监听**：socket 固定绑定 `127.0.0.1`，无法从外部网络访问。
- **演示登录默认关闭**：`admin` / `admin` 只有在显式传入 `--enable-demo-login`
  （或设置 `NMVERIFY_PREVIEW=1`）时才生效，否则登录接口直接返回 `403`。
- **不进入任何生产产物**：
  - `docker-compose.yml` 未引用本工具；
  - `Dockerfile.go` 只 `COPY go-backend/`；
  - `frontend/Dockerfile` 只 `COPY src/ public/ index.html vite.config.js`。
  因此生产镜像里**不存在**这个目录，也不存在演示账号。
- 后端真实管理员初始化仍走 `INITIAL_ADMIN_PASSWORD`（16-72 字节，无默认值），
  与本预览工具完全无关。

## 运行

前置：本机已安装 Python 3，且 `frontend/dist` 已存在（`cd frontend && npm run build` 生成）。

```bash
# 启用预览演示登录（账号密码均为 admin）
python tools/preview/preview_server.py --enable-demo-login

# 自定义端口
python tools/preview/preview_server.py --enable-demo-login --port 5173

# 需要时自定义演示账号
python tools/preview/preview_server.py --enable-demo-login --username admin --password admin
```

启动后打开：<http://127.0.0.1:5173/admin/login>

| 项 | 值 |
| --- | --- |
| 演示账号 | `admin` |
| 演示密码 | `admin`（**仅预览**） |
| 监听地址 | `127.0.0.1:5173`（仅本机） |

按 `Ctrl+C` 停止。

## 说明

- mock 数据是只读空数据（空题库、空日志、两个示例群），写入请求会返回成功但不落盘。
- 预演界面会正常拉取所有管理接口并渲染；仅当某个接口未覆盖时返回空的结构化数据，
  以保证 SPA 不崩溃。
