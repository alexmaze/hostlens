# HostLens

**HostLens** 是一个轻量级、单二进制部署的多服务器全景运维控制台。采用 **Go + React (TypeScript / Tailwind CSS)** 构建，前端静态资源通过 Go `embed` 内嵌到单一可执行文件中，开箱即用。

支持 **Hub / Agent 架构**（同一二进制内置两种运行模式）：通过 WebSocket 反向隧道集中管理本机及多台远程 Linux 服务器，远程节点无需暴露任何公网端口。

---

## 核心功能

- **代理订阅**
  - 为每台设备单独选择一家机场，或合并多个个人节点。支持原样分发、仅节点和自定义 Mihomo 模板，每台设备有独立链接及二维码。
  - 按来源查看流量、到期日和节点变更。手动或定时更新，可预览设备配置、查看拉取记录和回滚模板。
  - 一键新装 Xray VLESS + TCP + REALITY + Vision，管理配置、凭据、版本及设备订阅，保留已有 Xray 的服务控制。
- **多节点服务器总览**
  - 实时汇总各节点在线状态、CPU、内存、磁盘、系统负载、公网 IP 及架构信息。
  - **按需采集机制**：有用户访问控制台时高频刷新，无活跃访问时自动进入低功耗休眠模式。
  - **安全注册与远程升级**：使用短时注册码接入节点，跨架构升级前由 Hub 和 Agent 分别验证发布签名。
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
# 同时构建前端与 amd64/arm64 静态二进制到 dist-bins/，生成 checksums.txt 并签名
make build-release VERSION=0.7.0 SIGNING_KEY="$HOME/hostlens-keys/local-1.key" KEY_ID=local-1
```

首次发布前请阅读[签名配置与逐台迁移手册](deploy/security.md)，准备独立验证程序、公钥和受保护的签名环境。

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
     ./scripts/update-hub.sh          # 拉取最新 Release 并验签、校验 SHA256、更新 dist-bins/ 与 bin/hostlens 并重启服务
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

请配置实际 HTTPS `public_url` 和 Caddy 反向代理。示例仅监听回环地址，Docker 代理需单独配置监听地址、防火墙和可信代理。

---

## 接入远程节点（Agent 模式）

先按[部署手册](deploy/security.md)安装可信验证程序、公钥和已签名的 Agent。新节点在控制台创建后执行下方命令，按提示输入单次注册码。旧节点使用手册中的原地迁移流程，不需重新创建节点。

```sh
sudo /usr/local/bin/hostlens -config /etc/hostlens/agent.yaml -hub https://hostlens.example.com enroll
```

注册码有效期为 5 分钟，使用一次即失效。长期通信凭据单独保存在 agent.token。新节点默认只开放监控与日志，额外权限通过[节点本地策略](deploy/policy.example.yaml)授予。打开终端、写文件、升级等操作需要 TOTP，授权绑定会话、节点和操作类别，最多持续 5 分钟。创建、删除、重发、撤销、轮换、策略保存和批量升级使用一次性授权。

### 查看和编辑节点权限策略

在「服务器总览 → 编辑节点 → 权限策略」查看磁盘配置和已加载的策略，或从 Agent 卡片的「权限策略」直接进入。支持分组开关、授权目录和可复制的 YAML 预览。预览只包括适用的策略字段，不含本机授权开关与注释。Hub 本机只管理 `xray_manage` 和 `xray_firewall`。

先升级 Hub 和目标 Agent。默认只读，已登录管理员可查看策略及授权目录。**仅在完全信任 Hub 时**，在目标机主配置同目录的 `policy.yaml` 顶层加入 `allow_web_edit: true`，保留已有字段，文件权限设为 `0600`。运行 `check-config` 后重启目标服务。授权后 Hub 管理员可给 Agent 开启宿主机终端等全部权限。

网页保存需确认变化并输入一次性动态码。目标机会备份原文件至 `policy.yaml.bak` 并重启。等待控制台确认运行版本已更新。具体命令、撤销和恢复方法见[策略授权与回滚](deploy/security.md#网页策略授权与回滚)。

## 配置说明

以下是完整的配置项参考（未填写的字段将使用默认值）：

```yaml
# 运行模式：hub（默认）或 agent
mode: "hub"

# Hub 监听地址
listen: "127.0.0.1:3083"

