---
name: "new-api-dev"
description: "new-api-monster 仓库（Go 后端 + React 前端）的通用开发 skill，严格 TDD：先 RED 后 GREEN 再 REFACTOR，最后 Smoke 与完成报告。Use whenever user asks to add/modify/fix/refactor/debug any new-api behavior — 后端 API / 数据库 schema / 计费 / relay channel / 前端页面与看板筛选 / 鉴权 / i18n / embed 重建 / smoke test. Triggers: 'add / fix / refactor / implement / debug / 排查' any new-api behavior."
---

# new-api-dev — new-api-monster 通用开发 skill（严格 TDD）

本仓库是 **AI API 网关/代理**（Go 后端 + React 前端），聚合 40+ 上游 AI 提供商。
**所有** new-api 的功能改动都按本 skill 流程执行：一次改动 = 一次 **RED → GREEN → REFACTOR** + Smoke。

> **边界**：部署版本定制走 `special-version-deployment`；纯镜像运维走 `image-build-and-deploy`；本 skill 只管**代码改动**。

---

## §0 FIRST ACTION（强制）

收到任何 new-api 开发任务后，**第一回合内必须**用 codegraph 拿到符号定位与影响面（`AGENTS.md` Core Rule 7）：

```
[1] 主会话：mcp__codegraph__codegraph_explore({query, maxFiles, projectPath})
    子代理：Bash  codegraph explore "<符号或问题>" --max-files 8
    → 逐字源码 + 调用链 + blast radius 一次拿到
[2] 索引缺失 / 过期：codegraph status 确认后由主代理 codegraph sync
[3] 读返回体的 Blast radius 段 → HIGH/CRITICAL 立即汇报等确认；LOW/MEDIUM 展示后继续
[4] 方向切换（新关键词 / 新报错 / 又要改同一文件）→ 重新 explore，不复用上次结果
```

**禁止先用 Glob/Grep/Read 探索代码库**。反模式与合法例外见
`.agents/skills/codegraph/references/{anti-patterns,trigger-matrix}.md`；派发契约见 `.agents/templates/dispatch-gate.yaml`。
`codegraph_explore` 的返回体**等同已 Read**，不要为了"确认"再 Read 同一批文件。

> ⚠️ **TDD 铁律（与 §0 同级）**：写任何生产代码之前**必须先有一个失败的测试**。方向确认后下一步只能是"先 RED 后 GREEN"。

---

## §1 主轴：一次改动的五段

| 段 | 一句话 | 细节 |
| --- | --- | --- |
| **RED** | 先写测试并**看到它失败**（正常/边界/bogus 三类输入） | [tdd-cycles.md §1](references/tdd-cycles.md) |
| **GREEN** | 用**最少代码**让红灯变绿，顺带确认同包其他测试没坏 | [tdd-cycles.md §2](references/tdd-cycles.md) |
| **REFACTOR** | 保持绿灯去重/改名；**严禁改行为** | [tdd-cycles.md §3](references/tdd-cycles.md) |
| **SMOKE** | 双模块全量测试 + 前端强刷 + i18n 切语言 + embed 重建 | [tdd-cycles.md §4](references/tdd-cycles.md) |
| **REPORT** | 必报 8 项（改动文件 / RED 名+原因 / PASS 数 / 抽象 / 证据 / 影响面 / i18n / 下一步） | [tdd-cycles.md §5](references/tdd-cycles.md) |

红灯没亮 → 不准进 GREEN；行为变更 → 回 RED；改动跨 ≥3 个验收点 → 出 Completion Audit 表（模板见 [tdd-cycles.md](references/tdd-cycles.md)）。

---

## §2 按改动类型选 RED-GREEN 路径

| 改动类型 | RED 阶段先写什么 | GREEN 阶段实现什么 | 关键铁律 | 详细参考 |
|---|---|---|---|---|
| **加后端 API / DB 字段** | service 层 table-driven 测试（含 fixture DB） | controller → service → model 顺写 | 跨三库兼容、JSON 用 common.Marshal | [backend-rules §8](references/backend-rules.md) |
| **加前端 dashboard 筛选 / chart** | 组件 snapshot / render 测试 + i18n key 缺失检测 | features/<area>/ 组件 | ModelsFilter 模板、Combobox 复用 | [frontend-rules §3](references/frontend-rules.md) |
| **加前端用户/管理页面** | 路由级 render 测试 + 权限测试 | 路由 + 组件 + i18n | section-registry 复用 | [frontend-rules](references/frontend-rules.md) |
| **改计费 / quota 逻辑** | ⚠️ RED 必须覆盖计费链路 6 项 invariant | 改 quota math + attachQuotaSaturation | 用 `*Checked` 变体 + 审计 | [data-and-billing §2.4](references/data-and-billing.md) |
| **加 relay 上游 channel** | channel.Adaptor 接口 mock 测试 + 流式 chunk 测试 | adaptor.go + relayconvert + 常量 | DTO 用 `*int`/`*bool` + omitempty | [backend-rules §3](references/backend-rules.md) |
| **i18n 新文案** | grep 测试：7 语言文件齐备检查（**失败 = key 缺失**） | 手动补全 7 语言 | `bun run i18n:sync` 不自动补 | [frontend-rules §4](references/frontend-rules.md) |
| **Bug fix / 排查** | **先写一个失败的回归测试**（symptom → test） | 最小修复 + 测试变绿 | 走 `diagnosing-bugs` 6 阶段门禁 | [runbook §2](references/runbook.md) |
| **数据库 schema migration** | 跨三库 migration 测试 + AutoMigrate 验证 | model 字段 + 迁移脚本 | SQLite 用 ALTER TABLE ADD COLUMN | [data-and-billing §1](references/data-and-billing.md) |
| **同步/合并 upstream main** | 受影响包测试 + 三库升级矩阵守门（合并无 RED，既有测试即回归防线） | 按六阶段：同步→预演→schema 识别→冲突模式分类批量解→检查→三库验证 | locale 用 git merge-file 重建；schema 变更先出迁移脚本；>20 行删除后符号归零核对 | [upstream-merge.md](references/upstream-merge.md) |

