---
name: "task-plugin-dev"
description: "Develop, debug and review new-api task plugins (JavaScript task plugins under plugins/tasks/, host protocols openai_audio/openai_image/openai_video/openai_responses, task channels of type 61, plugin billing expressions, task polling and settlement). Use when adding a task plugin, wiring a task channel, debugging a task submission that returns the wrong error (503 model_not_found / 400 prompt is required / fail_to_fetch_task), changing plugin model names or model mapping, or reviewing plugin/host contract changes. Triggers: 'task plugin', '任务插件', '插件', '异步任务', 'openai_audio', 'task channel', 'poll task', '任务渠道', 'plugin_billing_expr'."
---

# task-plugin-dev — 任务插件开发 skill

任务插件（task plugin）是 new-api 承载**异步任务**的可插拔后端：一个 JavaScript 插件描述自己的上游协议、模型与计费口径，宿主（host）负责收单、选渠道、预扣费、轮询、结算与落库。

> **边界**：`new-api-dev` 是通用开发流程（严格 TDD + 仓库通则）；本 skill 只补任务插件这一垂直领域。两者冲突时以 `AGENTS.md` 为准。

---

## §0 FIRST ACTION（强制）

**第一回合**用 codegraph 定位符号与影响面（`AGENTS.md` Core Rule 7）：

```
主会话：mcp__codegraph__codegraph_explore({query, maxFiles})
子代理：Bash  codegraph explore "<符号或问题>" --max-files 8
```

然后读 `docs/plugin-api/v1.md`（插件与宿主的**契约权威**）与 `docs/plugin-api/v1.schema.json`（结构校验）。

**禁止**用 grep/glob 猜插件宿主结构。codegraph 返回体等同已 Read。

---

## §1 主轴：按任务类型选路

| 我要做什么 | 路径 | 细节 |
| --- | --- | --- |
| **写一个新插件 / 改 meta / 接协议钩子 / 配计费表达式** | 先读契约 v1.md → 按 [plugin-authoring.md](references/plugin-authoring.md) 写骨架 | 计费改动先读 `.agents/rules/billing.md` 全文 |
| **排查任务报错**（提交 503/400 或轮询失败） | 固定四步：①定位端点/协议/插件 → ②核对模型名属于哪套 → ③读错误码不读文案 → ④用渠道暴露名实跑 | [debugging.md](references/debugging.md) |
| **改宿主代码**（relay/ jsplugin/ middleware/） | 先过红线自查三问：判定在哪层执行？基准是哪个名字集合？误伤谁？ | [host-redlines.md](references/host-redlines.md) |
| **配渠道 / 排查"模型名对但没渠道"** | 对照 `model_not_found` 两种 message 分流 | [host-redlines.md §6](references/host-redlines.md) |

**第一原理**（全 skill 最容易踩的坑）：三个模型名集合——插件声明名 / 渠道暴露名 / 映射后名字——只有**渠道暴露名**能被客户端提交；先读 [mental-model.md](references/mental-model.md)，绝大多数「模型找不到」类问题在这一步结束。

---

## §2 Constraints（领域铁律）

- **MUST 用渠道暴露名做端到端验证**：单元测试覆盖不到端点与模型名的组合；真实链路验证清单见 §3。
- **MUST 读错误码不读错误文案**：`prompt is required` 是通用视频校验的陷阱报错（见 [debugging.md §2](references/debugging.md)），不代表真的缺 prompt。
- **NEVER 在插件适配器内部加"模型是否属于本插件"的判定**：请求可能被别的插件接管（渠道类型 → 插件 key 的映射），判定根本不会执行——判定放提交链路、判据用协议能力（[host-redlines.md §1-2](references/host-redlines.md)）。
- **NEVER 给有兜底的端点（video/image/responses）套 audio 专属判定**：会打断正常流量（[mental-model.md §3](references/mental-model.md)）。
- **MUST 模型名比较用宿主的折叠规则**：只做 ASCII 大小写折叠、不剥分隔符（`asciiFold`）。
- **MUST 计费表达式 key 逐字为 `<插件 key>::<插件声明名>`**：写错不报错，静默退化成固定额度计费。
- **MUST 插件不自行决定时长口径**：宿主没给 `durationSeconds` 就让请求失败；结算以宿主钳制后的读数为准。
- **MUST 密钥分段写对照表**：段序由插件定义并写进注释与运维文档；上游字段名与段序可能不一致。

---

## §3 Quality Checklist（改完必跑）

```bash
go build ./...
gofmt -l <改动文件>
go vet ./<改动包>/...
go test ./<改动包>/... -count=1
cd relaykit && GOWORK=off go build ./...      # 动了 relaykit 才需要
```

**真实链路验证**（单测覆盖不到，逐条跑）：

1. 用**渠道暴露名**提交任务 → `200` 且有 `id`；
2. 用**插件声明名**提交 → 503 `model_not_found`（不是别的误导错误）;
3. 用**别的 provider 的模型名**提交 → 报"该端点没有插件提供这个模型"，**不含 `prompt` 字样**（回归护栏：把 host-redlines §2 的判定临时删掉，此测试必须失败且失败信息里出现 `prompt is required`）;
4. 轮询到终态 → `text`/结果与 `duration` 正确；
5. 查任务日志 → `billing_mode=tiered_expr`、`usage_facts.duration` 等于实际秒数、扣费与时长成正比；
6. 用**真实渠道配置**跑一遍——密钥分段按约定、模型列填暴露名、映射到声明名、分组覆盖调用方；
7. 计费表达式 key 与渠道「模型」列逐字一致；
8. 渠道启用且分组覆盖调用方。

第 6–8 条对应第二种 `model_not_found`：模型名对、插件认领了，但没有可用渠道——**只在真实部署上暴露**，写插件时把渠道配置写进运维文档，否则联调方只能靠猜。

---

## §4 指针

| 附件 | 内容 |
| --- | --- |
| [references/mental-model.md](references/mental-model.md) | 三层链路、三个模型名集合、端点兜底矩阵、模型名核对流程（**先读**） |
| [references/plugin-authoring.md](references/plugin-authoring.md) | 插件骨架、meta 字段、协议钩子、计费用量来源、结算落点 |
| [references/host-redlines.md](references/host-redlines.md) | 改宿主的红线：判定分层自查三问、端点专属判据、渠道配置、密钥分段、`model_not_found` 分流 |
| [references/debugging.md](references/debugging.md) | 实测过的错误码对照表（提交/查询两阶段）、失败响应形状、计费核对、上游响应体去向 |
| `docs/plugin-api/v1.md` | 插件与宿主契约（**权威**，改插件前后必读） |
| `.agents/rules/billing.md` / `pkg/billingexpr/expr.md` | 计费不变量（触碰计费必读全文）与表达式语言 |
| `AGENTS.md` | 仓库通则（数据库兼容、relaykit 独立、测试质量） |

**常用代码位置速查**：协议定义 `pkg/jsplugin/routing.go`（`hostProtocols`）· 协议认领 `middleware/task_plugin.go`（`PinTaskPluginEndpoint`）· 插件适配器 `relay/channel/task/jsplugin/adaptor.go` · 提交主流程 `relay/relay_task.go`（`RelayTaskSubmit`）· 平台/插件解析 `relay/relay_adaptor.go`（`GetTaskPlatform`、`taskPluginKeys`）· 渠道选择 `service/channel_select.go`、`model/ability.go` · 模型别名 `model/task_model_alias.go` · 模型映射应用 `relay/helper/model_mapped.go` · 计费表达式 `pkg/billingexpr/`、`setting/billing_setting/`