# 数据存储目录（存放节点信息、认证信息与审计日志；默认取 meta_file 所在目录）
data_dir: "./data"

# Hub 必填，固定 HTTPS 地址
public_url: "https://hostlens.example.com"

# 可信反向代理 IP/CIDR（默认信任 127.0.0.0/8, ::1/128）
trusted_proxies:
  - "127.0.0.0/8"
  - "::1/128"
  # Docker 代理请添加实际固定地址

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
  token_file: "agent.token"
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
| `-ca-file` | Agent 私有 CA 文件 | 系统信任库 |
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

> **注意**：`/api/agent/*` 路径用于远程 Agent 隧道连接、注册、文件流和二进制分发，注册使用一次性凭据，其他接口使用独立节点 Bearer Token，因此需配置独立 `handle` 块并保留 `Authorization` 请求头，且建议设置 `flush_interval -1` 以支持 WebSocket 与日志流实时传输。

---

## 代理订阅

1. 在手机和电脑均可访问的 HTTPS 域名打开 HostLens，进入「代理订阅 → 添加来源」。可填公网 HTTPS 地址、包含 `proxies` 的 Clash YAML、多行分享链接或其 Base64 编码。分享链接支持 VLESS（TCP、WS、gRPC，含 TLS 和 Reality）、常规 SS、Trojan 和 HY2。请只添加可信来源。
2. 远程订阅可选择「本机直连」或指定在线 Agent 加密转发。手动导入 VLESS 时可关联已有服务器。新增或更换 HTTPS 订阅地址时拉取一次。随后默认手动更新。可对单个远程来源启用每 1、6、12、24、48 或 168 小时更新，Hub 每分钟检查一次，从最近一次尝试起计时。暂停分发时跳过定时与批量更新。拉取或解析失败会保留最近一次成功的节点和原文。来源卡片保留最近 10 次更新记录，按节点名比较增减。上游提供流量和到期信息时显示最近一次成功更新的数据，已用达到 90% 或距到期不足 7 天时高亮。
3. 从来源卡片点「创建订阅」，再点「生成订阅链接」即可复制链接或扫码。也可点「创建设备订阅」自行选择来源。名称可留空，系统会自动命名。设备下载只读取 Hub 已保存的内容，更新频率由客户端控制。
   - **机场订阅**一次选一个来源。远程 HTTPS 订阅和未关联服务器、带策略组的 Clash 配置归入机场。有缓存原文时默认「原样分发」，保留上游规则、策略组、DNS、节点名称和上游提供的流量信息。原文里的监听设置、外部资源地址和访问凭据也会一并下发，请只用于可信来源和设备。没有原文时默认「智能分流」。
   - **个人节点**可单选或合并多个来源，包括托管 Xray、手动导入的分享链接和纯节点列表。默认「智能分流」。每次按来源选择，所选来源内的节点会随来源更新。后续新增来源不会自动加入。
   - **订阅配置**可改用基础配置、自定义模板或「仅节点」。模板和仅节点模式按名称以外的节点参数去重。「仅节点」适用于已有分流规则的客户端配置中的 `proxy-providers`。
   - **旧版订阅**保留原有链接和下发方式，包括混合来源和机场配置增强。「全部来源」仍会自动包含新增来源。编辑这些订阅时需要重新选择来源和配置，保存后原链接生效。
4. 在「设备订阅」中可以预览草稿、复制、暂停、恢复、查看二维码、重置链接或撤销订阅。编辑设备或关联模板保留原链接。暂停时返回 503，恢复后可以继续使用原链接。查看原文和预览配置会显示敏感凭据，切勿外传。**升级后切换到原样分发**时，先对旧远程来源点一次「手动更新」，旧手动来源需重新粘贴内容。然后编辑设备订阅，选中「原样分发」和对应来源，保存后在客户端刷新原链接即可。来源暂停或没有可分发内容时返回 HTTP 503，避免空配置覆盖客户端。撤销链接只能阻止以后的下载，已泄露的凭据需要另行更换。
5. 在「Xray 服务」管理本机或在线 Agent 上的 `xray.service`。外部安装保留原来的状态查询、启停及手动关联功能，修改参数后需手动更新来源。HostLens 托管实例会自动同步设备订阅。

### 配置模板

