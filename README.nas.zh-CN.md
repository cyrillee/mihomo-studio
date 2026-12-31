# Mihomo Studio · 群晖 NAS（DS224+）单容器本地编辑、校验与直连订阅发布指南

本模式面向 **Synology DS224+（Intel Celeron J4125 / `linux/amd64`）** 等家用 NAS，提供 **单个轻量 Docker 容器**，保留 Mihomo Studio 原有中文可视化编辑能力，内置真实 `mihomo -t` 内核校验，并支持 **从编辑器直接发布稳定订阅链接给 OpenClash / Stash 拉取**（替代手动上传 YAML 到图床/EasyImage），**不包含 PostgreSQL、GitHub OAuth 或代理运行服务**。

---

## 核心特性

- **原版可视化编辑器（默认中文）**：
  - 保留通用设置、DNS、TUN、代理节点、原生多 HTTP 订阅源 `proxy-providers`、策略组 `use` / `filter` / `exclude-filter`、规则集 `rule-providers`、规则与 YAML 导入/导出。
  - **未知高级字段防丢弃**：如 `dialer-proxy`（代理节点、策略组、`proxy-providers` 顶层及 `override`）、`interface-name`、`smux`、TUN/DNS/规则集扩展字段及未知顶层节均完整保留。
  - **跨浏览器继续编辑**：编辑草稿默认保存在当前浏览器本地（`localStorage`）；当你在公司或另一台浏览器登录管理端时，可在 **「发布订阅」** 面板点击 **「载入已发布配置到编辑器」**（经管理端登录态鉴权，无需填写订阅令牌），直接从 NAS 拉取当前已发布 YAML 到可视化编辑器继续修改，若本地存在未保存草稿会弹出确认提示。
- **真实 Mihomo 内核校验（区别于前端校验）**：
  - 固定内置 **Mihomo `v1.19.35`（`linux-amd64-compatible`）**（构建阶段强制验证上游发布包 SHA-256），兼容 Intel J4125（无需 AVX2）。
  - 镜像内置经 SHA-256 校验的 `country.mmdb`、`geoip.dat`、`geosite.dat`、`ASN.mmdb`（来源 `GeoLite2-ASN.mmdb`），`GEOIP` / `GEOSITE` / `IP-ASN` 与 `geodata-mode` 规则均可完全离线通过校验。
  - 子进程输出在捕获过程中即做上限裁剪（防异常大输出撑爆内存），使用最小环境变量和独立 `/tmp` 临时目录并自动清理，且不访问 `/data`。
  - **校验边界说明**：`mihomo -t` 仅离线校验 YAML 语法、字段结构、策略引用与内置 geodata，**不会发起网络请求，也不证明上游订阅链接可达或代理节点在线可用**。
- **显式一键发布与强原子持久化**：
  - 编辑器右上角提供独立的 **「发布订阅」** 按钮：点击发布时，服务端先对当前精确 YAML 再次执行真实 `mihomo -t` 校验。
  - **不可变世代文件 + 单次原子指针提交**：校验通过的 YAML 会先写入不可变文件 `/data/gen-<rev>-<sha256前16位>.yaml` 并 `fsync`，随后单次原子替换提交指针 `/data/state.json` 并对 `/data` 目录执行 `fsync`。读取和重启恢复时均验证大小与 SHA-256，并自动清理中断残留临时文件。**任何校验失败、磁盘写错或异常断电都不会产生“新 YAML 配旧元数据”的撕裂状态，上次已发布配置始终完整保留**。
  - 生成 **256 位高熵不可猜测令牌**的稳定订阅地址，**跨重复发布、容器重启与镜像更新保持不变**，并支持随时手动 **轮换令牌（Rotate）** 或 **撤销链接（Revoke）**。
