# 定制范围与边界（branding scope）

> 本文是 `special-version-deployment` 的知识附件：哪些位置会被替换、哪些必须原样保留、定制产物放在哪。
> 流程与命令见 [../SKILL.md](../SKILL.md)。

## 1. 会被替换（部署版本自己的产品身份）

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

## 2. 不会被替换（上游归属与技术引用）

- 全部 license header / `LICENSE` / `NOTICE` / `THIRD-PARTY-LICENSES.md`
- 页脚 `© 年份 New API` 的上游仓库链接与致谢文案
- About 页的上游仓库链接
- 渠道类型 #60「New API」这一**上游产品名**及其渠道说明文案
- README、Go module path、package 名、镜像名、CI 引用

> **不要做全局 find-and-replace。** 把 "New API" 当字符串全量替换会把上游归属和「把请求转发到另一台 new-api 网关」的技术语义一起改坏。定制走 `apply-branding.mjs` 的锚点列表，每一项都可审计。

## 3. 主版本 / 部署版的边界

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

## 4. 锚点变换器（apply-branding.mjs）

| 能力 | 说明 |
| --- | --- |
| 锚点替换 | 每个 edits 项 = 一个文件 + 一个正则 + 一个替换；**锚点找不到就报错退出**，不静默跳过 |
| `--dry-run` | 只报告将要发生的改动，不落盘 |
| `--offline` | 不下载 logo；缺文件直接失败（离线环境用） |
| `--best-effort` | 允许跳过上游没有的 token（否则报 `tokens not present in upstream stylesheet`） |
| 幂等 | 不加 `--dry-run` 时重复跑第二次全部报 `unchanged` |

logo 图片要求：**接近正方形**（界面渲染成 24–32px 圆形/圆角方块，长宽比失真会糊）。

## 5. 主题色 token

token 语义、取值口径、怎么对着参考图取色见 [theming.md](theming.md)。
