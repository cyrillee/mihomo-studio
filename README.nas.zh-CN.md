# Mihomo Studio · 群晖 NAS（DS224+）单容器本地编辑、校验与直连订阅发布指南

本模式面向 **Synology DS224+（Intel Celeron J4125 / `linux/amd64`）** 等家用 NAS，提供 **单个轻量 Docker 容器**，保留 Mihomo Studio 原有中文可视化编辑能力，内置真实 `mihomo -t` 内核校验，并支持 **从编辑器直接发布稳定订阅链接给 OpenClash / Stash 拉取**（替代手动上传 YAML 到图床/EasyImage），**不包含 PostgreSQL、GitHub OAuth 或代理运行服务**。

---

## 核心特性

- **原版可视化编辑器（默认中文）**：
  - 保留通用设置、DNS、TUN、代理节点、原生多 HTTP 订阅源 `proxy-providers`、策略组 `use` / `filter` / `exclude-filter`、规则集 `rule-providers`、规则与 YAML 导入/导出。
  - **未知高级字段防丢弃**：如 `dialer-proxy`（代理节点、策略组、`proxy-providers` 顶层及 `override`）、`interface-name`、`smux`、TUN/DNS/规则集扩展字段及未知顶层节均完整保留。
  - **无数据库**：草稿自动保存在当前浏览器本地（`localStorage`）；发布文件仅以最小文件方式持久化到挂载目录 `/data`（`published.yaml` + `meta.json`）。
- **真实 Mihomo 内核校验（区别于前端校验）**：
  - 固定内置 **Mihomo `v1.19.35`（`linux-amd64-compatible`）**，兼容 Intel J4125（无需 AVX2）。
  - 镜像内置经 SHA-256 校验的 `country.mmdb`、`geoip.dat`、`geosite.dat`、`ASN.mmdb`，`GEOIP` / `GEOSITE` / `IP-ASN` 规则可完全离线通过校验。
  - 预览区按钮显示实际内核版本号，明确区分「真实内核校验 (`mihomo -t`)」与「前端静态检查」。
- **显式一键发布订阅（替代手动上传 EasyImage）**：
  - 编辑器右上角提供独立的 **「发布订阅」** 按钮：点击发布时，服务端先对当前精确 YAML 再次执行真实 `mihomo -t` 校验。
  - **仅校验通过时原子落盘**（同目录临时文件 `Sync` + `Rename`）；任何校验失败或写入错误都**完整保留上次已发布的 YAML**，不会破坏线上客户端拉取。
  - 生成 **256 位高熵不可猜测令牌**的稳定订阅地址，**跨重复发布、容器重启与镜像更新保持不变**，并支持随时手动 **轮换令牌（Rotate）** 或 **撤销链接（Revoke）**。
- **双端口严格隔离与安全加固**：
  - **管理端口（容器 `8080` → 宿主机默认 `18080`）**：提供可视化 UI、本地密码认证、内核校验与发布/轮换/撤销管理 API（同源 Cookie + CSRF 校验）；推荐接入你现有的 **IP 白名单反向代理**（供内网或公司访问）。
  - **独立订阅下载端口（容器 `8081` → 宿主机默认 `18081`）**：**仅响应 `GET/HEAD /sub/<token>`**，OpenClash / Stash 凭有效令牌直接拉取原始 YAML，无需管理端登录；**所有管理页面、静态资源、API 及其他路径一律返回 `404`**。
  - **零泄露与最小权限**：无硬编码密码（未设 `NAS_AUTH_PASSWORD` 拒绝启动），日志中自动将 `/sub/<token>` 脱敏为 `/sub/<redacted>`，不打印密码、令牌或 YAML 内容；容器使用 `distroless/static:nonroot`（无 shell）、只读根文件系统、`cap_drop: [ALL]`、`no-new-privileges:true`，不运行代理或 TUN。

---

## 获取镜像（两种方式）

本仓库提供手动触发的 GitHub Actions 工作流（`.github/workflows/nas-image.yml`）：

