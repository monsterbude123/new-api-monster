# 已知踩坑（蒸馏自历史 session-distiller 报告 + 本会话）

> 本文是 `new-api-dev` 的知识附件：撞过的坑与正确做法。
> 铁律版本见 [../SKILL.md](../SKILL.md) §3 Constraints。

| # | 坑 | 后果 | 正确做法 |
|---|---|---|---|
| 1 | 改前端只跑 `bun run build`，**不重建后端 binary** | 浏览器拿到 embed 的旧 dist，UI 不生效（看起来代码改了但无变化） | 改前端后**必须**重新编译后端（`make build-web` → 重启 API 进程）→ 强制刷新浏览器 |
| 2 | 用 `touch web/dist/index.html` 占位让 `//go:embed` 通过 | 后端 embed 0 字节文件，用户白屏 | **永远不要 touch** embed 目录；先 `bun run build` 让 web/dist 有真文件 |
| 3 | ModelsFilter 加新字段只用 `<Input>` | 用户每次都要手打完整 key，体验差 | 字段需要选而非输 → `<Combobox>` + autocomplete 数据源 |
| 4 | 后端 label 写死中英文（如 "X 次"） | 切英文界面看到中文数字 | 后端只返回零件（name / user / count），前端 i18n 模板拼装 |
| 5 | i18n key 在 6 个语言加齐，漏 1 个 | 切到那个语言看到 key 字符串 | **强制 7 语言全加**；sync-i18n 脚本不自动补 |
| 6 | `select distinct token_key` 不排除空串 | autocomplete 出现 `(deleted)` 空条目 | SQL 加 `Where("token_key <> ''")` |
| 7 | SQL 自定义窗口函数 `row_number() over (...)` | MySQL/Postgres OK 但 SQLite 不支持 | 用 `Group + Order + 客户端聚合` 跨三库一致 |
| 8 | autocomplete label 写完整 token key | secret 暴露在 UI | mask（前 4 + `***` + 后 4） |
| 9 | 后端裸 `int(float64(quota) * ratio)` | 极端输入可能溢出为负（变成 credit） | 用 `common.QuotaFromFloatChecked` 配套 `attachQuotaSaturation` 审计 |
| 10 | 指望 i18n sync 脚本补新键 | 它只检测 `/` 中文文案，**不会自动补新键** | 硬规则：开发者手动加 7 个语言 |
| 11 | 后端 controller 用 `c.Query("xxx")` 拿 `*bool` | 空字符串解析失败 | 用 `strconv.ParseBool(s)` + 错误忽略，或用 pointer + `omitempty` |
| 12 | 改 relaykit/ 后只 `go build ./...` 通过，但独立编译失败 | relaykit 依赖根模块包 → 上线构建炸 | 必须 `cd relaykit && GOWORK=off go build ./...` |
| 13 | 后端 JSON unmarshal 失败导致 controller 崩 | gin 默认 `c.ShouldBindJSON` 不会校验所有字段 | 用 `common.UnmarshalJsonStr` 包一层 |
| 14 | GORM `default:true` 在 MySQL/Postgres ALTER TABLE 反复执行 | 每次重启都 schema diff | 在业务代码层设默认值，**不要**用 gorm tag |
| 15 | `tx.Set("gorm:query_option", "FOR UPDATE")` | GORM v2 静默忽略，无锁 | 用 `lockForUpdate(tx)` |
| 16 | **TDD 反模式**：先写实现再补测试 | "补" 的测试常常只验证已写代码，无法发现真 bug | **强制** RED 在前；写实现前必须看到测试失败 |
| 17 | **TDD 反模式**：跳过 RED 直接跑 GREEN | 测试一开始就是绿（因为实现已存在），失去 TDD 价值 | 即使"看着像简单改动"也要先写测试看 RED |
| 18 | **TDD 反模式**：在 GREEN 阶段过度设计 | 写超出 RED 范围的代码，导致难以定位哪些代码被 RED 覆盖 | **最小代码**让红灯变绿，多余代码留到 REFACTOR |
| 19 | **TDD 反模式**：REFACTOR 改行为 | 测试还绿但用户感知的行为变了 | 行为变更必须**回 RED**，先写新测试 |
| 20 | gorm 条件 helper 对**根句柄**（如 `LOG_DB`）裸调用不接返回值：`applyXxx(tx, ...)` | 根句柄首次链式调用会 **clone 并返回新实例**，丢弃返回值 = **整段条件无声消失**；且只有当它是第一个条件时才触发（前面有分支时那些分支先 clone"掩护"了它，测试全绿、线上失效——2026-12-16 usage-logs 令牌名筛选实测） | 条件函数一律 `tx = applyXxx(tx, ...)` 接返回值；新增筛选条件必须带「**唯一条件**」回归用例（其余分支全跳过，如 type=0 + 仅此一条件），否则测试会被前置分支掩护 |

历史教训（embed 白屏）：#1 / #2 + `web/AGENTS.md` §3.16。
| 21 | 新增文件靠 `git add -u` 提交 | `-u` 只收已跟踪文件，新文件漏提 → CI 编译失败（middleware 引用不存在的实现，#18 实录） | 新建文件必须显式 `git add <路径>`；提交前 `go build ./...` 全量过一遍再推 |
| 22 | 并发快照 Current 用 `ZCard` 统计租约桶 | 过期未回收的泄漏租约（无新 acquire 触发回收）被数成"在途"，Current 虚高、阻塞点不可见（2026-12-16 滞留 7 分钟实测） | 活跃口径用 `ZCount(key, nowMs, +inf)`；过期差值单列 `expiredLeases`，最老租约年龄单列 `oldestLeaseSeconds`（阻塞点显性化） |
| 23 | 二次 `go build -o xxx` 忘带 `GOOS=linux` | Windows exe 覆盖 linux 产物 → 容器经 WSL interop 执行 → **秒退 exit 0 且零日志**（极难排查） | 交叉编译命令必须显式带 `GOOS=linux GOARCH=amd64 CGO_ENABLED=0`；容器秒退零日志先查 `file <binary>` 架构 |
