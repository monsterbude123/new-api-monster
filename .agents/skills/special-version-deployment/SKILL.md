---
name: "special-version-deployment"
description: "为学校/机构定制 new-api 部署版本：从开发分支切出独立 git worktree，替换 logo 与产品名称，按参考图调整主题 CSS token，验证构建并产出容器镜像。触发词：'学校部署版本 / 定制部署 / 白标 / 换 logo / 换主题色 / 构建部署镜像 / deployment image'。"
---

# special-version-deployment — 学校/机构定制部署版本

这个 skill 把「一次定制」固化成「一条可重复执行的流水线」：

```
开发版本(分支)  ──►  独立 worktree  ──►  应用 branding profile  ──►  构建镜像
```

每次发布一个新学校的部署版本，**不需要再手改一遍代码**：换一份 profile，换一个分支名，重新跑一次脚本。

> **什么时候 invoke**：用户说"给某学校做一个部署版本 / 定制版 / 白标版本 / 换 logo 和主题色 / 出部署镜像"时。
> 纯粹的日常功能开发走 `new-api-dev`；纯镜像运维走 `image-build-and-deploy`。本 skill 只管**品牌层定制 + 部署产出**。

---

## §0 FIRST ACTION（强制）

动手前先确认三件事，缺任何一项就问用户（不要猜）：

| 输入 | 说明 | 默认值 |
| --- | --- | --- |
| **开发版本** | 从哪个分支/ref 切出（`git log` 确认它是要发布的功能版本） | 当前分支 |
| **品牌 profile** | 产品名 / logo / 主题 token | `profiles/special-version-deployment-example.json` |
| **镜像名** | `name:tag` | `new-api-<profileId>:latest` |

拿到输入后**直接执行 §2**，不要先手工改代码——手工改出来的定制下次没法复用。

---

## §1 定制范围（受保护标识边界）

`AGENTS.md` Core Rule 9 保护 **new-api / QuantumNous** 的身份与归属，`loc-rule.md` §2.3 明确"可加 Forked from 标注，但不得删除原有归属"。所以定制分成两类：

### 会被替换（部署版本自己的产品身份）

| 位置 | 作用 |
| --- | --- |
| `web/index.html` | `<title>` / `meta[name=title]` / `meta[name=description]` |
| `web/src/lib/constants.ts` | `DEFAULT_SYSTEM_NAME` / `DEFAULT_LOGO` |
| `web/src/components/layout/components/footer.tsx` | 页脚展示名回退值 |
| `web/src/components/layout/components/system-brand.tsx` | 侧边栏/顶栏展示名回退值 |
| `web/src/assets/logo.tsx` | 内联 SVG 的 `<title>` |
| `common/constants.go` | `SystemName` / `Logo` 默认值（后端 `/api/status` 下发） |
| `web/public/<logo>` | logo 资源（随镜像打包，运行时也能当 favicon） |
| `web/rsbuild.config.ts` | `html.favicon` 指向新的 logo |
| `web/src/styles/theme.css` | `:root` / `.dark` 的主题 token |

### 不会被替换（上游归属与技术引用）

- 全部 license header / `LICENSE` / `NOTICE` / `THIRD-PARTY-LICENSES.md`
- 页脚 `© 年份 New API` 的上游仓库链接与致谢文案
- About 页的上游仓库链接
- 渠道类型 #60「New API」这一**上游产品名**及其渠道说明文案
- README、Go module path、package 名、镜像名、CI 引用

> **不要做全局 find-and-replace。** 把 "New API" 当字符串全量替换会把上游归属和「把请求转发到另一台 new-api 网关」的技术语义一起改坏。定制走 `apply-branding.mjs` 的锚点列表，每一项都可审计。

### 主版本 / 部署版的边界

**定制产物只存在于部署分支，绝不回流主版本。** 部署是临时版本，随时可以从开发版本重跑一次。

| 位置 | 放什么 | 提交到主版本吗 |
| --- | --- | --- |
| 主版本（开发分支） | skill 脚本、模板、**profile 配置** | ✅ 只进 `.agents/skills/special-version-deployment/` |
| 部署分支 `deploy/<id>`（独立 worktree） | 定制后的代码 + 该版本的 logo 二进制 | ❌ 永不合并回开发分支 |
| 目标机 | 镜像 + compose + `.env` + 数据目录 | ❌ 只存在于部署机 |

具体表现：

