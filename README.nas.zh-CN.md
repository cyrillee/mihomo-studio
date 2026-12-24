# Mihomo Studio · 群晖 NAS（DS224+）单容器本地编辑与内核校验指南

本模式面向 **Synology DS224+（Intel Celeron J4125 / `linux/amd64`）** 等家用 NAS，提供 **单个轻量 Docker 容器**，保留 Mihomo Studio 原有中文可视化编辑能力，并内置真实 `mihomo -t` 内核校验，**不包含 PostgreSQL、GitHub OAuth、云端分享或代理运行服务**。

---

## 核心特性

- **原版可视化编辑器（默认中文）**：
  - 保留通用设置、DNS、TUN、代理节点、原生多 HTTP 订阅源 `proxy-providers`、策略组 `use` / `filter` / `exclude-filter`、规则集 `rule-providers`、规则与 YAML 导入/导出。
  - **未知高级字段防丢弃**：如 `dialer-proxy`（代理节点、策略组、`proxy-providers` 顶层及 `override`）、`interface-name`、`smux`、TUN/DNS/规则集扩展字段及未知顶层节均完整保留。
  - **无数据库**：草稿自动保存在当前浏览器本地（`localStorage`），关闭/刷新页面不丢失；NAS 本地模式下自动隐藏不适用的 GitHub 登录、云端保存与分享链接入口。
- **真实 Mihomo 内核校验（区别于前端校验）**：
  - 固定内置 **Mihomo `v1.19.35`（`linux-amd64-compatible`）**，兼容 Intel J4125（无需 AVX2）。
  - 镜像内置经 SHA-256 校验的 `country.mmdb`、`geoip.dat`、`geosite.dat`、`ASN.mmdb`，`GEOIP` / `GEOSITE` / `IP-ASN` 规则可完全离线通过校验。
  - 预览区按钮直接显示实际内核版本号，结果面板明确标注「真实内核校验 (`mihomo -t`)」与「前端静态检查」的区别，并清晰展示通过耗时、退出码、行号错误列表及脱敏后的原始输出。
- **安全加固**：
  - **同源本地密码保护**：同时保护所有前端页面、静态资源与 API 接口；密码完全由环境变量 `NAS_AUTH_PASSWORD` 注入，**无任何硬编码默认密码**，未设置密码时容器直接拒绝启动。
  - **严格校验隔离**：每次校验使用独立 `0700` 临时目录（`config.yaml` 权限 `0600`），结束后立即删除；仅通过参数数组直接执行 `mihomo -t -d <dir> -f <file>`（无 shell、最终镜像为 `distroless/static:nonroot`）；子进程环境变量已剥离服务端密码。
  - **防资源耗尽与防泄露**：限制请求体大小（默认 2 MiB）、并发数（默认 2）、单次超时（默认 10s）和请求频率；自动对输出与错误信息中的订阅 URL token、密码、密钥和临时路径进行脱敏；容器日志绝不打印密码或 YAML 内容。
  - **绝不运行代理**：仅执行 `mihomo -t` 语法与配置校验，不开启代理端口、不开启 TUN、不需要 `host` 网络、不需要 `privileged` 特权。

---

## 获取镜像（两种方式）

本仓库提供手动触发的 GitHub Actions 工作流（`.github/workflows/nas-image.yml`）：

1. 在你的个人 fork（`cyrillee/mihomo-studio`）页面打开 **Actions** → 选择 **Build & Publish NAS Local Editor Image (linux/amd64)** → 点击 **Run workflow**（选择 `nas-local-editor` 或合并后的目标分支）。
2. 工作流会自动依次执行：
   - 前端单元测试（含三 HTTP provider / `use` / `filter` / `dialer-proxy` 往返测试）与生产构建检查
   - NAS Go 后端 `go vet` 与 `-race` 测试
   - 构建 `linux/amd64` 单容器镜像（内置 `mihomo v1.19.35 linux-amd64-compatible` + geodata）
   - 启动真实只读无特权容器执行全套 smoke 测试（未登录拦截、登录、`v1.19.35` 版本、合法三 provider YAML 通过、非法 YAML 报错与 token 脱敏、日志防泄露）
3. **全部通过后**才会产出：
   - **方式 A（GHCR 拉取）**：`ghcr.io/cyrillee/mihomo-studio:nas-v1.19.35` 与 `ghcr.io/cyrillee/mihomo-studio:sha-<短哈希>`（仅使用内置 `GITHUB_TOKEN` + `packages: write`，无需组织 secrets）。
   - **方式 B（离线 tar 包导入）**：在 Actions 运行页底部 **Artifacts** 下载 `mihomo-studio-nas-linux-amd64-*.tar.gz`（附 `.sha256` 校验文件），无需 NAS 直连 GHCR。

---

## 群晖 DS224+（Container Manager）部署步骤

### 1. 准备目录与 `.env`