- **双端口严格隔离与安全默认**：
  - **宿主机默认仅绑定 `127.0.0.1`**：管理端口（`127.0.0.1:18080` → 容器 `8080`）与独立订阅端口（`127.0.0.1:18081` → 容器 `8081`）默认仅回环监听，防止绕过群晖反向代理和 IP 白名单直接暴露。
  - **独立订阅下载端口（容器 `8081`）**：**仅响应 `GET/HEAD /sub/<token>`**，OpenClash / Stash 凭有效令牌直接拉取原始 YAML，无需管理端登录；**所有管理页面、静态资源、API（含 `/api/v1/local-sub/content`）及 `/healthz` 一律返回 `404`**。
  - **零泄露与最小权限**：无硬编码密码（未设 `NAS_AUTH_PASSWORD` 拒绝启动），容器自身日志自动将 `/sub/<token>` 脱敏为 `/sub/<redacted>`，不打印密码、令牌或 YAML 内容；容器使用 `distroless/static:nonroot`（无 shell）、只读根文件系统、`cap_drop: [ALL]`、`no-new-privileges:true`，不运行代理或 TUN。

---

## 获取镜像（GitHub Actions 自动验证与手动发布）

本仓库工作流（`.github/workflows/nas-image.yml`）分为两个严格隔离的阶段：

- **PR 自动验证路径（`pull_request` → `main`）**：仅拥有 `contents: read` 权限，不触碰任何发布凭据，也不推送镜像；自动完成标签校验脚本测试、Vitest、TypeScript/Vite 生产构建、Go `vet`/`-race` 测试、`linux/amd64` 镜像构建与 `scripts/nas-smoke.sh` 真实内核容器冒烟测试。
- **手动发布路径（`workflow_dispatch`）**：在个人 fork（`cyrillee/mihomo-studio`）页面打开 **Actions** → 选择 **Build & Publish NAS Local Editor Image (linux/amd64)** → 点击 **Run workflow**（选择 `nas-local-editor` 分支，自定义合法 Docker 标签如 `nas-v1.19.35`）。
  - 仅在 `validate-and-smoke` 全部通过后才会进入 `publish` 任务产出：
    - **方式 A（GHCR 拉取）**：`ghcr.io/cyrillee/mihomo-studio:nas-v1.19.35` 与 `ghcr.io/cyrillee/mihomo-studio:sha-<短哈希>`（仅使用内置 `GITHUB_TOKEN` + `packages: write`，无需组织 secrets）。
    - **方式 B（离线 tar 包导入）**：在 Actions 运行页底部 **Artifacts** 下载 `mihomo-studio-nas-linux-amd64-*.tar.gz`（附 `.sha256` 校验文件）。

### 镜像同步到私有容器仓库（可选，不重新构建）

如需将已通过真实内核冒烟测试的镜像同步到你的私有容器仓库（供群晖免代理/内网快速拉取），可使用独立手动工作流 `.github/workflows/nas-mirror.yml`（**Mirror Verified NAS Image to Private Registry**）：

1. **提前配置 3 个仓库级 Actions Secrets**（**Settings → Secrets and variables → Actions → New repository secret**，切勿将私有地址或凭据写入代码/文档）：
   - `REGISTRY_HOST`：私有仓库域名或 `域名:端口`（**不含** `https://` 与末尾 `/`）
   - `REGISTRY_USERNAME`：私有仓库登录用户名
   - `REGISTRY_PASSWORD`：私有仓库登录密码或访问令牌
   - 若缺失任意一项，工作流在预检阶段会直接中止并明确提示缺少的 Secret 名称（不会输出任何值）。
2. **手动触发同步（仅限 `main` 分支 `workflow_dispatch`）**：在 **Actions → Mirror Verified NAS Image to Private Registry → Run workflow** 中选择 `main` 分支并确认：
   - `source_run_id`：已成功的 `nas-image.yml` 手动运行 ID（当前 `v1.19.35` 默认 `51509129119`）
   - `image_tag`：源运行产出的版本标签（默认 `nas-v1.19.35`）
   - `expected_commit`：源运行对应的 40 位 `main` 提交哈希（默认 `6614bcc90d5807b3763eb002a8dba43c2785d5ad`）
