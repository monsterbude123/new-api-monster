---
name: "special-version-deployment"
description: "为学校/机构定制 new-api 部署版本：从开发分支切出独立 git worktree，替换 logo 与产品名称，按参考图调整主题 CSS token，验证构建并产出容器镜像并推到目标机。触发词：'学校部署版本 / 定制部署 / 白标 / 换 logo / 换主题色 / 构建部署镜像 / 出部署版本 / deployment image'。"
---

# special-version-deployment — 学校/机构定制部署版本

把「一次定制」固化成「一条可重复执行的流水线」：

```
开发版本(分支) ──► 独立 worktree ──► 应用 branding profile ──► 构建镜像 ──► 推目标机
```

**每个部署版本 = 一份 profile**：换学校换 profile，不改代码。

> **边界**：日常功能开发走 `new-api-dev`；纯镜像运维走 `image-build-and-deploy`。本 skill 只管**品牌层定制 + 部署产出**。

---

## §0 FIRST ACTION（强制）

动手前确认三项输入，缺任何一项就问用户（不要猜）：

| 输入 | 说明 | 默认值 |
| --- | --- | --- |
| **开发版本** | 从哪个分支/ref 切出（`git log` 确认它是要发布的功能版本） | 当前分支 |
| **品牌 profile** | 产品名 / logo / 主题 token / 部署位置 | `profiles/special-version-deployment-example.json` |
| **镜像名** | `name:tag` | `new-api-<profileId>:latest` |

拿到输入后**直接执行 §1**，不要先手工改代码——手工改出来的定制下次没法复用。

---

## §1 主轴：一条命令链

```bash
bash .agents/skills/special-version-deployment/scripts/new-deployment.sh \
  --base <开发分支> \
  --profile .agents/skills/special-version-deployment/profiles/<profile>.json \
  --worktree ../new-api-<profileId> \
  --branch deploy/<profileId> \
  --image new-api-<profileId>:<tag>
```

脚本按顺序做 5 件事，任何一步失败即中止：

1. **准备 worktree**——目录不存在就 `git worktree add -b <branch>`；已存在且带 `--force` 时 `reset --hard <base>` + `clean -fd`（丢弃旧定制，从开发版本重新走一次）。
2. **应用 branding**——调 `apply-branding.mjs`，逐项锚点替换 + 下载 logo + 改主题 token。
3. **验证**——`bun install --frozen-lockfile && bun run build`（前端）→ `GOWORK=off go build .`（后端；依赖 `web/dist`，所以前端必须先构建）。
4. **提交**——在部署分支上提交定制（`--no-commit` 可跳过）。
5. **出镜像**——`docker build -t <image> <worktree>`。

常用开关：`--skip-verify`（跳过构建校验）、`--skip-image`（只做定制不出镜像）、`--force`（重置已有 worktree）、`--no-commit`。

---

## §2 三条岔路

| 岔路 | 怎么走 | 细节 |
| --- | --- | --- |
| **只调试 profile，不建 worktree** | `node scripts/apply-branding.mjs --target . --profile <p.json> --dry-run` | [branding-scope.md §4](references/branding-scope.md) |
| **同一部署版本只换名字/logo** | `new-deployment.sh --force` 重出镜像 + `render-deploy-env.mjs --keep-secret` 重渲染 `.env` | [profile-schema.md](references/profile-schema.md) |
| **目标机没有 Docker** | 先经 `ssh_run.py` 装 `docker.io` + `docker-compose-v2` | [remote-deploy.md §1](references/remote-deploy.md) |

---

## §3 脚本

| 脚本 | 干什么 |
| --- | --- |
| `scripts/new-deployment.sh` | 主命令链：worktree → branding → 验证 → 提交 → 出镜像 |
| `scripts/apply-branding.mjs` | 按 profile 做锚点替换 / 下载 logo / 改主题 token（`--dry-run` 只报告） |
| `scripts/render-deploy-env.mjs` | 把 profile 的 `deployment` 块渲染成 compose 的 `.env`（`--keep-secret` 保留旧 `SESSION_SECRET`） |
| `scripts/ssh_run.py` | 在目标机执行命令（凭据从 `.agents/.env` 读，不落命令行；`SUDO:` 前缀走 `sudo -S`） |
| `scripts/scp_upload.py` | 把 compose / `.env` / 镜像 tar 推到目标机（密钥优先，密码走 SSH_ASKPASS） |

---

## §4 Constraints（领域铁律）

- **MUST 保留上游归属**：`AGENTS.md` Core Rule 9 保护 new-api / QuantumNous 的身份与归属——页脚 `© New API` 链接、About 页仓库链接、LICENSE/NOTICE、Go module path、渠道类型 #60 的产品名一律**不得删除或替换**；可加 Forked from 标注。
- **NEVER 全局 find-and-replace "New API"**：会把上游归属和「转发到另一台 new-api 网关」的技术语义一起改坏；定制只走 `apply-branding.mjs` 的锚点列表。
- **MUST 定制产物只存在于 `deploy/<id>` 分支**：永不回流主版本；logo 二进制与上游文件改动只在部署分支。
- **NEVER 把镜像 push 到公共 registry**：本地构建 + `docker save` 直推目标机。
- **MUST 复制 profile 改内容，不改脚本**：新增部署版本 = 复制一份 profile。
- **NEVER 把机器信息与凭据写进仓库**：目标机 IP/用户/端口/部署目录、SSH 凭据、`.env` 都不入库（见 `.env.example` 与 [branding-scope.md §3](references/branding-scope.md)）。
- **MUST 换名/logo 时带 `--keep-secret`**：否则 `SESSION_SECRET` 被换，所有用户会话被登出。

---

## §5 Quality Checklist（出镜像前逐条确认）

- [ ] `curl -sI <logo.sourceUrl>` 返回 200，且图片**接近正方形**（界面渲染成 24–32px 圆形/圆角方块）
- [ ] 页头 / 侧边栏 / 登录页 / 页脚四处都显示新产品名与新 logo
- [ ] 浅色与深色两套主题下主色、图表色、焦点环都落在参考图色系里
- [ ] `git -C <worktree> status --short` 只剩预期改动（logo 二进制 + 若干文本文件）
- [ ] `docker run` 起来后 `/api/status` 返回的 `system_name` / `logo` 是定制值
- [ ] 页脚仍保留上游 new-api 的归属链接（Rule 9）
- [ ] 远端 compose `ps` 显示 `healthy`，`logs` 无 panic / DB 迁移报错

---

## §6 指针

| 附件 | 内容 |
| --- | --- |
| [references/branding-scope.md](references/branding-scope.md) | 会被替换 / 不会被替换的锚点全表、主版本与部署版边界、变换器能力 |
| [references/profile-schema.md](references/profile-schema.md) | profile 字段全表、currency 块语义、只换名字/logo 的流程 |
| [references/remote-deploy.md](references/remote-deploy.md) | 远端部署：装 Docker、准备 compose+.env、传镜像起服务、落地结构、部署后必查 |
| [references/theming.md](references/theming.md) | token 语义、取值口径、对着参考图取色 |
| [references/troubleshooting.md](references/troubleshooting.md) | 定制与部署故障表 |
| [templates/](templates/) | `docker-compose.school.yml`（单容器 SQLite）、`.env.school.example` |
| [profiles/](profiles/) | 每个部署版本一份 profile（示例 profile 为占位数据，真实 profile 不入库） |
| [.env.example](.env.example) | SSH_* 变量清单（真实值只落仓库根 `.agents/.env`） |