点模板卡片的「分流图」可按匹配顺序查看流量去向。连续指向同一目标的规则会合并展示，展开可查看原始规则和策略组成员。按服务、域名或策略组搜索时保留原编号，最后的 MATCH 单独显示。图中展示的是配置，实际线路由客户端选择。

编辑模板时，在「分流规则」中切换「分流图」与「编辑规则」即可查看未保存的改动。也可从设备的「预览配置」或订阅源的「查看原文」进入分流图。仅节点列表和分享链接不包含分流规则。

在「配置模板」选择内置模板的「查看并复制」，修改名称、策略组、分流规则、远程规则集及 DNS。先选择一台设备的来源预览，再保存。到「设备订阅」把完整配置关联到新模板。可导入和导出模板 YAML，历史版本保留最近 5 份，回滚后设备下次拉取生效。

- **基础配置**提供自动测速和手动选择，常用局域网地址直连。
- **智能分流**使用 [MetaCubeX 规则集](https://github.com/MetaCubeX/meta-rules-dat)，设备端需能访问规则地址并支持 [Mihomo MRS 规则集](https://wiki.metacubex.one/config/rule-providers/)。默认每日更新，国内域名和中国 IP 直连。在「远程规则集」添加常用服务或 HTTPS 规则集，在「分流规则」选择目标并调整顺序。客户端按顺序匹配，最后保留 MATCH。
- **自建优先**仅在已有设备使用时显示，保留旧订阅的线路顺序。

模板是没有固定 `proxies` 和 `proxy-providers` 的 Mihomo YAML。策略组内的 `proxies` 用于引用其他组或 DIRECT、REJECT 等策略。Hub 用 `x-nodes` 选择节点范围，支持 `all`（默认）、`self`、`remote`、`self-first`、`source:<来源 ID>` 和 `none`。可用 `x-include`、`x-exclude` 正则匹配带来源前缀的节点名称。这些条件只决定组成员，设备接收的节点范围由设备订阅里的来源决定。策略组没有成员时暂停下发。导入前请检查监听地址、DNS 和远程地址，只使用可信模板。保存时检查主要结构和引用关系，具体选项兼容性以客户端为准。

### 托管 Xray 监控

升级 Hub 和对应 Agent 后，在「管理配置」中可选开启服务流量统计。默认关闭，既有实例保持原服务单元和共享凭据。切换统计会更新服务单元并重启 Xray。该功能依赖 systemd IPAccounting 及主机内核支持。每分钟在服务所在机器采样，按当地日期汇总，保留最近 93 天，页面展示最近 30 个采样日。可设每月 1–28 日为周期起点和 GiB 预警值，0 关闭预警。页面预警不会限制流量。

统计涵盖 xray.service 收发的 IP 字节，转发两端均计入，数值与机场或 VPS 账单可能不同。第一次采样建立基线，重启可能漏计，跨日增量计入采样日。目标主机安装 ss 时还会显示监听端口的已建立 TCP 连接数。「检测目标与 VLESS」检查目标 TLS 和本机 VLESS 连接，公网入口可单独从 Hub 检测。检查版本后可确认批量升级，按顺序处理，失败时停止后续升级。离开页面会停止提交后续任务，已经提交的任务继续运行。

### 一键部署 Xray

1. 升级 Hub 和目标 Agent。已授权网页编辑时，可从「权限策略」打开 Xray 管理所需权限并保存。手动配置时，在目标机 HostLens 配置文件同目录的 `policy.yaml` 中，将下列权限按需合并到已有的 `permissions` 下，保留其他策略。默认关闭。保存为 0600，重启对应 Hub 或 Agent。部署需要 Linux amd64 或 arm64、root 权限，以及支持 DynamicUser 和 LoadCredential 的 systemd 247 或更高版本。Xray 自身通过独立的低权限账户运行。

   ```yaml
   permissions:
     xray_manage: true    # 部署、配置、分享凭据、日志、升级和卸载
     xray_control: true   # Agent 上的启动、停止、重启
     xray_firewall: false # 需要自动放行时单独开启
   ```

2. 在「代理订阅 → Xray 服务」选择未部署的服务器，点击「一键部署 Xray」。检查预填的连接地址、TCP 端口、REALITY 目标站点和 SNI。公网 IP 可能是 NAT 出口地址，必要时改成实际入口域名。目标必须解析到公网并通过 TLS 1.3 和证书检查。部署会固定通过检查的目标 IP，目标失效时可在「管理配置」重新检查并原样应用。每台服务器只管理一个入口，检测到已有安装或外部改动时会阻止覆盖。
3. 新部署默认使用 Xray 官方最新稳定版，仍可手动选择历史版本 v26.3.27。生成完整订阅和「仅节点」订阅时，HostLens 为未指定该选项的 VLESS REALITY 节点补上 `reality-opts.support-x25519mlkem768: true`，保留来源显式设置的值。更新 Hub 后，在 Mihomo 里刷新原有设备订阅即可，无需重新部署、重置凭据或重新导入来源。单独复制的 `vless://` 分享链接不包含这一 Mihomo 专用选项。
4. 检查受影响的设备，确认部署并完成动态验证码验证。可取消「立即分发」。只有检测到已启用的 UFW 或单一活动区域的 firewalld 且有授权时，才可选择自动放行。不会自动启用防火墙或修改云安全组。请另行放行所选 TCP 端口。部署验证本机协议连接，「检测公网端口」仅验证 Hub 到入口的 TCP 连接。
5. 成功后可复制单节点链接或二维码。托管来源在设备订阅中保留固定 ID，重置节点凭据后所有设备需刷新订阅。暂停分发不影响已下载的节点。若显示「订阅待同步」，检查 Agent 连接、同名来源和 Hub 数据目录，系统会自动重试，也可手动重试。

Hub 从官方 GitHub Releases 获取安装包并缓存至 `data_dir/xray-cache/`，Hub 与 Agent 各自校验 SHA256。历史版本使用内置的发行摘要。最新稳定版需要 Hub 及目标机能访问 GitHub API 获取发行摘要。管理请求经现有 HTTPS/WSS 连接传递。版本手动升级，程序与配置变更失败自动恢复，保留最近三份可用快照。回滚使用当前凭据。

托管单元位于 `/etc/systemd/system/xray.service`，程序、配置、任务状态和快照位于 `/var/lib/hostlens-xray/`。此目录含私钥，勿开放文件管理权限。服务日志取自该单元最近 200 条 journal 记录。卸载会清除托管服务、程序、凭据和所属防火墙规则，留存任务结果和已暂停的空来源，避免改变设备原本选择的范围。请在删除服务器记录前卸载托管服务。

可选的真实协议测试使用本地已验证的程序，所有测试监听均绑定回环地址。

```bash
HOSTLENS_TEST_XRAY=/path/to/xray HOSTLENS_TEST_MIHOMO=/path/to/mihomo go test ./internal/xray -run TestLoopbackReality -count=1
```

### 指定订阅拉取服务器

在「添加来源」或「编辑来源」中粘贴 HTTPS 地址，选择「订阅拉取方式」。旧订阅默认本机直连。仅更换出口时留空地址，保存后不会访问上游。下次手动、批量或定时更新时使用新出口。服务器离线或拉取失败时继续分发旧节点，Hub 不会自行更换出口。

受控服务器需要升级到支持 `subscription_tls` 的 Agent，使用验证服务器证书的 HTTPS/WSS 连接。Agent 在本地解析目标域名并检查公网地址，通过当前已认证的 WSS 连接传递加密数据。Hub 与订阅站点协商 HTTPS 并校验证书。转发服务器可以看到目标地址和流量大小，收不到 URL 路径、查询令牌或节点明文。此功能仅用于拉取订阅，无需 SSH 密钥、代理监听端口或新增反代规则。设备使用代理节点时的流量路径不变。

管理接口 `/api/subhub` 受原登录会话保护。设备通过 `GET /sub/<43 位随机令牌>` 下载，反代启用额外的账号验证时可使用上方 Caddy 示例中的精确匹配规则。避免把订阅路径写入访问日志或发送给第三方。加密数据和密钥保存在 `data_dir/subhub/`，备份时请一并妥善保护。最近 20 次成功拉取的时间和配置摘要保存在同目录的 `store.json.pulls`，重置或撤销链接时清除。预览与 HEAD 请求不计入拉取。「已拉取当前版本」表示 Hub 已返回当前配置，无法确认客户端是否应用成功。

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