- **logo 图片不进主版本**：`web/public/logo.jpg` 只在部署分支生成；主版本的 `web/public/logo.png` 始终是上游默认图。
- **改名 / 改主题不进主版本**：`common/constants.go`、`web/index.html`、`web/src/lib/constants.ts`、`web/src/styles/theme.css` 这些上游文件的改动只存在于部署分支。
- **主版本随时可重建部署版**：`new-deployment.sh --force` 会把 worktree 重置到开发分支再走一遍定制，所以部署版本永远是"某个开发版本 + 一份 profile"的产物，不携带历史定制残留。
- **镜像不进公共仓库**：镜像只在本地构建 + `docker save` 直推目标机，不 push 到任何共享 registry。

> 提交前自查：`git diff --stat <开发基线>..<开发分支>` 应当**只有** `.agents/skills/special-version-deployment/**`（以及 `loc-skills-pick.md` 的一行登记）。出现 `web/`、`common/` 下的文件就说明定制污染了主版本。

---

## §2 执行流程

```bash
# 从开发分支切出定制工作树，应用 profile，验证并出镜像
bash .agents/skills/special-version-deployment/scripts/new-deployment.sh \
  --base newapi924-1015 \
  --profile .agents/skills/special-version-deployment/profiles/special-version-deployment-example.json \
  --worktree ../new-api-special-version-deployment-example \
  --branch deploy/special-version-deployment-example \
  --image new-api-special-version-deployment-example:2026-10-29
```

脚本按顺序做 5 件事，任何一步失败即中止：

1. **准备 worktree**——目录不存在就 `git worktree add -b <branch>`；已存在且带 `--force` 时 `reset --hard <base>` + `clean -fd`（丢弃旧定制，从开发版本重新走一次）。
2. **应用 branding**——调用 `apply-branding.mjs`，逐项锚点替换 + 下载 logo + 改主题 token。
3. **验证**——`bun install --frozen-lockfile && bun run build`（前端）→ `GOWORK=off go build .`（后端；依赖 `web/dist`，所以前端必须先构建）。
4. **提交**——在部署分支上提交定制（`--no-commit` 可跳过）。
5. **出镜像**——`docker build -t <image> <worktree>`。

常用开关：`--skip-verify`（跳过构建校验）、`--skip-image`（只做定制不出镜像）、`--force`（重置已有 worktree）、`--no-commit`。

### 只做定制、不建 worktree

调试 profile 时可以先在当前目录干跑：

```bash
node .agents/skills/special-version-deployment/scripts/apply-branding.mjs \
  --target . --profile <profile.json> --dry-run
```

`--dry-run` 只报告将要发生的改动；不加 `--dry-run` 则真实落盘（**幂等**，重复跑第二次全部报 `unchanged`）。

---

## §3 写一份新的 profile（每个部署版本 = 一个 profile 文件）

**新增一个部署版本 = 复制一份 profile 改内容，不改代码。** 产品名、logo、主题色、部署位置全部在 profile 里。

复制 `profiles/special-version-deployment-example.json` 改四块：

```jsonc
{
  "id": "xxx-school",                    // 决定默认分支名 / worktree 名 / 镜像名前缀
  "displayName": "XXX学院大模型服务平台（TokenHub）",
  "product": {
    "name": "XXX学院大模型服务平台（TokenHub）",  // 产品名（前后端展示名、文档标题）
    "description": "……",                 // 首页 meta description
    "logo": {
      "sourceUrl": "https://…/logo.jpg",  // 直接可访问的 logo 图片
      "fileName": "logo.jpg",             // 落到 web/public/ 的文件名
      "publicPath": "/logo.jpg"           // 前端 / 后端默认 logo
    }
  },
  "deployment": {                         // 可选：这一版部署在哪、叫什么、哪个端口
    "imageName": "new-api-xxx-school",
    "remoteDir": "/opt/xxx-ai-gateway",
    "project": "xxx-ai-gateway",
    "containerName": "xxx-ai-gateway",
    "hostPort": 3100,
    "timezone": "Asia/Shanghai"
  },
  "currency": {                           // 可选：金额展示口径（符号 / 币种 / 汇率）
    "displayType": "CNY",                // USD | CNY | TOKENS | CUSTOM
    "symbol": "￥",                       // 本土化符号（中文习惯用全角￥）
    "usdExchangeRate": 7.3               // 1 USD = X CNY
  },
  "theme": {
    "light": { "--primary": "oklch(...)" },   // 浅色模式 token 覆盖
    "dark":  { "--primary": "oklch(...)" }    // 深色模式 token 覆盖
  }
}
```

### currency 块做了什么