---

## §3 Constraints（领域铁律）

- **MUST 先 RED**：写实现前必须看到测试失败；「补测试」不算 TDD（[known-pitfalls #16-19](references/known-pitfalls.md)）。
- **MUST 跨三库一致**：SQLite / MySQL ≥5.7.8 / PostgreSQL ≥9.6 都要能用；schema 变更必须实测三库 + 迁移幂等（[data-and-billing §1](references/data-and-billing.md)）。
- **MUST 保持 relaykit 独立**：改完 `cd relaykit && GOWORK=off go build ./...` 必须通过（[known-pitfalls #12](references/known-pitfalls.md)）。
- **MUST JSON 走 `common.*`**：业务代码禁止直接 `encoding/json`；GORM 行锁用 `lockForUpdate(tx)`，不用 v1 的 `gorm:query_option`。
- **MUST 计费用 `*Checked` 变体 + `attachQuotaSaturation` 审计**：禁止裸 `int(float64*ratio)`（计费改动先读 `.agents/rules/billing.md`）。
- **MUST i18n 七语言全加**：`bun run i18n:sync` 不补新键；后端只返回零件，前端拼装文案。
- **NEVER touch `web/dist`**：embed 目录只能用真实构建产物；改前端后必须重建 embed 并重启后端，否则 UI 不生效。
- **NEVER 造轮子**：先在 [reusable-components.md](references/reusable-components.md) 与 `web/src/components/` 找现成组件；JSON / 限流 / 鉴权 / 断言库都有标准位置。
- **NEVER 静默修改 AGENTS.md 或项目 rule**：要改就明说并留出处。

---

## §4 Quality Checklist（commit 前必跑）

```
[ ] RED    测试文件存在（与生产代码同包）；覆盖正常/边界/bogus；跑测试看到 FAIL 且原因明确
[ ] GREEN  同一测试 PASS；同包其他测试没坏；无超出 RED 范围的实现
[ ] 编译   go build ./... 通过；改 relaykit 后 cd relaykit && GOWORK=off go build ./... 通过
[ ] 前端   bun run typecheck / lint（改动文件 0 error）/ bun run build 成功；7 语言新 key 全 grep 到
[ ] embed  改过 web/* → make build-web + 重启后端 + 浏览器强刷看到新 UI
[ ] 计费   极端输入走 *Checked + attachQuotaSaturation 审计
[ ] 影响面 codegraph affected 列出的受影响调用方与测试都复核过
[ ] 验收点 ≥3 → 出 Completion Audit 表逐项给证据（命令/文件/探针/日志），不接受「看起来没问题」
[ ] 结论核对 ≥5 条（声明×证据都在手，如 schema 逐模型 diff、locale 逐 key 终态）→ 喂 jev 批量出裁决，人工/子代理只做语义取舍——别把它框架成「调查」而漏触发（全局 AGENTS.md jev 条的触发口诀）
```

---

## §5 指针

| 附件 | 内容 |
| --- | --- |
| [references/repo-map.md](references/repo-map.md) | 仓库结构地图 + 模块边界（relaykit / tokenkit / JSON / 计费 / 前端） |
| [references/tdd-cycles.md](references/tdd-cycles.md) | RED/GREEN/REFACTOR/SMOKE/REPORT 每一段的动作与判据 + Completion Audit 模板 |
| [references/reusable-components.md](references/reusable-components.md) | 后端 / 前端可复用组件清单（动手前先找） |
| [references/known-pitfalls.md](references/known-pitfalls.md) | 19 条已知踩坑与正确做法（含 4 条 TDD 反模式） |
| [references/backend-rules.md](references/backend-rules.md) | 后端 Go/GORM 写法 + TDD 测试骨架 |
| [references/frontend-rules.md](references/frontend-rules.md) | 前端写法 + i18n 7 语言覆盖测试 |
| [references/data-and-billing.md](references/data-and-billing.md) | 数据库三库兼容 + 计费安全红线 + 计费测试清单 |
| [references/upstream-merge.md](references/upstream-merge.md) | upstream main 同步合并全流程 + 冲突六模式（[merge-conflict-patterns](references/merge-conflict-patterns.md) / [merge-locale-rebuild](references/merge-locale-rebuild.md) / [merge-db-verify](references/merge-db-verify.md) / [repo-env-quirks](references/repo-env-quirks.md)） |
| [references/runbook.md](references/runbook.md) | 本地开发最短路径、embed 重建、TDD 驱动的 Bug 排查 |
| [templates/sub-skill-template.md](templates/sub-skill-template.md) | 派生子变体模板 |
| `AGENTS.md` / `web/AGENTS.md` / `.agents/rules/billing.md` | 项目铁律（always-on） |
| 仓库根 `makefile` | 本地开发入口（`make dev` / `make build-web` / `make test`） |
