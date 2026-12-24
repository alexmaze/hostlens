# HostLens

**HostLens** 是一个轻量级、单二进制部署的多服务器全景运维控制台。采用 **Go + React (TypeScript / Tailwind CSS)** 构建，前端静态资源通过 Go `embed` 内嵌到单一可执行文件中，开箱即用。

支持 **Hub / Agent 架构**（同一二进制内置两种运行模式）：通过 WebSocket 反向隧道集中管理本机及多台远程 Linux 服务器，远程节点无需暴露任何公网端口。

---

## 核心功能

- **代理订阅**
  - 汇总购买的订阅和自建 VLESS 节点，为 Mihomo 和 Clash Meta for Android 生成独立的设备链接及二维码。
  - 通过 Agent 查看、启动、停止和重启服务器上的 Xray 服务。
- **多节点服务器总览**
  - 实时汇总各节点在线状态、CPU、内存、磁盘、系统负载、公网 IP 及架构信息。
  - **按需采集机制**：有用户访问控制台时高频刷新，无活跃访问时自动进入低功耗休眠模式。
  - **一键接入与远程升级**：在控制台创建节点即可生成幂等安装脚本（自动识别 `amd64` / `arm64` 并注册 systemd 服务），支持向在线 Agent 一键推送跨架构二进制升级。
- **服务全景与项目聚合**
  - 自动关联 Docker 容器、Caddy 反向代理规则、宿主机扫描目录（`scan_dirs`）与 Git 仓库状态，支持为服务添加自定义备注与元信息。
- **域名与反代视图**
  - 自动解析 Caddyfile，直观展示域名、HTTPS 路由与上游服务的映射关系。
- **Docker 容器管理**
  - 查看容器运行状态、端口映射、资源占用与实时日志流，支持一键打开容器交互式终端（`docker exec`）。
- **宿主机服务、端口与定时任务**
  - 查看 systemd 服务状态、监听端口与对应进程，集中展示系统级与用户级 Cron 定时任务。
- **Web 文件管理器与在线配置编辑**
  - 支持目录树浏览、在线文本编辑、新建/重命名/移动/复制/删除、权限修改（`chmod`）、文件上传/下载及压缩包解压，可通过 `file_manager.allowed_roots` 限制访问目录。
  - 支持在 Web 端查看、严格校验并原子更新各节点的 HostLens 配置文件（自动备份 `.bak`）。
- **内置 Web 终端**
  - 基于 xterm.js + PTY 提供宿主机 Shell 与 Docker 容器终端，支持通过 Agent 隧道透传至远程服务器，并可配置空闲超时与最大会话数。
- **内置安全认证体系**
  - 内置管理员登录认证，首次登录强制绑定 **TOTP 2FA（双因素认证）** 并生成一次性恢复码。
  - 支持多设备会话管理与注销、在线修改密码、2FA 换绑与安全审计日志。
  - 内置 Web 登录与 Agent Token 防爆破限流，支持配置可信反向代理（`trusted_proxies`）。

---

## 技术栈

- **后端**：Go (`1.26+`)、`gorilla/websocket`、`creack/pty`、`gopkg.in/yaml.v3`、`golang.org/x/crypto`
- **前端**：React 19、TypeScript、Vite 6、Tailwind CSS 4、xterm.js 6、Lucide Icons

---

## 快速开始

### 1. 环境要求

- Go `1.26+`
- Node.js & `pnpm`（用于构建前端资源）
- Linux 宿主机（可选：Docker、Caddy）

### 2. 构建与发布

```bash
# 安装前端依赖
cd web && pnpm install && cd ..

# 构建前端并编译当前平台二进制到 bin/hostlens（版本号自动从 Git Tag 推导）
make build
```

如需本地构建跨架构发行包（`linux/amd64`、`linux/arm64`）：

```bash
# 同时构建前端与 amd64/arm64 静态二进制到 dist-bins/，生成 checksums.txt 并更新 bin/hostlens
make build-release
```

#### 标准发布与更新流程（GitHub Actions + Hub 拉取更新）

1. **发版（打 Tag 触发 GitHub Actions）**：
   ```bash
   # 自动运行测试与前端校验，按 SemVer 递增并推送 vX.Y.Z tag 触发 Release 构建
   ./scripts/release.sh patch   # 或 minor / major / v0.5.0
   # 若已安装 make，也可使用：make release BUMP=minor
   ```
2. **更新本机 Hub**：
   - **Web 控制台**：在「服务器总览」页面点击「检查更新」，检测到新版本后直接在本机 Hub 卡片点击「更新至 vX.Y.Z」。
   - **命令行脚本**：
     ```bash
     ./scripts/update-hub.sh          # 拉取最新 Release 并校验 SHA256、更新 dist-bins/ 与 bin/hostlens 并重启服务
     ./scripts/update-hub.sh --version v0.5.0
     ```

### 3. 准备配置文件

```bash
cp config.example.yaml config.yaml
# 按需编辑 config.yaml
```