金额展示默认是 USD（`$`）。给 profile 加 `currency` 块后，定制脚本会同时改**后端默认值**和**前端默认值**：

| 位置 | 改动 |
| --- | --- |
| `setting/operation_setting/general_setting.go` | `QuotaDisplayType` 默认值、CNY 符号、自定义符号 |
| `setting/operation_setting/payment_setting_old.go` | `USDExchangeRate` 默认值 |
| `web/src/stores/system-config-store.ts` | `DEFAULT_CURRENCY_CONFIG` 的展示类型 / 汇率 / 符号 |
| `web/src/lib/currency.ts` | Intl 输出的窄符号 `¥`(U+00A5) 归一化为全角 `￥`(U+FFE5) |

要点：

- **改的是默认值，不是运行时配置**：管理员在「系统设置 → 通用设置 → 额度显示类型」里改的话，以管理员为准。所以这套定制适合"新装的空库"；已经有数据的库需要在管理后台改一次。
- 后端 `/api/status` 下发 `quota_display_type` / `usd_exchange_rate`，前端优先用后端值，前端默认值只是加载期的兜底——两边都改才不会闪。
- `displayType` 用 `CUSTOM` 时，`symbol` 就是显示的符号、`usdExchangeRate` 就是该符号对美元的汇率。

**只改名字或 logo 时**（同一个部署版本）：

```bash
# 1) 改 profile 里的 product.name / product.logo
# 2) 重新定制（worktree 会被重置到开发版本再走一遍）
bash .agents/skills/special-version-deployment/scripts/new-deployment.sh \
  --base newapi924-1015 --profile <profile.json> --force
# 3) 重新出镜像并推同一台目标机（目录、端口、容器名都不变 → 原地升级）
```

`deployment` 块里的字段会经 `scripts/render-deploy-env.mjs` 渲染成 compose 的 `.env`：

```bash
node .agents/skills/special-version-deployment/scripts/render-deploy-env.mjs \
  --profile <profile.json> --out <部署目录>/.env [--keep-secret]
```

`--keep-secret` 会沿用目标文件里已有的 `SESSION_SECRET`——**只换名字/logo 时务必带上**，否则所有用户会话会被登出。

token 语义、取值口径、怎么对着参考图取色见 `references/theming.md`。

---

## §4 部署到远端（一体 compose）

镜像出好后，把「镜像 + compose + .env」推到目标机并拉起来。
**目标机没有 PostgreSQL / Redis 时走单容器 SQLite 模式**（模板：`templates/docker-compose.school.yml`）。

> 目标机的 IP / 用户 / 端口与部署目录不写进本仓库：一律从仓库根 `.agents/.env` 读取（`SSH_HOST` / `SSH_USER` / `SSH_PORT` / `SSH_PASSWORD` / `SSH_KEY_PATH`），部署目录取 profile 的 `deployment.remoteDir`，对外端口取 `deployment.hostPort`。
> `.agents/.env` 已被 `.gitignore` 排除，密码只落在那里。

### 4.1 目标机没有 Docker 时先装

```bash
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "SUDO:export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq docker.io docker-compose-v2 && systemctl enable --now docker && usermod -aG docker \$USER && docker --version && docker compose version"
```

`SUDO:` 前缀表示用 `sudo -S` 跑，密码从 `.agents/.env` 经 stdin 送入，不落到命令行。
装完 `docker.io` + `docker-compose-v2`（Ubuntu 官方源）即可，**不必**加 Docker 官方源。
把用户加进 `docker` 组后可以免 sudo 跑 docker。

### 4.2 准备 compose + .env

```bash
cp .agents/skills/special-version-deployment/templates/docker-compose.school.yml <部署目录>/
cp .agents/skills/special-version-deployment/templates/.env.school.example <部署目录>/.env
#    然后填 SESSION_SECRET=$(openssl rand -hex 24)，别提交 .env
```

### 4.3 传镜像 + 起服务

```bash
# 本地打包镜像（不进镜像仓库）
docker save new-api-<profileId>:latest | gzip -6 > /tmp/cqie-image.tar.gz

# 远端目录先建好（/opt 通常要 root）
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "SUDO:mkdir -p /opt/<profileId>-ai-gateway && chown \$USER:\$USER /opt/<profileId>-ai-gateway"

# 推文件（密码认证走 SSH_ASKPASS，实测 ~10MB/s）
python .agents/skills/special-version-deployment/scripts/scp_upload.py <本地 compose> /opt/<profileId>-ai-gateway/docker-compose.school.yml
python .agents/skills/special-version-deployment/scripts/scp_upload.py <本地 .env>    /opt/<profileId>-ai-gateway/.env
python .agents/skills/special-version-deployment/scripts/scp_upload.py /tmp/cqie-image.tar.gz /tmp/cqie-image.tar.gz

# 远端 load + up
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "gzip -dc /tmp/cqie-image.tar.gz | docker load && rm -f /tmp/cqie-image.tar.gz"
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "cd /opt/<profileId>-ai-gateway && docker compose -p <profileId>-ai-gateway -f docker-compose.school.yml up -d"
```