1. 在个人 fork（`cyrillee/mihomo-studio`）页面打开 **Actions** → 选择 **Build & Publish NAS Local Editor Image (linux/amd64)** → 点击 **Run workflow**（选择 `nas-local-editor` 分支）。
2. 工作流会自动依次执行：
   - 前端单元测试（含三 HTTP provider / `use` / `filter` / `dialer-proxy` 往返测试与订阅 API 测试）与生产构建检查
   - NAS Go 后端 `go vet` 与 `-race` 竞态测试（覆盖校验、原子落盘、失败保留旧文件、持久化、令牌轮换/撤销、双端口隔离、CSRF、日志零泄露）
   - 构建 `linux/amd64` 单容器镜像（内置 `mihomo v1.19.35 linux-amd64-compatible` + geodata）
   - 启动真实只读无特权双端口容器执行 `scripts/nas-smoke.sh` 全套实测
3. **全部通过后**才会产出：
   - **方式 A（GHCR 拉取）**：`ghcr.io/cyrillee/mihomo-studio:nas-v1.19.35` 与 `ghcr.io/cyrillee/mihomo-studio:sha-<短哈希>`（仅使用内置 `GITHUB_TOKEN` + `packages: write`，无需组织 secrets）。
   - **方式 B（离线 tar 包导入）**：在 Actions 运行页底部 **Artifacts** 下载 `mihomo-studio-nas-linux-amd64-*.tar.gz`（附 `.sha256` 校验文件）。

---

## 群晖 DS224+（Container Manager）部署步骤

### 1. 准备持久化目录与 `.env`

在群晖中新建目录（例如 `/volume1/docker/mihomo-studio-nas`），放入 `docker-compose.nas.yml`，并创建 `data` 子目录供容器非 root 用户（UID/GID `65532`）持久化已发布配置与令牌：

```bash
mkdir -p ./data
sudo chown 65532:65532 ./data
chmod 700 ./data
```

在同目录新建 `.env` 文件（**切勿提交到 Git**）：

```env
# 【必填】管理页面与 API 的本地访问密码（请使用高强度随机密码）
NAS_AUTH_PASSWORD=请替换为高强度随机密码

# 【可选】若希望同时校验用户名，取消注释
# NAS_AUTH_USERNAME=admin

# 【可选】固定会话签名密钥（建议 32 位以上随机字符串），重启容器无需重新登录
# NAS_SESSION_SECRET=请替换为随机长字符串

# 【推荐】OpenClash / Stash 实际访问的反向代理 HTTPS 域名与外部端口（以下仅为占位示例，请替换为你的反代地址）
NAS_SUB_BASE_URL=https://sub.example.com:8443

# 【可选】宿主机端口映射（默认管理端 18080，独立订阅端 18081）
NAS_PORT=18080
NAS_SUB_PORT=18081

# 【可选】前方有反向代理时填写可信代理网段，保证限流按真实客户端 IP 计数
# TRUSTED_PROXIES=127.0.0.1,172.16.0.0/12
```

### 2. 导入镜像或直接启动

- **若使用离线 tar 包**：在群晖 **Container Manager → 映像 → 新增 → 从文件添加** 上传 `.tar.gz`（或 SSH 执行 `docker load -i mihomo-studio-nas-linux-amd64-*.tar.gz`）。
- **启动容器**：

```bash
docker compose -f docker-compose.nas.yml up -d
```

### 3. 反向代理与双端口访问规划

| 端口 | 宿主机默认 | 容器端口 | 用途 | 推荐暴露方式 |
|---|---|---|---|---|
| **管理端** | `18080` | `8080` | 可视化编辑、登录门禁、`mihomo -t` 校验、发布/轮换/撤销 | 仅限局域网，或接入你现有的 **IP 白名单反向代理**（供公司访问） |
| **订阅端** | `18081` | `8081` | 仅提供 `GET/HEAD /sub/<token>` 下载已发布 YAML | 反向代理至 `NAS_SUB_BASE_URL` 对应的 HTTPS 域名和外部端口，供 OpenClash / Stash 拉取 |

> 即使订阅端 `18081` 面向客户端拉取开放，它也**完全无法访问**管理端任何页面或 API（访问 `/`, `/login`, `/api/*`, `/healthz` 均返回 `404`）。

