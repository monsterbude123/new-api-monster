# TDD 循环详解（RED → GREEN → REFACTOR → SMOKE）

> 本文是 `new-api-dev` 的知识附件：主轴每一阶段的完整动作与判据。
> 主轴骨架见 [../SKILL.md](../SKILL.md)。

```
                  ┌─────────────────────────────────────────────┐
                  │  任何 new-api 改动 = 一次 RED→GREEN→REFACTOR  │
                  └─────────────────────────────────────────────┘
```

## 0. 前期（每个改动前必跑）

| 步 | 动作 |
| --- | --- |
| Pre-1 | 代码分析工具 FIRST ACTION（见 SKILL.md §0）→ 拿到符号定位 + 影响面 |
| Pre-2 | 明确需求范围：用 AskUserQuestion 跟用户对齐「影响范围 / i18n / 计费验证 / embed 重建」 |
| Pre-3 | 评估是否需要 backend Plan（改 relay/channel/billing/RFC 协议 → 必须 Plan） |

## 1. RED PHASE（红灯：先写失败测试）

目标：在写任何生产代码之前，先看到测试失败。

| 步 | 动作 |
| --- | --- |
| R-1 | 在正确位置创建测试文件（与生产代码同包，文件名 `*_test.go`）<br>后端：`service` / `model` / `relay/channel/<x>/` → `x_test.go`；前端：`features/<area>/__tests__/*.test.ts(x)` |
| R-2 | 写测试用例（table-driven + testify `require`/`assert`）：至少 3 类输入（正常 / 边界 / bogus）；一个测试只测一个行为 |
| R-3 | 跑测试并**确认**它失败：`cd <仓库根> && go test -run TestX ./<package>/... -v`；期望 FAIL + 明确失败原因（不能是编译错或 import 错） |
| R-4 | 记录失败原因（进 commit message 或报告），例："TestMyAdaptor_StripsWrappingEnvelope — expected 'foo' got '' — postprocessor not implemented yet" |

> ⚠️ 红灯没亮 → 不准进 GREEN。
> ⚠️ 红灯是因为「代码缺失」才合法；因为「测试写错」或「import 缺」→ 修测试，不是写实现。

## 2. GREEN PHASE（绿灯：最小实现让测试通过）

目标：用**最少代码**让红灯变绿。

| 步 | 动作 |
| --- | --- |
| G-1 | 写最小生产代码让测试通过：这阶段**不要**考虑性能 / 可读性 / 抽象，也**不要**顺手写「肯定会用到」的额外代码 |
| G-2 | 跑同一个测试确认全绿：`go test -run TestX ./<package>/... -v` |
| G-3 | 确认其他相关测试没坏：`go test ./<package>/...` |
| G-4 | 改后端：跨三库验证 + relaykit 独立编译 + embed 重建（按改动类型分支，见 SKILL.md §2） |
| G-5 | 改前端：`bun run typecheck` + `bun run lint`（仅改动的文件） |

> ⚠️ 绿灯后才进 REFACTOR。红灯还是红的 → 继续 G-1。

## 3. REFACTOR PHASE（重构：消除重复 + 维持测试绿）

目标：在保持绿灯的前提下，提升代码质量。

| 步 | 动作 |
| --- | --- |
| F-1 | 识别重复 → 提取函数 / 常量 / 公共 helper |
| F-2 | 命名 / 抽象 / 性能优化 |
| F-3 | 每改一处 → 跑一次 `go test` → 全绿 → 继续 |
| F-4 | 重构引入新功能 → **回 RED PHASE**，先写新测试 |

> ⚠️ REFACTOR 阶段**严禁**改行为。行为变更必须从 RED 开始。

## 4. SMOKE 阶段（端到端验证 + i18n + embed）

| 步 | 动作 |
| --- | --- |
| S-1 | 后端 API smoke：`make test`（root + relaykit 双模块全量）或针对性 `go test ./<pkg>/...` |
| S-2 | 前端 UI smoke：浏览器强刷 (Ctrl+Shift+R) + i18n 切 en/zh-TW/fr/ja/vi |
| S-3 | embed 重建（改 `web/*` 后必跑）：`make build-web` → 重启后端进程（docker: `make dev-api-rebuild`；本地: 重跑 `go run main.go`）→ 浏览器强刷 |
| S-4 | 变更范围确认：`codegraph affected`（或 `codegraph explore` 复核 blast radius），确认没有未预期的调用方受影响 |

## 5. COMPLETION REPORT（必报 8 项）

| # | 报什么 |
| --- | --- |
| C-1 | 改动了哪些文件 |
| C-2 | RED 测试名 + 红灯原因 |
| C-3 | GREEN 后测试结果（PASS 数） |
| C-4 | REFACTOR 阶段做了哪些抽象 |
| C-5 | Smoke 证据（verify 输出 / 截图 / i18n 截图） |
| C-6 | 代码分析变更范围确认结果（codegraph affected / blast radius 复核） |
| C-7 | i18n 7 语言补全 grep 结果 |
| C-8 | 下一步：commit / PR / build embed |