> `scp_upload.py` 优先用 `SSH_KEY_PATH`；只有密码时才启用 SSH_ASKPASS（用完即删，不落仓库）。
> 链路偶发 banner 读超时/连接重置，`ssh_run.py` 内置了重试。

远端落地结构：

```
/opt/<profileId>-ai-gateway/
├── docker-compose.school.yml   # 单容器定义
├── .env                        # SESSION_SECRET / HOST_PORT / IMAGE
├── data/                       # SQLite 主库（容器 /data）
└── logs/                       # 运行日志（容器 /app/logs）
```

要点：

- **端口**：`HOST_PORT` 决定宿主机端口（默认 3100），容器内固定 3000。选端口前先 `ss -lnt` 看占用——同机往往已有别的 new-api 实例占着 3000。
- **数据**：`./data` 与 `./logs` 是 bind mount，`docker compose down` 不丢数据；换镜像只需 `docker compose up -d`。
- **健康检查**：模板用 `wget http://localhost:3000/api/status` 判活（镜像自带 wget），`docker compose ps` 显示 `healthy` 即就绪。
- **不设 `SQL_DSN`** 就是 SQLite 模式；需要 PostgreSQL 时再加 `postgres` 服务并把 `SQL_DSN` 指过去。

部署后必查：

```bash
# 远端
docker compose -p <project> -f docker-compose.school.yml ps
docker compose -p <project> -f docker-compose.school.yml logs --tail 50
curl -s http://127.0.0.1:<HOST_PORT>/api/status | grep -o '"system_name":"[^"]*"'
```

> **推错机器的善后**：装错的实例必须清干净——`docker compose down --remove-orphans`、
> `rm -rf <远端目录>`、`docker rmi <镜像>`，确认 `docker ps -a` 与 `docker images` 里没有残留。


---

## §5 校验清单

出镜像前逐条确认：

- [ ] `curl -sI <logo.sourceUrl>` 返回 200，且图片是**接近正方形**的图（界面里 logo 渲染成 24–32px 圆形/圆角方块，长宽比失真会糊）
- [ ] 页头 / 侧边栏 / 登录页 / 页脚四处都显示新产品名与新 logo
- [ ] 浅色与深色两套主题下主色、图表色、焦点环都落在参考图色系里
- [ ] `git -C <worktree> status --short` 只剩预期改动（logo 二进制 + 若干文本文件）
- [ ] `docker run` 起来后 `/api/status` 返回的 `system_name` / `logo` 是定制值
- [ ] 页脚仍保留上游 new-api 的归属链接（Rule 9 要求）
- [ ] 远端 compose `ps` 显示 `healthy`，`logs` 无 panic / DB 迁移报错

---

## §6 故障排查

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `anchor-missing` | 上游改了常量位置，profile 变换器的锚点失效 | 按报错里的文件行号更新 `apply-branding.mjs` 的 `edits` 列表 |
| `tokens not present in upstream stylesheet` | profile 里写了上游没有的 token | 删掉该 token，或加 `--best-effort` 跳过 |
| logo 下载失败 | 网络不通 / URL 失效 | 先在浏览器打开确认 URL；离线环境用 `--offline` + 手动放好 `web/public/<file>` |
| `go build` 报 `web/dist` 缺失 | 前端没构建 | 先跑 `cd web && bun install && bun run build` |
| 镜像里 logo 是旧的 | 浏览器缓存了 favicon | 后端 `Logo` 选项被管理员改过，改回 `/logo.jpg` |
| SSH `Authentication failed` | `.agents/.env` 的 host/凭据与目标机不一致 | 密钥优先；确认 `SSH_KEY_PATH` 指向**本机**真实私钥路径 |
| compose 报 `SESSION_SECRET must be set` | 远端目录缺 `.env` 或变量名为空 | 检查远端 `cat .env`，别把值贴回对话 |
| 容器起来但 502 | 端口冲突 / 应用仍在迁移数据库 | `ss -lnt` 查端口占用；`docker compose logs` 看迁移日志 |