### 4. 日常编辑与发布流程

1. 打开管理端地址，输入 `.env` 中设置的本地密码登录。
2. 编辑配置后，可先点击 **「内核校验（v1.19.35）」** 预检，再点击 **「发布订阅」→「校验并发布当前配置」**。
3. 服务端会使用真实 `mihomo -t` 再次校验当前精确 YAML：
   - **通过**：原子更新 `/data/published.yaml`，复制面板中的稳定订阅链接填入 **OpenClash / Stash** 即可（后续重复发布链接不变）。
   - **失败**：弹窗直接展示报错行号与原因，`/data/published.yaml` 保持上次正常版本不变。
4. 如怀疑订阅链接泄露，在「发布订阅」弹窗点击 **「轮换令牌」**（立即作废旧链接并签发新链接）或 **「撤销链接」**（立即停止外部拉取）。

---

## 环境变量说明

| 变量名 | 是否必填 | 默认值 | 说明 |
|---|---|---|---|
| `NAS_AUTH_PASSWORD` | **必填** | 无（为空拒绝启动） | 管理端同源页面与 API 的本地访问密码 |
| `NAS_AUTH_USERNAME` | 可选 | 空（仅密码登录） | 设置后登录页需同时输入用户名和密码 |
| `NAS_SESSION_SECRET` | 可选 | 启动随机生成 32 字节 | 会话 Cookie HMAC-SHA256 签名密钥 |
| `NAS_SESSION_TTL` | 可选 | `24h` | 登录会话有效期 |
| `NAS_COOKIE_SECURE` | 可选 | `auto` | Cookie `Secure` 标志：`auto` / `true` / `false` |
| `PORT` | 可选 | `8080` | 管理端监听端口（不可与 `SUB_PORT` 相同） |
| `SUB_PORT` | 可选 | `8081` | 独立订阅下载监听端口（仅 `/sub/<token>`） |
| `NAS_DATA_DIR` | 可选 | `/data` | 已发布 YAML 与令牌元数据的持久化目录 |
| `NAS_SUB_BASE_URL` | 推荐 | 空（仅显示相对路径） | 订阅端外部 HTTPS 反代地址与端口（如 `https://sub.example.com:8443`） |
| `SUB_RATE_LIMIT` | 可选 | `60` | 订阅下载端每 IP 每分钟最大请求数 |
| `MIHOMO_VALIDATE_TIMEOUT` | 可选 | `10s` | 单次 `mihomo -t` 超时上限 |
| `NAS_VALIDATE_MAX_BYTES` | 可选 | `2097152`（2 MiB） | 单次校验/发布请求体最大字节数（硬上限 8 MiB） |
| `NAS_VALIDATE_MAX_CONCURRENCY` | 可选 | `2` | 同时执行的 `mihomo -t` 最大并发数（1–8） |
| `NAS_VALIDATE_RATE_LIMIT` | 可选 | `20` | 管理端校验/发布每 IP 每分钟限流 |
| `NAS_LOGIN_RATE_LIMIT` | 可选 | `10` | 每 IP 每分钟最大登录尝试次数 |
| `TRUSTED_PROXIES` | 可选 | 空（不信任代理头） | 可信反向代理 IP/CIDR（逗号分隔） |

---

## 已知限制

- 编辑草稿仍保存在浏览器本地 `localStorage` 中；`/data` 目录仅持久化你显式点击「发布订阅」并通过真实 `mihomo -t` 校验的最新版本及令牌元数据。
- 本容器仅保留一份当前生效的发布配置（单用户个人 NAS 定位）；如需备份历史版本，建议在发布前点击「下载配置」或对 NAS `./data` 目录启用群晖快照。
- `mihomo -t` 仅校验 YAML 语法、字段合法性、策略组/规则引用和内置 geodata，不联网拉取 HTTP `proxy-providers` 内容，也不启动代理或 TUN。

---

## 开源许可

本项目沿用原仓库 **MIT License**（Copyright (c) 2026 K），详见根目录 [LICENSE](LICENSE)。
