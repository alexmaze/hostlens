# HostLens 安全发布和迁移

## 信任边界

Agent 校验 Hub 的 HTTPS 证书，并通过 WSS 上报数据。文件流和程序下载使用同一可信 CA，禁止跟随重定向。Hub 只接受直接 TLS 或明确受信任的代理转发的 HTTPS。代理到同机 Hub 的内部链路仍是明文，能够控制代理的管理员也能看到中转内容。新 Agent 通告的 TLS 和权限状态属于自报信息，不能证明主机完整性。

能打开 root 终端、操作特权容器、修改系统启动脚本的管理员具有相应主机权限。只在完全信任 Hub 的节点启用这些权限。策略防护适用于 HostLens RPC，不能限制已取得系统权限的操作员。

## 准备签名和验证工具

1. 在独立可信构建机上生成 Ed25519 PKCS#8 密钥。生产 Hub 和 Agent 只接收公钥。GitHub 发布与本地发布分别使用独立密钥和 ID。示例中的密钥保存在仓库外。

   ```sh
   umask 077
   mkdir -p "$HOME/hostlens-keys"
   openssl genpkey -algorithm Ed25519 -out "$HOME/hostlens-keys/local-1.key"
   openssl pkey -in "$HOME/hostlens-keys/local-1.key" -pubout -out "$HOME/hostlens-keys/local-1.pem"
   ```

2. 在 GitHub 的 release 环境设置受保护的 secret `HOSTLENS_RELEASE_SIGNING_KEY`（独立的 PEM 私钥）和变量 `HOSTLENS_RELEASE_KEY_ID`（例如 ci-1），限制可发布的标签、配置审核人。没有签名时发布失败。私钥不得提交到仓库、复制到 Hub 或作为构建产物上传。
3. 在独立审查过的源码上为目标架构构建小型验证程序。将验证程序、安装脚本和公钥通过 SSH 或云控制台等独立可信渠道送达，在目标机安装。轮换公钥时先分发新公钥，再切换签名 ID。确认所有节点已迁移后移除旧公钥。

   ```sh
   CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -o hostlens-verify ./cmd/verify-release
   # 目标机，arm64 节点需换成对应架构的验证程序
   sudo install -d -m 0755 /etc/hostlens/release-keys.d
   sudo install -m 0755 hostlens-verify /usr/local/sbin/hostlens-verify
   sudo install -m 0644 local-1.pem /etc/hostlens/release-keys.d/local-1.pem
   ```

4. 在独立构建机运行 `make build-release VERSION=0.7.0 SIGNING_KEY="$HOME/hostlens-keys/local-1.key" KEY_ID=local-1`。版本号应高于现有版本，每次发布使用新版本。分发目录需包含两个 Linux 程序、manifest.json 和 manifest.sig。checksums.txt 仅作兼容。正式分发不使用开发构建。
5. 首次升级 Hub 时，先验证整包，再备份现有程序、配置、数据和发布目录。将签名包复制到 binaries_dir，从已验证的包原子替换对应架构的 Hub，执行 `bin/hostlens -config config.yaml check-config`，通过后再重启。首次验证命令示例为 `sudo /usr/local/sbin/hostlens-verify ./dist-bins 0.7.0 0.6.2`，最后一个参数必须取实际运行版本。后续可用网页或 scripts/update-hub.sh。使用代理时只允许 HTTPS，GitHub 资源下载允许 HTTPS 跳转，跨域时移除授权头。

## 网络和切换

- 指定准确的 `public_url`，只保留 Caddy 实际来源 IP。独立宿主机的 Caddy 可用回环监听。Docker 部署时使用固定来源地址和对应网桥的宿主机地址。将代理访问 3083 的允许规则、其他来源的拒绝规则依次排在整段 Docker 网络放行之前，检查 IPv6。先保留独立的管理会话和防火墙备份。验证代理新连接可以访问 /api/health。
- 使用仓库 Caddy 片段，代理必须覆盖转发头，不记录 Authorization、Cookie、请求内容或含密钥的 URL。控制台仍可叠加 basic_auth。验证 Caddy 配置后，在无活动终端或文件传输时重载。单 Hub 重启和 Caddy 重载可使全部管理隧道短暂重连。
- 若扫描目录内含 Hub 本身，务必单独设置 `file_manager.allowed_roots`。不能包含 HostLens 配置目录、数据目录、发布目录、验证工具、运行程序及其上级目录。业务目录使用绝对路径，避免使用符号链接。配置、凭据、备份和策略文件仅允许维护用户访问。

## 慢速链路上的 Agent 升级

先升级 Hub，再升级 Agent。反向代理需转发整个 `/api/agent/binary/` 路径，包括 `{os}/{arch}/parts/{part}`。新版 Agent 将大文件按未压缩大小分为 256 KiB 一片，最多同时下载 5 片。每片每次最多等待 60 秒，遇到超时或传输中断只重试该片。单次升级的下载总时限为 15 分钟，重新发起升级会从头下载。合并后校验签名清单中的长度和 SHA256，再检查程序版本。

旧 Agent 仍会请求整包。如果反复在 10 分钟时报超时，请核对目标机的 `journalctl -u hostlens-agent` 和代理的传输错误。若整包始终无法下载，先通过独立管理通道将含分片功能的签名发布包送到目标机，按下方现有节点迁移流程安装一次。后续网页升级才会使用分片。

## 新节点