3. **零重建与防覆盖安全校验**：工作流仅在 `refs/heads/main` 的手动触发下执行同步，且仅需只读权限（`contents: read`、`actions: read`）；会核对 `nas-image.yml` 的 `workflow_id`、仓库、`workflow_dispatch`、`completed`/`success`、`main` 分支、预期 commit、tar `.sha256` 与加载后的 `linux/amd64` Image ID/双标签。推送前会对目标双标签执行 **Fail-Closed 预检**：若目标标签已存在且 config digest 与已验证镜像一致则跳过该标签推送；若目标标签已指向不同镜像，或出现鉴权/网络等非明确不存在错误，则在写入任一标签前直接中止，仅推送确认不存在的目标标签。PR 触发仅运行脚本单测，绝不读取 Secrets 或推送镜像。
4. **群晖侧使用**：同步完成后，在群晖 `.env` 中设置 `MIHOMO_STUDIO_IMAGE=<你的私有仓库>/cyrillee/mihomo-studio:nas-v1.19.35` 即可通过 `docker-compose.nas.yml` 拉取。

---

## 群晖 DS224+（Container Manager）部署步骤

### 1. 准备持久化目录与 `.env`

在群晖中新建目录（例如 `/volume1/docker/mihomo-studio-nas`），放入 `docker-compose.nas.yml`，并创建 `data` 子目录供容器非 root 用户（UID/GID `65532`）持久化已发布配置与状态：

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

# 【可选】自定义会话签名密钥（建议 32 位以上随机字符串）；为防止已退出会话在重启后复活，每次容器启动会生成独立随机世代，重启后管理端需重新登录（订阅链接与 /data 数据不受影响）
# NAS_SESSION_SECRET=请替换为随机长字符串

# 【推荐】OpenClash / Stash 实际访问的反向代理 HTTPS 域名与外部端口（以下仅为占位示例，请替换为你的真实反代地址）
NAS_SUB_BASE_URL=https://sub.example.com:8443

# 【默认仅回环】默认绑定 127.0.0.1（推荐配合本机群晖反向代理使用）
# 如确需局域网内不经反代直接访问，可显式改为群晖局域网 IP（例如 192.168.1.10）或 0.0.0.0：
# NAS_ADMIN_BIND=127.0.0.1
# NAS_SUB_BIND=127.0.0.1
NAS_PORT=18080
NAS_SUB_PORT=18081