在群晖 File Station 中新建目录（例如 `/docker/mihomo-studio-nas`），放入仓库中的 `docker-compose.nas.yml`，并在同目录新建 `.env` 文件：

```env
# 必填：请替换为你自己的高强度随机密码（不要留空）
NAS_AUTH_PASSWORD=请替换为高强度随机密码

# 可选：若需要用户名 + 密码登录，填写此项；留空则仅输入密码即可登录
# NAS_AUTH_USERNAME=admin

# 可选：固定会话签名密钥（建议 32 位以上随机字符串），容器重启后无需重新登录
# NAS_SESSION_SECRET=请替换为随机长字符串

# 可选：宿主机映射端口（默认 18080）
NAS_PORT=18080

# 可选：若导入了自定义标签或本地 tar 镜像，可改为对应镜像名
# MIHOMO_STUDIO_IMAGE=ghcr.io/cyrillee/mihomo-studio:nas-v1.19.35
```

### 2. 导入镜像或直接启动

- **若使用离线 tar 包**：在群晖 **Container Manager → 映像 → 新增 → 从文件添加**，上传下载的 `.tar.gz`（或通过 SSH 执行 `docker load -i mihomo-studio-nas-linux-amd64-*.tar.gz`）。
- **使用 Compose 启动**（Container Manager → 项目 → 新增，或 SSH）：

```bash
docker compose -f docker-compose.nas.yml up -d
```

### 3. 访问与使用

1. 浏览器打开 `http://<群晖局域网IP>:18080`，输入 `.env` 中设置的密码登录。
2. 点击 **新建客户端配置**，通过右侧 **导入 YAML** 上传或粘贴现有配置进行可视化编辑。
3. 编辑完成后点击右侧 **内核校验（v1.19.35）** 运行真实 `mihomo -t` 校验；确认无误后点击 **下载配置** 或 **复制**。
4. 使用完毕可点击右上角 **退出登录** 销毁浏览器会话 Cookie。

> **反向代理提示**：如果通过群晖自带反向代理以 HTTPS 访问，默认 `NAS_COOKIE_SECURE=auto` 会根据 `X-Forwarded-Proto: https` 自动为会话 Cookie 启用 `Secure` 属性；若反向代理位于 Docker 网桥或本机，建议同时设置 `TRUSTED_PROXIES=127.0.0.1,172.16.0.0/12` 以确保按真实客户端 IP 限流。

---

## 环境变量说明

| 变量名 | 是否必填 | 默认值 | 说明 |
|---|---|---|---|
| `NAS_AUTH_PASSWORD` | **必填** | 无（为空拒绝启动） | 同源页面与 API 的本地访问密码 |
| `NAS_AUTH_USERNAME` | 可选 | 空（仅密码登录） | 设置后登录页需同时输入用户名和密码 |
| `NAS_SESSION_SECRET` | 可选 | 启动随机生成 32 字节 | 会话 Cookie HMAC-SHA256 签名密钥 |
| `NAS_SESSION_TTL` | 可选 | `24h` | 登录会话有效期 |
| `NAS_COOKIE_SECURE` | 可选 | `auto` | Cookie `Secure` 标志：`auto` / `true` / `false` |
| `PORT` | 可选 | `8080` | 容器内监听端口 |
| `MIHOMO_VALIDATE_TIMEOUT` | 可选 | `10s` | 单次 `mihomo -t` 超时上限 |
| `NAS_VALIDATE_MAX_BYTES` | 可选 | `2097152`（2 MiB） | 单次校验请求体最大字节数（硬上限 8 MiB） |
| `NAS_VALIDATE_MAX_CONCURRENCY` | 可选 | `2` | 同时执行的 `mihomo -t` 最大并发数（1–8） |
| `NAS_VALIDATE_RATE_LIMIT` | 可选 | `20` | 每 IP 每分钟最大校验次数 |
| `NAS_LOGIN_RATE_LIMIT` | 可选 | `10` | 每 IP 每分钟最大登录尝试次数 |
| `TRUSTED_PROXIES` | 可选 | 空（不信任代理头） | 可信反向代理 IP/CIDR（逗号分隔） |

---

## 已知限制

- 配置草稿保存在浏览器本地 `localStorage` 中，不跨设备同步，清空浏览器站点数据前请先下载导出 YAML。
- 为避免将 NAS 容器变成第三方请求代理（SSRF 风险），NAS 本地模式隐藏了「通过服务端拉取第三方订阅链接」功能；请直接使用「上传/粘贴 YAML」或在「代理集合（`proxy-providers`）」中以原生 HTTP 订阅源方式填写 URL。
- `mihomo -t` 仅验证 YAML 语法、字段合法性、策略组/规则引用和内置 geodata 匹配，不会实际联网拉取 HTTP 订阅源内容，也不会启动代理或 TUN 设备。

---

## 开源许可

本项目沿用原仓库 **MIT License**（Copyright (c) 2026 K），详见根目录 [LICENSE](LICENSE)。