### 4. 初始化管理员账号

```bash
./bin/hostlens -config config.yaml auth init
```

按提示设置管理员用户名与密码（至少 8 位）。首次登录 Web 控制台时，系统将引导完成 TOTP 2FA 绑定并生成一次性恢复码。

### 5. 启动 Hub

```bash
./bin/hostlens -config config.yaml
```

默认监听 `http://0.0.0.0:3083`。

---

## 接入远程节点（Agent 模式）

### 方式一：控制台一键安装（推荐）

1. 确保已执行 `make build-release` 生成 `dist-bins/hostlens-linux-{amd64,arm64}`（或将对应二进制放入 `binaries_dir` 目录）。
2. 在 Web 控制台进入 **「服务器总览」** -> **「添加服务器」**，填写节点名称与分组。
3. 复制生成的一键安装命令，在目标 Linux 服务器上以 `root` 或 `sudo` 执行。脚本会自动下载对应架构二进制至 `/usr/local/bin/hostlens`，生成 `/etc/hostlens/agent.yaml`，并启用 `hostlens-agent.service`。

### 方式二：手动启动 Agent

```bash
./bin/hostlens -mode agent \
  -hub https://hostlens.example.com \
  -token <YOUR_NODE_TOKEN>
```

也可以通过单独的 YAML 配置文件启动：

```bash
./bin/hostlens -config /etc/hostlens/agent.yaml
```

---

## 配置说明

以下是完整的配置项参考（未填写的字段将使用默认值）：

```yaml
# 运行模式：hub（默认）或 agent
mode: "hub"

# Hub 监听地址
listen: "0.0.0.0:3083"

# 数据存储目录（存放节点信息、认证信息与审计日志；默认取 meta_file 所在目录）
data_dir: "./data"

# 对外访问地址（用于生成 Agent 一键安装脚本；留空则根据请求头自动推导）
public_url: "https://hostlens.example.com"

# 可信反向代理 IP/CIDR（默认信任 127.0.0.0/8, ::1/128, 172.16.0.0/12）
trusted_proxies:
  - "127.0.0.0/8"
  - "::1/128"
  - "172.16.0.0/12"

# 跨架构二进制目录（供 Hub 向 Agent 分发与升级）
binaries_dir: "./dist-bins"

# 宿主机采集相关配置
docker_socket: "/var/run/docker.sock"
caddyfile: "/etc/caddy/Caddyfile"
scan_dirs:
  - "/srv"
  - "/opt/apps"
meta_file: "./data/meta.json"
public_ip_url: "https://api.ipify.org"

# Hub 本机节点配置
local_node:
  enabled: true
  id: "local"
  name: "main-server"
  group: "default"

# Agent 模式专属配置
agent:
  hub_url: "https://hostlens.example.com"
  token: ""
  heartbeat_seconds: 5
  snapshot_seconds: 30
  insecure_skip_verify: false

# 文件管理配置
file_manager:
  allowed_roots: []   # 留空默认使用 scan_dirs 等安全范围
  max_upload_mb: 100

# Web 终端配置
terminal:
  enabled: true
  shell: ""                 # 留空自动探测系统默认 Shell
  idle_timeout_minutes: 30  # 空闲超时（分钟）
  max_sessions: 16          # 最大并发终端会话数
```

---

## CLI 命令参考

### 运行参数

```bash
hostlens [flags]
```

| 参数 | 说明 | 默认值 |
| --- | --- | --- |
| `-config` | 配置文件路径 | `config.yaml` |
| `-mode` | 覆盖运行模式（`hub` \| `agent`） | 配置文件中的值 |
| `-listen` | 覆盖 Hub 监听地址 | 配置文件中的值 |
| `-hub` | 覆盖 Agent 连接的 Hub URL | 配置文件中的值 |
| `-token` | 覆盖 Agent 认证 Token | 配置文件中的值 |
| `-version` | 打印版本号并退出 | `false` |

### 认证与应急管理子命令

```bash
hostlens [-config config.yaml] auth <subcommand>
```

| 子命令 | 说明 |
| --- | --- |
| `auth init [-username admin] [-force]` | 初始化管理员账号与密码 |
| `auth status` | 查看认证初始化状态、2FA 状态、剩余恢复码及活跃会话数 |
| `auth reset-password` | 重置管理员密码并强制注销所有活跃会话 |
| `auth reset-2fa` | 清除 TOTP 绑定与恢复码并注销全部会话（丢失验证器时应急恢复） |
| `auth revoke-sessions` | 一键注销所有已登录设备的会话 |

---

## 生产部署

### systemd 服务

仓库中提供了示例服务文件 [`deploy/hostlens.service`](deploy/hostlens.service)，可按实际安装路径调整后启用：

```bash
sudo cp deploy/hostlens.service /etc/systemd/system/hostlens.service
sudo systemctl daemon-reload
sudo systemctl enable --now hostlens
```

### Caddy 反向代理