# 【推荐】本机反向代理转发时信任 127.0.0.1，保证限流按真实客户端 IP 计数（若反代在 Docker 网桥请追加网段）
TRUSTED_PROXIES=127.0.0.1
```

### 2. 导入镜像或直接启动

- **若使用离线 tar 包**：在群晖 **Container Manager → 映像 → 新增 → 从文件添加** 上传 `.tar.gz`（或 SSH 执行 `docker load -i mihomo-studio-nas-linux-amd64-*.tar.gz`）。
- **启动容器**：

```bash
docker compose -f docker-compose.nas.yml up -d
```

### 3. 群晖反向代理、IP 白名单与外部日志脱敏（重要）

| 端口 | 宿主机默认绑定 | 容器端口 | 用途 | 推荐暴露方式 |
|---|---|---|---|---|
| **管理端** | `127.0.0.1:18080` | `8080` | 可视化编辑、登录门禁、`mihomo -t` 校验、发布/载入/轮换/撤销 | 保持 `127.0.0.1` 绑定，接入你现有的 **IP 白名单反向代理**（保留公司/家庭访问白名单策略） |
| **订阅端** | `127.0.0.1:18081` | `8081` | 仅提供 `GET/HEAD /sub/<token>` 下载已发布 YAML | 保持 `127.0.0.1` 绑定，反向代理至 `NAS_SUB_BASE_URL` 对应的 HTTPS 域名与外部端口 |

> **如何显式开启局域网直连（可选）**：仅当你希望局域网设备不经过反向代理直连容器端口时，才在 `.env` 中设置 `NAS_ADMIN_BIND=192.168.x.x`（推荐绑定到群晖内网 IP 而非公网网卡）或 `NAS_SUB_BIND=192.168.x.x`，并注意这会绕过反向代理上的 IP 白名单规则。

> **防止外部反向代理记录订阅令牌到访问日志（强烈建议）**：
> 虽然本容器内部日志已自动将 `/sub/<token>` 脱敏为 `/sub/<redacted>`，但订阅令牌位于 URL 路径中，**群晖 DSM 内置 Nginx / Caddy / 外部反向代理的默认 access log 仍可能记录完整请求路径**。
> 请在订阅端反向代理路由上关闭访问日志，或仅记录脱敏路径，例如在 Nginx 自定义配置中为 `/sub/` 关闭访问日志：
>
> ```nginx
> location ^~ /sub/ {
>     access_log off;
>     proxy_pass http://127.0.0.1:18081;
>     proxy_set_header Host $host;
>     proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
>     proxy_set_header X-Forwarded-Proto $scheme;
> }
> ```
>
> 若使用群晖 DSM「控制面板 → 登录门户 → 高级 → 反向代理服务器」，可定期检查或关闭该反代站点对应的 Nginx 访问日志（如在 `/etc/nginx/sites-enabled/` 对应自定义配置段或独立反代容器中对 `/sub/` 设置 `access_log off;`），并避免将反代日志同步到第三方日志平台。如怀疑令牌曾出现在日志中，随时在管理端点击 **「轮换令牌」** 立即作废旧令牌。

### 4. 日常编辑、跨设备同步与发布流程

1. 打开管理端地址，输入 `.env` 中设置的本地密码登录。
2. **在第二台浏览器（例如公司电脑与家里电脑切换）编辑时**：点击右上角 **「发布订阅」→「载入已发布配置到编辑器」**，即可把 NAS 当前已发布版本完整载入可视化编辑器继续修改（如当前浏览器已有未保存修改，会先弹窗确认）。
3. 编辑完成后，可先点击 **「内核校验（v1.19.35）」** 预检，再点击 **「发布订阅」→「校验并发布当前配置」**。
4. 服务端会使用真实 `mihomo -t` 再次校验当前精确 YAML：
   - **通过**：原子写入新世代文件并切换 `/data/state.json`，复制面板中的稳定订阅链接填入 **OpenClash / Stash** 即可（后续重复发布链接不变）。
   - **失败**：弹窗直接展示报错行号与原因，上次正常版本保持原样不受影响。
5. 如怀疑订阅链接泄露，在「发布订阅」弹窗点击 **「轮换令牌」**（立即作废旧链接并签发新链接）或 **「撤销链接」**（立即停止外部拉取）。

---

## 环境变量说明

| 变量名 | 是否必填 | 默认值 | 说明 |
|---|---|---|---|
| `NAS_AUTH_PASSWORD` | **必填** | 无（为空拒绝启动） | 管理端同源页面与 API 的本地访问密码 |
| `NAS_AUTH_USERNAME` | 可选 | 空（仅密码登录） | 设置后登录页需同时输入用户名和密码 |
| `NAS_SESSION_SECRET` | 可选 | 启动随机生成 32 字节 | 会话 Cookie HMAC-SHA256 签名密钥（为防已注销会话重启复活，每次启动生成独立随机世代，重启后需重新登录；不影响订阅令牌与 `/data`） |
| `NAS_SESSION_TTL` | 可选 | `24h` | 登录会话有效期 |
| `NAS_COOKIE_SECURE` | 可选 | `auto` | Cookie `Secure` 标志：`auto` / `true` / `false` |
| `NAS_ADMIN_BIND` | 可选（Compose） | `127.0.0.1` | 宿主机管理端口绑定地址（局域网直连时显式改为内网 IP） |
| `NAS_SUB_BIND` | 可选（Compose） | `127.0.0.1` | 宿主机订阅端口绑定地址（局域网直连时显式改为内网 IP） |
| `PORT` | 可选 | `8080` | 容器内管理端监听端口（不可与 `SUB_PORT` 相同） |
| `SUB_PORT` | 可选 | `8081` | 容器内独立订阅下载监听端口（仅 `/sub/<token>`） |
| `NAS_DATA_DIR` | 可选 | `/data` | 已发布 YAML 世代文件与 `state.json` 的持久化目录 |
| `NAS_SUB_BASE_URL` | 推荐 | 空（仅显示相对路径） | 订阅端外部 HTTPS 反代地址与端口（如 `https://sub.example.com:8443`） |
| `SUB_RATE_LIMIT` | 可选 | `60` | 订阅下载端每 IP 每分钟最大请求数 |
| `MIHOMO_VALIDATE_TIMEOUT` | 可选 | `10s` | 单次 `mihomo -t` 超时上限 |
| `NAS_VALIDATE_MAX_BYTES` | 可选 | `2097152`（2 MiB） | 单次校验/发布请求体最大字节数（硬上限 8 MiB） |
| `NAS_VALIDATE_MAX_CONCURRENCY` | 可选 | `2` | 同时执行的 `mihomo -t` 最大并发数（1–8） |
| `NAS_VALIDATE_RATE_LIMIT` | 可选 | `20` | 管理端校验/发布每 IP 每分钟限流 |
| `NAS_LOGIN_RATE_LIMIT` | 可选 | `10` | 每 IP 每分钟最大登录尝试次数 |
| `TRUSTED_PROXIES` | 推荐 | `127.0.0.1`（Compose 默认） | 可信反向代理 IP/CIDR（逗号分隔） |

