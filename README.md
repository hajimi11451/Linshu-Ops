# Linshu-Ops v2 — 极轻 AI 服务器监控与项目日志诊断平台

> 单二进制 · 内嵌 Vue 3 · 零数据库依赖（纯 Go SQLite） · DeepSeek 4.1 驱动 · 专为树莓派 / HomeNAS / 低配 VPS 多机运维打造

Linshu-Ops v2 将原 Java Spring Boot + MySQL 8 架构彻底重构为 **Go + SQLite + Vue 3 单文件部署**（旧版源码已通过 Git Tag `v1-legacy` 完整归档）：
- **极致轻量**：运行时内存仅 **~20–35 MiB**，无需安装 JRE、Node.js、MySQL 或 Docker，一个 ~18MB 的静态二进制即可运行全部前后端功能。
- **免装客户端（Agentless）**：纯 SSH 并发采集多台 Linux 服务器指标，支持自定义端口（`IP:Port`）、密码及 **SSH 私钥** 登录，凭据采用 **AES-256-GCM** 加密存储。
- **项目日志即看即析**：原生支持三类日志源——普通文件路径（`/var/log/nginx/error.log`）、**Docker 容器日志**（`docker:<容器名>`）、**systemd 服务日志**（`systemd:<服务名>`）；支持关键词过滤在线实时查看，以及一键调用 **DeepSeek 4.1（`deepseek-flash`）** 根因分析。
- **省 Token 巡检**：后台定时巡检内置 **SHA-256 日志内容哈希去重**，日志无新增变化时自动跳过 AI 调用。
- **轻量 ReAct AgentLoop + 按需 OpenCode 双引擎**：
  - 默认「原生轻量」模式常驻仅 **~11 MiB**；复杂排障可一键切至 **OpenCode v2 按需引擎**（空闲 10 分钟自动退出释放内存，带 RSS 上限熔断，零长驻内存泄漏）。
  - **每台服务器独立工作目录与会话隔离**：所有服务器按 `(userId, serverIp)` 分配独立工作目录（含自动同步的 `AGENTS.md` 与可写专属 `notes/` 排障笔记），并通过 Go 内置 localhost MCP 网关 + OpenCode 运行时 `_meta["ai.opencode/sessionID"]` 硬绑定，模型完全接触不到 SSH 密码/私钥且无法跨机越权。
  - **双审批策略（「人工判断 / 全部放行」）**：默认「人工判断」下所有变更与高危命令均需一次性审批确认；切至「全部放行」后常规重启与维护自动放行，但仍强制拦截 `rm -rf /`、`mkfs`、`dd of=/dev/`、停 `sshd` 等毁灭性系统命令。
- **多通道告警**：支持 **QQ（OneBot v11 HTTP）**、**SMTP 邮件** 与 **Webhook** 高危告警推送与冷却防刷屏。

---

## 技术栈

| 层级 | 技术选型 |
|------|----------|
| 后端语言 | Go 1.26（零外部 Web 框架，纯标准库 `net/http` + `gorilla/websocket`） |
| 数据存储 | Pure-Go SQLite（`modernc.org/sqlite`，支持 `CGO_ENABLED=0` 跨平台静态交叉编译） |
| SSH 引擎 | `golang.org/x/crypto/ssh`（并发工作池 + 单命令合并采集 + 私钥/密码/sudo） |
| 安全认证 | HS256 JWT（HttpOnly Cookie） + BCrypt + AES-256-GCM SSH 凭据加密 |
| AI 模型 | **DeepSeek 官方 API 4.1**（`https://api.deepseek.com`，默认 `deepseek-flash`，兼容所有 OpenAI 接口） |
| 前端界面 | Vue 3 + Vite 6 + Element Plus + Tailwind CSS 4 + ECharts 5（通过 `go:embed` 内嵌进二进制） |

---

## 目录结构

```text
Linshu-Ops/
├── cmd/linshu-ops/          # 服务入口（优雅停机、后台调度）
├── internal/
│   ├── agent/               # 轻量 ReAct AgentLoop 与高危命令安全护栏
│   ├── config/              # .env / 环境变量加载
│   ├── crypto/              # AES-256-GCM 凭据加密 & HS256 JWT
│   ├── diagnosis/           # 日志自动发现、文件/Docker/systemd 实时读取、哈希去重巡检
│   ├── llm/                 # DeepSeek 4.1 OpenAI 兼容客户端与外置 RAG 知识库
│   ├── monitor/             # 有界并发单命令 SSH 指标采集（含 ARM mmcblk）与健康评分
│   ├── notify/              # QQ(OneBot v11) / SMTP 邮件 / Webhook 告警分发
│   ├── server/              # REST API、WebSocket 处理器、JWT 鉴权、SPA 静态托管
│   ├── sshclient/           # 密码 / 私钥 / 自定义端口 / sudo -S 原生 SSH 封装
│   └── store/               # Pure-Go SQLite 持久化与自动建表迁移
├── web/                     # go:embed 嵌入 front 构建产物
├── front/                   # Vue 3 重构版运维控制台源码
├── deploy/                  # .env.example、systemd 服务单元、RAG 种子文件
└── Makefile                 # 一键构建、测试与 ARM64/AMD64 交叉编译
```

---

## 快速开始

### 1. 准备配置

```bash
cp deploy/.env.example .env
```

编辑 `.env`，至少填写 `JWT_SECRET`、`ENCRYPTION_KEY` 与 DeepSeek 官方 API Key：

```env
SERVER_PORT=9003
DB_PATH=./data/linshu.db
RAG_FILE_PATH=./data/info.md

LLM_BASE_URL=https://api.deepseek.com
LLM_API_KEY=sk-your-deepseek-api-key
LLM_MODEL=deepseek-flash
```

### 2. 编译与运行

```bash
# 运行全部单元测试
go test -v ./...

# 本地一键构建前端 + Go 单二进制
make all
./bin/linshu-ops
```

浏览器访问 `http://localhost:9003`，注册账号即可使用。

### 3. 交叉编译部署到树莓派 / HomeNAS (ARM64)

```bash
# 在任意开发机直接产出 ARM64 静态可执行文件（零依赖）
make build-linux-arm64
```

将 `bin/linshu-ops-linux-arm64`、`deploy/.env.example` 与 `deploy/linshu-ops.service` 部署至目标机（如 `/mnt/storage/workspace/linshu-ops/`），启用 systemd 即可：

```bash
sudo cp deploy/linshu-ops.service /etc/systemd/system/linshu-ops.service
sudo systemctl daemon-reload
sudo systemctl enable --now linshu-ops
```

---

## 项目日志源格式说明

在「日志与诊断」页面添加监控或查看日志时，「日志路径」字段支持以下 3 种格式：

| 类型 | 格式示例 | 底层采集方式 |
|------|----------|--------------|
| 普通日志文件 | `/var/log/nginx/error.log` | `tail -n <N> <path>` |
| Docker 容器日志 | `docker:snowluma` | `docker logs --tail <N> <container>` |
| Systemd 服务日志 | `systemd:astrbot` | `journalctl -u <unit> -n <N> --no-pager` |

---

## 历史版本

原 Java 17 (Spring Boot 3 + MySQL 8) 实现已保留在 Git 标签 [`v1-legacy`](../../releases/tag/v1-legacy)。
