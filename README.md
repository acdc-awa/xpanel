# XPanel

<div align="center">

**自托管 Xray 代理管理平台**

[![Go Version](https://img.shields.io/badge/Go-1.27+-00ADD8?style=flat&logo=go)](https://go.dev)
[![Vue Version](https://img.shields.io/badge/Vue-3.5+-4FC08D?style=flat&logo=vuedotjs)](https://vuejs.org)
[![Xray-core](https://img.shields.io/badge/Xray--core-v26.11.9-red?style=flat)](https://github.com/XTLS/Xray-core)
[![License: AGPL v3](https://img.shields.io/badge/License-AGPL_v3-blue.svg)](LICENSE)

[架构概览](#架构概览) ｜ [核心特性](#核心特性) ｜ [界面预览](#界面预览) ｜ [快速部署](#快速部署) ｜ [接入服务器](#接入服务器) ｜ [日常运维](#日常运维) ｜ [本地开发](#本地开发) ｜ [技术栈](#技术栈)

</div>

---

## 架构概览

**XPanel** 采用主控与被控分离的三层架构：主控端提供 Web 管理界面、Xray 配置生成、订阅分发与跨机路由编排；被控端（[XPanel-Node](https://github.com/acdc-awa/XPanel-Node)）部署于各台代理服务器并托管 `Xray-core` 进程，通过 WSS 长连接接收配置下发、同步用户与证书，同时上报状态心跳与流量统计；终端用户通过订阅地址连接授权的接入点。

```text
          管理员 / 终端用户
                  │  :18080 面板 / :6000 订阅 (可前置反代 HTTPS)
                  ▼
┌────────────────────────────────────┐
│  XPanel 主控 (Docker)              │
│  SPA + API │ 订阅服务 │ Agent 网关  │
└─────────────────┬──────────────────┘
                  │  :18082 WS / WSS
                  │  配置下发 / 心跳与流量上报
                  ▼
┌────────────────────────────────────┐
│  XPanel-Node (各台代理服务器)       │
│  xray-agent + Xray-core v26.11.9   │
└────────────────────────────────────┘
```

---

## 核心特性

- **多协议与传输安全**：支持 VLESS（TCP / XHTTP）、Hysteria 2（QUIC）及 TCP/UDP 转发（Tunnel）；传输层支持 `TLS`、`REALITY`、`VLESS Encryption` 与明文传输，内置自签 CA 与服务端证书自动下发。
- **可视化路由编排**：基于画布编排接入点、入站与跨机链式出站，支持 DAG 自动排版与布局持久化
- **订阅分发与模板**：支持输出 Clash（mihomo）YAML 订阅，内置订阅模板库与按正则过滤的节点规则注入。
- **商业化与运营**：涵盖套餐管理、权限组白名单、多支付渠道收银台、礼品卡兑换、邀请码、自动续费、流量倍率计费及超额熔断。
- **配置与计费可靠性**：配置下发前经 `xray -test` 静态校验，Agent 侧启动失败自动回滚至上一可用配置，并与主控保持磁盘/运行双哈希对齐；节点流量经本地持久化发件箱确认投递，网络抖动不丢账。
- **安全与隔离部署**：支持 TOTP 两步验证、Cloudflare Turnstile 人机验证、接口限流及操作审计日志；面板域名、订阅域名与 Agent 通信端点可独立分离部署。

---

## 界面预览

### 管理端

**仪表盘**

![管理端仪表盘](assets/screenshots/admin-dashboard.png)

**路由管理（拓扑视图）**

![管理端路由拓扑图](assets/screenshots/admin-routing.png)

**服务器管理**

![管理端服务器管理](assets/screenshots/admin-servers.png)

### 用户端

| 首页 | 商店 |
| :---: | :---: |
| ![用户首页](assets/screenshots/client-dashboard.png) | ![用户商店](assets/screenshots/client-shop.png) |

---

## 快速部署

生产环境推荐使用 Docker Compose 部署主控。Release 包已包含后端二进制、前端构建产物与编排文件，TLS 终止与域名/路径分流由前置反向代理承担。

### 1. 安装

```bash
# 在线安装至指定目录（缺省 --dir 时解压至当前目录）
curl -fsSL https://raw.githubusercontent.com/acdc-awa/xpanel/master/deploy/master/install.sh | bash -s -- --dir /opt/xray-panel

# 离线安装（使用本地已下载的 Release 归档包）
bash install.sh --dir /opt/xray-panel --file ./xpanel-master-linux-amd64.tar.gz
```

常用参数（完整选项见 `bash install.sh --help`）：

| 参数 | 说明 |
|---|---|
| `--dir <path>` | 指定安装目录 |
| `--version <tag>` | 安装指定版本（默认拉取最新 Release） |
| `--file <archive>` | 使用本地归档包离线安装 |
| `--mirror <url>` | 指定 GitHub 下载代理前缀 |
| `--fresh` | 全新覆盖安装（默认保留已有 `configs/`、`.env` 与 `data/`） |

### 2. 配置

`configs/config.yaml` 是应用配置的唯一入口（`.env` 仅承载 Docker Compose 宿主机端口映射与 `BIND_ADDR`）。首次部署至少配置面板公网访问地址：

```yaml
app:
  env: prod
  public_url: https://panel.example.com
  # ws_public_url: wss://ws.example.com/node/ws   # 可选；缺省复用 public_url 域名 + /node/ws
```

主控监听端口（默认仅绑定宿主机 `127.0.0.1`）：

| 端口 | 服务 | 说明 |
|---|---|---|
| `18080` | Web 面板 + API | SPA 前端、REST API 及 `/healthz`、`/readyz` 探针 |
| `18082` | Agent WS 网关 | 被控端长连接入口，固定路径 `/node/ws` |
| `6000` | 订阅服务 | 独立订阅分发端口 |

### 3. 启动

```bash
cd /opt/xray-panel
docker compose up -d
docker compose logs master
```

首次启动会自动生成 JWT 密钥与初始管理员账号（`admin@panel.local`），随机密码**仅在日志中输出一次**，首次登录须修改密码。

### 4. 配置反向代理

主控不内置 TLS，生产环境可使用任意反向代理（Nginx、Caddy等）终结 HTTPS 并按以下规则分流：

- 面板域名 `/node/ws` → `127.0.0.1:18082`（开启 WebSocket 升级，且**匹配优先级高于 `/` 默认路由**）
- 面板域名其余路径 `/` → `127.0.0.1:18080`
- 订阅独立域名（可选） → `127.0.0.1:6000`

<details>
<summary><b>Nginx 配置示例</b></summary>

```nginx
# 面板与 Agent WS 网关
server {
    listen 443 ssl;
    server_name panel.example.com;

    ssl_certificate     /path/to/fullchain.pem;
    ssl_certificate_key /path/to/privkey.pem;

    client_max_body_size 64m;

    # Agent WebSocket 网关（精确匹配，优先于 /）
    location = /node/ws {
        proxy_pass http://127.0.0.1:18082;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header CF-Connecting-IP "";
        proxy_read_timeout 300s;
        proxy_send_timeout 300s;
    }

    # Web 面板 + REST API
    location / {
        proxy_pass http://127.0.0.1:18080;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header CF-Connecting-IP "";
    }
}

# 独立订阅域名（可选）
server {
    listen 443 ssl;
    server_name sub.example.com;

    ssl_certificate     /path/to/sub_fullchain.pem;
    ssl_certificate_key /path/to/sub_privkey.pem;

    location / {
        proxy_pass http://127.0.0.1:6000;
        proxy_http_version 1.1;
        proxy_set_header Host $host;
        proxy_set_header X-Forwarded-For $remote_addr;
        proxy_set_header CF-Connecting-IP "";
    }
}
```

</details>

<details>
<summary><b>Caddy 配置示例</b>（安装目录内附带 <code>Caddyfile.reference</code>）</summary>

```caddyfile
panel.example.com {
    encode zstd gzip

    @ws path /node/ws
    handle @ws {
        reverse_proxy 127.0.0.1:18082 {
            header_up X-Forwarded-For {remote_host}
            header_up -CF-Connecting-IP
        }
    }

    handle {
        reverse_proxy 127.0.0.1:18080 {
            header_up X-Forwarded-For {remote_host}
            header_up -CF-Connecting-IP
        }
    }
}

# 独立订阅域名（可选）
sub.example.com {
    encode zstd gzip
    reverse_proxy 127.0.0.1:6000 {
        header_up X-Forwarded-For {remote_host}
        header_up -CF-Connecting-IP
    }
}
```

若以 Docker 容器运行 Caddy 且直接挂载 `Caddyfile.reference`，因模板上游指向 `127.0.0.1`，需添加 `--network host` 共享宿主机网络（或将上游改为宿主机可达地址）：

```bash
docker run -d --name caddy --network host \
  -v /opt/xray-panel/Caddyfile.reference:/etc/caddy/Caddyfile:ro \
  -v caddy-data:/data -v caddy-config:/config \
  -e SITE_ADDRESS=panel.example.com \
  -e SUB_SITE_ADDRESS=sub.example.com \
  caddy:2-alpine
```

</details>

> [!IMPORTANT]
> **真实客户端 IP 透传**：主控仅在 TCP 直连对端命中 `app.trusted_proxies` 时才采信 `X-Forwarded-For`（默认仅信任 `127.0.0.1/32` 与 `::1/128`）。  
> - 反向代理侧须以真实对端 IP **覆盖** `X-Forwarded-For`（例如 Nginx 使用 `$remote_addr` 而非 `$proxy_add_x_forwarded_for`），防止客户端伪造请求头绕过限流；  
> - 若反向代理通过 Docker 桥接网络访问主控，连接来源通常为网桥网关（如 `172.18.0.1`），请将该地址加入 `configs/config.yaml` 的 `app.trusted_proxies`，否则所有请求会被识别为同一网关 IP。

---

## 接入服务器

1. 登录管理后台，前往 **「服务器管理」→「新增服务器」**，填写服务器名称与公网地址；
2. 点击服务器卡片上的 **「安装命令」** 复制部署指令；
3. 在目标 Linux 服务器上以 `root` 权限执行：

```bash
bash <(curl -fsSL https://github.com/acdc-awa/XPanel-Node/releases/latest/download/install-agent.sh) \
  --master wss://panel.example.com/node/ws \
  --node-id 1 \
  --secret sec_xxxxxxxxxxxxxxxx
```

脚本经 SHA-256 校验后安装 `xray-agent` 与 `Xray-core v26.11.9`，注册并启动 `systemd` 服务后自动连接上线。离线安装与镜像参数详见 [XPanel-Node 文档](https://github.com/acdc-awa/XPanel-Node)。

---

## 日常运维

**主控运维：**

```bash
# 重置管理员密码（缺省重置首个管理员，可通过 -email / -password 指定）
docker compose exec master /app/master reset-admin

# 升级主控（二选一）：
# 1. 管理后台 →「系统管理 → 系统配置 → 系统状态」在线检查并更新（异常自动回滚）
# 2. 命令行原地更新二进制与前端产物（保留已有配置与数据）：
cd /opt/xray-panel && bash install.sh && docker compose restart master
```

**被控端（`xray-agent`）常用命令：**

```bash
xray-agent status        # 查看进程状态与配置摘要
xray-agent restart       # 重启 Agent 与托管的 Xray 进程
xray-agent logs -n 100   # 查看最近 100 行运行日志
xray-agent upgrade       # 检查并升级 Agent
xray-agent uninstall     # 卸载服务与本地文件
```

> [!WARNING]
> **数据库升级与备份**：跨版本升级可能包含不可逆的数据库结构迁移，升级前请备份 `data/` 目录。若需回退主控版本，不可仅替换二进制文件，必须同步还原升级前的数据库文件（后台内置的「数据备份」仅用于恢复业务表数据，不会降级表结构版本）。

---

## 本地开发

环境要求：**Go 1.27+**、**Node.js 22+**。

跨仓库通信协议包 `pkg/protocol` 维护在 [XPanel-Node](https://github.com/acdc-awa/XPanel-Node) 仓库。仅开发主控时直接克隆本仓库即可（`go.mod` 自动拉取已发布协议包）；如需联调协议层，可将两仓库置于同级目录并通过 `go.work` 关联：

```bash
git clone https://github.com/acdc-awa/xpanel.git master
git clone https://github.com/acdc-awa/XPanel-Node.git agent
go work init ./master ./agent
```

```bash
# 后端（于 master 目录下执行）
go run ./cmd/master -config configs/config.example.yaml
go test -count=1 ./...
GOWORK=off go build ./...   # 独立模块构建校验（不使用 go.work）

# 前端（开发服务器默认端口 5173）
cd web && npm install
npm run dev
npm run typecheck
npm run build
```

---

## 技术栈

| 模块 | 技术选型 |
|---|---|
| 后端服务 | Go 1.27、Gin、GORM、SQLite（WAL 模式） |
| 代理内核 | Xray-core v26.11.9（VLESS / Hysteria 2 / Tunnel） |
| 前端应用 | Vue 3.5、TypeScript、Vite、Pinia |
| UI 与可视化 | [@acdc-awa/cloudscape-vue](https://github.com/acdc-awa/cloudscape-vue)、`@vue-flow/core` |
| 认证与安全 | JWT（HMAC-SHA256）、Argon2id、TOTP |

---

## 许可证

本项目基于 [AGPL-3.0](LICENSE) 协议开源，Copyright (C) 2026 acdc-awa：无论以二进制分发还是以网络服务形式对外提供，修改与衍生作品均须以相同协议开放完整源代码。运行时配套的 Xray-core 遵循 MPL-2.0 协议。如需商业授权，请联系作者。