---

## 已知限制

- 编辑草稿保存在当前浏览器本地 `localStorage` 中；编辑器顶部标题可自定义配置名称（仅存为草稿与发布元数据，不写入 YAML）。跨设备/跨浏览器编辑可在首页「已发布配置」列表中直接点击任意最近 10 次发布记录的「打开编辑」（或在编辑器「发布订阅 → 载入已发布配置到编辑器」拉取当前生效版本）。
- 服务端仅保持一份当前生效的订阅链接与文件指针，并在 `/data` 中保留最近 **10 次** 成功发布的不可变历史快照（仅在原子提交后自动清理更早的未引用快照）；打开历史版本仅载入到新编辑器草稿，不会自动发布或轮换令牌。如需更长期归档，建议对 NAS `./data` 目录启用群晖快照。
- `mihomo -t` 仅离线校验 YAML 语法、字段合法性、策略组/规则引用和内置 geodata，**不联网拉取 HTTP `proxy-providers` 内容，也不证明代理节点在线或可连通**，亦不启动代理或 TUN。

---

## 开源许可与第三方组件声明

**注意：请勿将整个 Docker 容器镜像视为单一 MIT 许可。** 镜像同时包含 MIT 许可的 Mihomo Studio 代码与 GPL-3.0 许可的上游 `mihomo` 二进制及 geodata 数据（SPDX 组合标识：`MIT AND GPL-3.0-only AND CC-BY-SA-4.0`），完整许可文本均已随镜像打包至容器内 `/usr/local/share/licenses/`，详见 [deploy/THIRD_PARTY_NOTICES.md](deploy/THIRD_PARTY_NOTICES.md)：

- **Mihomo Studio 应用与 NAS 后端代码**：沿用原仓库 **MIT License**（Copyright (c) 2026 K），见根目录 [LICENSE](LICENSE)。
- **MetaCubeX / mihomo `v1.19.35`**：**GNU General Public License v3.0（GPL-3.0）**，以未修改独立子进程形式内置于 `/usr/local/bin/mihomo`（发布包 `mihomo-linux-amd64-compatible-v1.19.35.gz` SHA-256：`798912cbd19709af3851cfa774870c60750f6475d78dbf3379b56c68cd81ed6f`），对应源码见 <https://github.com/MetaCubeX/mihomo/tree/v1.19.35>。
- **MetaCubeX / meta-rules-dat**：**GPL-3.0**（<https://github.com/MetaCubeX/meta-rules-dat>），包含 `country.mmdb`、`geoip.dat`、`geosite.dat` 与 `GeoLite2-ASN.mmdb`（安装路径 `/usr/local/share/mihomo/ASN.mmdb`）。
- **MaxMind GeoLite2 数据声明**：随 `meta-rules-dat` 分发的 `GeoLite2-ASN.mmdb` 与 `country.mmdb` 包含由 MaxMind 创建的 GeoLite2 数据（<https://www.maxmind.com>，CC BY-SA 4.0）。