仓库中提供了 Caddy 配置片段 [`deploy/caddy-snippet.Caddyfile`](deploy/caddy-snippet.Caddyfile)。

> **注意**：`/api/agent/*` 路径用于远程 Agent 隧道连接、安装脚本和二进制分发，由节点专属 Bearer Token 鉴权，因此需配置独立 `handle` 块并保留 `Authorization` 请求头，且建议设置 `flush_interval -1` 以支持 WebSocket 与日志流实时传输。

---

## 代理订阅

1. 在手机和电脑均可访问的 HTTPS 域名打开 HostLens，进入「代理订阅 → 添加来源」。可填公网 HTTPS 地址、包含 `proxies` 的 Clash YAML、多行分享链接或其 Base64 编码。分享链接支持 VLESS（TCP、WS、gRPC，含 TLS 和 Reality）、常规 SS、Trojan 和 HY2。请只添加可信来源。
2. 远程订阅可选择「本机直连」或指定在线 Agent 加密转发。手动导入 VLESS 时可关联已有服务器。新增或更换 HTTPS 订阅地址时拉取一次。之后只在点击来源的「手动更新」时拉取，拉取或解析失败会保留最近一次成功的节点。聚合时忽略上游规则和策略组，按名称以外的节点参数去重。
3. 在「创建设备订阅」中选择全部或指定来源。给每台设备单独创建链接，复制到客户端。设备下载只读取 Hub 已保存的节点。Hub 不指定客户端更新间隔，客户端已有的定时任务可在设备上关闭。完整配置默认自动测速，可手动切换，常见局域网地址直连，其余走代理。需要保留客户端分流规则时选择「仅节点」，用于已有配置的 `proxy-providers`。
4. 在「设备订阅」中可以修改来源范围、查看二维码、重置链接或撤销订阅。没有可分发节点时返回 HTTP 503，避免空配置覆盖客户端。撤销链接只能阻止以后的下载，已泄露的节点凭据需要另行更换。
5. 在「Xray 服务」中查询和管理固定单元 `xray.service`。如提示旧版 Agent，先从「服务器总览」升级对应服务器。配置目录快捷入口默认打开 `/usr/local/etc/xray`，其他路径可从文件管理访问。服务操作会影响整台主机，关联来源和暂停分发均不会修改 Xray，修改服务端连接参数后需同步更新来源。

### 指定订阅拉取服务器

在「添加来源」或「编辑来源」中粘贴 HTTPS 地址，选择「订阅拉取方式」。旧订阅默认本机直连。仅更换出口时留空地址，保存后不会访问上游。点击「手动更新」后才会使用新出口拉取。服务器离线或拉取失败时继续分发旧节点，Hub 不会自行更换出口。

受控服务器需要升级到支持 `subscription_tls` 的 Agent，使用验证服务器证书的 HTTPS/WSS 连接。Agent 在本地解析目标域名并检查公网地址，通过当前已认证的 WSS 连接传递加密数据。Hub 与订阅站点协商 HTTPS 并校验证书。转发服务器可以看到目标地址和流量大小，收不到 URL 路径、查询令牌或节点明文。此功能仅用于拉取订阅，无需 SSH 密钥、代理监听端口或新增反代规则。设备使用代理节点时的流量路径不变。

管理接口 `/api/subhub` 受原登录会话保护。设备通过 `GET /sub/<43 位随机令牌>` 下载，反代启用额外的账号验证时可使用上方 Caddy 示例中的精确匹配规则。避免把订阅路径写入访问日志或发送给第三方。加密数据和密钥保存在 `data_dir/subhub/`，备份时请一并妥善保护。最近拉取时间仅在本次 Hub 运行期间记录。

---

## 开发与测试

```bash
# 前端开发模式（带热重载）
cd web && pnpm dev

# 运行后端单元测试
go test ./...

# 清理构建产物
make clean
```

---

## 项目结构

```text
hostlens/
├── cmd/hostlens/          # 程序入口与 auth CLI 子命令
├── internal/
│   ├── auth/              # 管理员密码、TOTP 2FA、恢复码与会话存储
│   ├── collector/         # 宿主机、Docker、Caddy、Git、systemd、Cron 采集器
│   ├── config/            # 配置加载、严格 YAML 校验与原子写入
│   ├── filemgr/           # 文件管理与压缩包解压
│   ├── meta/              # 服务元信息/备注持久化
│   ├── node/              # 多节点注册与 Token 存储
│   ├── server/            # HTTP/WebSocket API、内嵌前端 SPA、限流与远程升级
│   ├── terminal/          # 宿主机 PTY 与 Docker exec 终端管理
│   ├── tunnel/            # Hub/Agent WebSocket 反向隧道与文件传输协议
│   └── version/           # 版本信息
├── web/                   # React + TypeScript + Tailwind CSS 前端项目
├── deploy/                # systemd 与 Caddy 部署配置示例
├── config.example.yaml    # 配置文件示例
└── Makefile               # 构建与跨架构发布脚本
```
