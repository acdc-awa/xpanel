# XPanel

<div align="center">

**现代代理管理平台 —— 主控 - 节点 - 用户三层架构**  
*Go 1.27 + Vue 3.5 + Xray-core v26.11.9*

[![Go Version](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat&logo=go)](https://golang.org)
[![Vue Version](https://img.shields.io/badge/Vue-3.5+-4FC08D?style=flat&logo=vuedotjs)](https://vuejs.org)
[![Xray-core](https://img.shields.io/badge/Xray--core-v26.11.9-red?style=flat)](https://github.com/XTLS/Xray-core)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)

[项目简介](#项目简介) · [核心特性](#核心特性) · [界面预览](#界面预览) · [快速部署](#快速部署主控) · [接入节点](#接入节点) · [日常运维](#日常运维) · [本地开发](#本地开发) · [技术栈](#技术栈)

</div>

---

## 项目简介

**XPanel** 是一套自托管的现代代理管理平台：主控端负责 Web 管理、Xray 配置生成、订阅分发与多节点编排；节点端（Agent）托管 Xray-core 进程，通过 WSS 长连接接收配置下发、上报心跳与流量；用户凭订阅链接连接各接入点。

```
用户 ──TLS──▶ 自备反代（Caddy / Nginx：TLS 终止 + 域名/路径分流）
                   │ 127.0.0.1:18080 面板 / 18082 节点 WS / 6000 订阅
                   ▼
        ┌──────────────────────────────────────┐
        │  XPanel 主控（Docker）               │
        │  SPA + API │ 订阅服务 │ 节点 WS 网关 │
        └──────────────────┬───────────────────┘
                           │ WSS：心跳 / 流量上报 / 配置下发
                           ▼
        ┌──────────────────────────────────────┐
        │  XPanel-Node 节点（每台 VPS 一个）   │
        │  xray-agent + Xray-core v26.11.9     │
        └──────────────────────────────────────┘
```

> [!NOTE]
> 节点 Agent 托管在独立仓库 [XPanel-Node](https://github.com/acdc-awa/XPanel-Node)：二进制与安装脚本通过其 Releases 发布，跨仓库通信协议包 `pkg/protocol` 单源维护在节点仓库中，主控通过 `go.mod` 引入。

---

## 核心特性

- **多协议与传输**：支持 VLESS（TCP + REALITY / Vision；XHTTP 适配 CDN 与反代分流）、Hysteria 2（QUIC），以及承接任意 TCP/UDP 转发的四层直通（Tunnel）。
- **安全层四选一**：支持 `REALITY` / `TLS` / `VLESS Encryption` / `none`，支持托管自签 CA 与节点证书下发。
- **可视化拓扑编排**：拖拽画布管理链式出站与转发关系，支持直-弧-直动态避让、DAG 自动排版与布局持久化。
- **订阅与模板引擎**：支持 VLESS 链接与 Clash YAML 订阅，内置模板库与 `$PROXIES$` / `$FILTER_PROXIES(regex)` 规则注入。
- **计费与运营**：支持套餐与权限组管理、统一充值收银台（多支付渠道 + 礼品卡兑换）、订单与自动续费、到期退订、实时流量计费与超额熔断。
- **配置可靠性**：主控与节点双哈希配置对账、`-test` 金标准预校验、`.good` 配置自动回退，以及节点流量持久化发件箱（至少一次投递）。
- **安全基线**：JWT 密钥首启自动生成，初始管理员随机密码仅输出一次且首登强制改密；支持 TOTP 双因素认证、Cloudflare Turnstile 人机验证、登录防爆破与完整审计日志。
- **部署韧性**：支持面板域名与节点通信端点分离、Agent 多候选端点自动回退，出站可开启 PROXY Protocol v2 透传真实客户端 IP。

---

## 界面预览

> 全站支持浅色 / 深色双主题切换，以下展示均为深色模式脱敏演示数据。

### 管理端

**运维监控大盘** — 实时吞吐采样、30 天流量趋势、节点流量分布、在线实例监控与排行榜：

![管理端仪表盘](assets/screenshots/admin-dashboard.png)

**可视化路由拓扑** — 拖拽编排接入点、入站、链式出站与跨机中转关系：

![管理端路由拓扑图](assets/screenshots/admin-routing.png)

**服务器管理** — 集群在线状态、周期网卡流量进度、资产到期提醒与快捷运维操作：

![管理端服务器管理](assets/screenshots/admin-servers.png)

### 用户端

| 用户首页（流量进度、快捷订阅、节点可用性与公告） | 套餐选购（当前订阅与多档位套餐切换） |
| :---: | :---: |
| ![用户主页面](assets/screenshots/client-dashboard.png) | ![套餐选购页面](assets/screenshots/client-shop.png) |

---

## 快速部署（主控）

生产环境推荐使用 Docker Compose：Release 包包含后端二进制与前端构建产物，解压并修改配置即可启动，数据默认持久化在安装目录的 `data/`（SQLite + 定时备份）。TLS 终止与域名分流由前置反代承担（包内提供 `Caddyfile.reference`）。

### 1. 安装

```bash
# 在线一键安装（拉取最新 Release 并解压到当前目录）
curl -fsSL https://raw.githubusercontent.com/acdc-awa/xpanel/master/deploy/master/install.sh | bash

# 或下载 Release 压缩包后指定目录安装
bash install.sh --dir /opt/xray-panel
```

常用安装参数（完整列表可执行 `bash install.sh --help`）：

| 参数 | 说明 |
|---|---|
| `--dir <path>` | 指定安装目录 |
| `--version <tag>` | 锁定安装指定版本 |
| `--file <archive>` | 使用本地 Release 包离线安装 |
| `--mirror <url>` | 指定 GitHub 下载代理前缀 |
| `--fresh` | 全新覆盖安装（默认保留已有 `configs/`、`.env` 与 `data/`） |

> 重复执行安装脚本即可原地升级：仅替换二进制与前端产物（同步刷新编排模板），已有配置与数据保持不变。

### 2. 配置

编辑 `configs/config.yaml`（应用配置唯一入口），至少填写面板公网访问地址；JWT 密钥与管理员账密留空即可，首次启动会自动生成：

```yaml
app:
  env: prod
  public_url: https://panel.yourdomain.com
  # ws_public_url: wss://ws.yourdomain.com/node/ws   # 可选；缺省使用面板域名 + /node/ws
```

**服务端口速查**（默认仅绑定 `127.0.0.1`，如需对外网卡开放可在 `.env` 中设置 `BIND_ADDR=0.0.0.0`）：

| 端口 | 服务 | 说明 |
|---|---|---|
| `18080` | Web 面板 + API | SPA 前端、REST API，含 `/healthz`、`/readyz` |
| `18082` | 节点 WS 网关 | 节点长连接入口，路径 `/node/ws` |
| `6000` | 订阅服务 | 用户订阅下发端点（如 `/sub/<token>`） |

### 3. 启动

```bash
docker compose up -d
```

首次启动会自动构建运行时镜像。启动后控制台将输出**仅显示一次**的随机管理员密码，首次登录需强制修改密码。

### 4. 反向代理

可使用包内自带的 `Caddyfile.reference` 按域名/路径分流三个端口（注意 `/node/ws` 规则须先于默认面板反代匹配）：

```bash
docker run -d --name caddy -p 80:80 -p 443:443 \
  -v /opt/xray-panel/Caddyfile.reference:/etc/caddy/Caddyfile:ro \
  -v caddy-data:/data -v caddy-config:/config \
  -e SITE_ADDRESS=panel.yourdomain.com \
  -e SUB_SITE_ADDRESS=sub.yourdomain.com \
  caddy:2-alpine
```

> [!IMPORTANT]
> **真实 IP 透传配置**：面板仅采信来源命中 `app.trusted_proxies` 的 `X-Forwarded-For`（默认仅信任回环地址，不再直接信任 `CF-Connecting-IP` / `X-Real-IP`）。  
> 使用 Docker 部署时，流量来源通常是 Docker 网桥网关（常见为 `172.18.0.1`），务必将其加入 `trusted_proxies`；同时反代侧需使用真实对端 IP **覆盖**而非追加 `X-Forwarded-For`，否则限流与审计日志会将所有请求记为同一 IP。

---

## 接入节点

1. 登录管理后台，进入 **「服务器管理」→「新增服务器」**，填写服务器名称与公网地址；
2. 点击该服务器的 **「安装命令」** 复制一键指令；
3. 在目标 VPS 上以 `root` 身份执行：

```bash
bash <(curl -fsSL https://github.com/acdc-awa/XPanel-Node/releases/latest/download/install-agent.sh) \
  --master wss://panel.yourdomain.com/node/ws \
  --node-id 1 \
  --secret sec_xxxxxxxxxxxxxxxx
```

安装脚本会依据 Release 的 `checksums.txt` 强制校验 SHA-256，安装 `xray-agent` 与锁定的 Xray-core `v26.11.9`，注册 systemd 服务后自动上线。离线或代理下载可使用 `--agent-file` / `--agent-mirror` / `--agent-version`。

---

## 日常运维

**主控常用命令：**

```bash
# 重置管理员密码（默认重置首个管理员，可用 -email 指定账号）
docker compose exec master /app/master reset-admin
docker compose exec master /app/master reset-admin -password "MyNewPass2026#!"

# 升级面板：
# 方式 A：管理后台 →「系统设置 → 检查更新」（SHA-256 校验 + 自检 + 失败自动回滚）
# 方式 B：命令行重跑安装脚本
cd /opt/xray-panel && bash install.sh
```

**节点常用命令：**

```bash
xray-agent status      # 查看 Agent 与 Xray 运行状态及配置摘要
xray-agent restart     # 重启 Agent（联动重启 Xray）
xray-agent logs -n 100 # 查看最近 100 行日志
xray-agent upgrade     # 检查并升级 Agent
xray-agent uninstall   # 卸载服务与本地文件
```

> [!WARNING]
> **数据库版本兼容性红线**：主控数据库 Schema 带有版本校验（`DBSchemaVersion` / `DBMinCompatibleVersion`）。跨不兼容版本升级后，**不可仅回退二进制文件**，必须同时还原升级前的数据库备份（并清理 `panel.db-wal` / `panel.db-shm`）；面板内置「备份恢复」仅恢复业务数据，不降级 Schema。**跨版本升级前请务必先备份数据库。**

---

## 本地开发

环境要求：**Go 1.27+**、**Node.js 22+**。建议将主控与节点仓库置于同级目录并通过 `go work` 联动，修改 `agent/pkg/protocol` 后主控可立即生效（单独克隆本仓库亦可，`go.mod` 会拉取已发布的协议包）：

```bash
git clone https://github.com/acdc-awa/xpanel.git
git clone https://github.com/acdc-awa/XPanel-Node.git
go work init ./xpanel ./XPanel-Node
```

```bash
# 后端
go run ./cmd/master -config configs/config.example.yaml
go test -count=1 ./...
go build -o bin/master ./cmd/master

# 发版前验证（脱离 go.work，等价 Docker/CI 构建条件）
GOWORK=off go build ./...

# 前端（开发服务器端口 5173）
cd web && npm install && npm run dev
npm run typecheck
npm run build
```

---

## 技术栈

| 层次 | 技术选型 |
|---|---|
| 后端 | Go 1.27 + Gin，单二进制分发 |
| 持久层 | GORM + SQLite（WAL 模式，开发与生产同构） |
| 协议引擎 | Xray-core v26.11.9（锁定）：VLESS / Hysteria 2 / Tunnel |
| 前端 | Vue 3.5 + Vite + TypeScript + Pinia |
| UI 组件 | [@acdc-awa/cloudscape-vue](https://github.com/acdc-awa/cloudscape-vue)（Cloudscape Vue 组件库） |
| 拓扑画布 | `@vue-flow/core` |
| 安全认证 | JWT（HMAC-SHA256）+ Argon2id + TOTP |

---

## 许可证

本项目基于 [AGPL-3.0](LICENSE) 开源，Copyright (C) 2026 acdc-awa：无论以二进制还是网络服务形式提供给他人，均须以相同协议开放完整源码。捆绑的 Xray-core 遵循 MPL-2.0。如需商业授权，请联系作者。