1. 先安装可信验证程序和公钥，准备签名发布目录，运行 `sudo ./scripts/install-agent.sh ./dist-bins 0.7.0`。安装器会验证两个架构的签名和摘要，选择对应程序。验证前不要运行来自 Hub 的任何新程序。
2. 在服务器总览创建节点。执行控制台显示的注册命令，按提示输入 5 分钟内有效的单次注册码。不要将其放入 URL、命令行或工单。使用私有 CA 时，在 enroll 之前加 `-ca-file /etc/hostlens/ca.pem`。该 CA 必须经独立渠道预先核实。
3. 注册只向 Hub 交付新凭据的摘要。默认路径下会创建并启动 hostlens-agent.service。配置文件与同目录的 agent.token 配套保存，后者权限为 0600。注册响应遗失时先检查 Hub 是否已注册，已注册则紧急撤销并重新注册。未注册可重新签发。不要把 agent.token.enrolling 内容发给他人。
4. 未配置策略时只开放监控、状态和日志读取。要开放更多权限，在节点本机复制 deploy/policy.example.yaml 至 /etc/hostlens/policy.yaml，按需编辑并设为 0600。开启文件功能必须给出明确的授权目录。运行 `hostlens -config /etc/hostlens/agent.yaml check-config`，然后重启 Agent。网页的「HostLens 配置」仍只允许修改 Agent 采集间隔。「权限策略」使用以下独立授权。

## 网页策略授权与回滚

先升级 Hub 和需要管理的 Agent。未升级的 Agent 不支持策略接口，旧版可能因无法识别新字段而拒绝启动。新版本默认允许已登录管理员读取在线节点的策略和授权目录，即使未开启 `config_read`。禁止网页写入是默认设置，`config_write` 不会开放策略保存。

1. 仅在完全信任 Hub 的目标机上，编辑主配置同目录的 `policy.yaml`，在顶层加入 `allow_web_edit: true`。文件不存在时可仅写此行，其他字段沿用默认值。保留已有策略，不要将开关放入 `permissions`。此授权允许 Hub 改变 Agent 全部权限，包括宿主机终端和文件写入。Hub 本机也需要本地授权，仅允许修改 `xray_manage` 和 `xray_firewall`。
2. 在目标机校验并重启。以下命令使用默认 Agent 路径，Hub 请换用实际二进制、配置路径和 `hostlens` 服务。

   ```sh
   sudo chmod 0600 /etc/hostlens/policy.yaml
   sudo /usr/local/bin/hostlens -config /etc/hostlens/agent.yaml check-config
   # 仅在校验通过后执行
   sudo systemctl restart hostlens-agent
   ```

3. 在「服务器总览 → 编辑节点 → 权限策略」确认节点和当前状态。选择空闲时段保存。每次提交需要单独的动态码授权，审计记录权限变化和目录增删数量。文件变化冲突时刷新后重新编辑。重启会中断终端及传输，重启 Hub 会导致全部 Agent 重连。自动重启依赖服务管理器的 `Restart=always` 或等效机制，手动启动的进程需自行重新启动。
4. 撤销时在目标机移除 `allow_web_edit` 并重启。写入前会重新检查文件。撤销不会关闭已授予的其他权限，需要同时检查并收紧。回退到不认识该字段的旧版本前也要移除该字段。
5. 如果保存后未确认生效，先刷新查看磁盘和运行版本，再通过独立管理通道检查服务状态与日志。需要回滚时检查同目录的 `policy.yaml.bak`，将上一份策略恢复到 `policy.yaml`，按需移除网页授权，重新执行上述校验和重启步骤。每次有效保存只保留上一份备份。

## 现有节点逐台迁移

1. 通过独立管理通道检查 agent.yaml 的 hub_url、证书、现有权限和业务目录。HTTP 与跳过证书校验的配置必须先修正。提前写好策略可防止迁移时开启不需要的功能。默认迁移沿用旧版运维能力和终端开关，文件范围取已有 allowed_roots 或 scan_dirs。若目录与敏感目录重叠，先手工收窄。
2. 在第一台节点运行与新节点相同的安装命令。安装器保留 .bak 程序和 .pre-migration 配置，分离原有令牌，保留节点身份并原地重启。旧 Agent 在过渡期间可以连接，未升级的节点暂不开放文件、远程配置和网页自升级。无需删除并重建节点。
3. 在 60 秒内确认新 Agent 重连，核对监控和允许的终端、文件传输、订阅转发等能力。点击在线轮换，确认凭据更新时间改变、节点再次上线。已轮换或新注册的节点要求新版能力声明。10 分钟稳定后切换下一台。发现异常即停止后续迁移。
4. 在线轮换时 Agent 先将新凭据落盘为 agent.token.next。Hub 提交新摘要后断开旧通道，Agent 下次使用候选凭据登录，成功后替换原文件。如果 Hub 未提交且明确拒绝候选值，尝试原凭据。网络错误保留候选值。紧急撤销会立即作废旧凭据、断开通道并取消传输，需要在目标机重新注册。
5. 回滚时先停止对应服务。首次迁移且尚未轮换时，可恢复原程序及受保护的配置备份。已轮换节点仅回退到支持新凭据的可信版本，保留当前 agent.token，禁止恢复已撤销的 Token 或旧 nodes.json。Hub 回滚也须保留最新凭据状态。重新注册或紧急撤销后不要重放历史快照。
6. 全部上线后观察 24 小时。检查管理端审计、Agent 服务日志、异常身份连接、升级失败和传输中断。清理过时的受保护备份，按保留策略清理历史命令及代理日志中的旧安装凭据。没有进行 mTLS 或双 Hub 部署。
