# new-api-dev Backend Rules — 后端 Go/GORM 具体写法（含 TDD 测试骨架）

> 本文件是 `new-api-dev` 的**细节补充文档**，不是规则权威源。
>
> **权威源**：规则本体在 `AGENTS.md`（Core Rules 1/3/4/5/6 + §Backend details + §Backend test quality），
> billing 不变量在 `.agents/rules/billing.md`。本文件只补 AGENTS.md 没写的具体写法、代码骨架与 API 位置。
> 发现本文件与上述权威源冲突时，**以权威源为准并删除本文件的冲突内容**，不要反向修改权威源。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。详见主 SKILL.md §2。

## §1 Go 基础铁律

- **Go 1.25.1**（写死的 `go.mod`）。**不要**依赖 `GOTOOLCHAIN=auto`（会尝试下载工具链并失败）。
- **模块边界**：`relaykit/` 是独立 module，**禁止** import 根 `new-api` 的任何包。改 `relaykit/` 后必须 `cd relaykit && GOWORK=off go build ./...` 验证独立编译。
- **JSON**：业务代码禁止直接 `encoding/json`。用 `common.Marshal` / `common.Unmarshal` / `common.UnmarshalJsonStr` / `common.DecodeJson` / `common.GetJsonType`。`json.RawMessage` / `json.Number` 可作为类型引用。
- **错误处理**：business error 用 `common.ApiError(c, err)` 或 `common.ApiErrorMsg(c, msg)`。不要在 controller 里直接 `c.JSON(500, ...)`。
- **日志**：业务日志用 `common.SysLog(msg)`；请求关联日志用 `logger.LogInfo(c, msg)`；异常用 `logger.LogError(c, msg)`。

## §2 GORM + 三库兼容铁律

```
所有 DB 代码必须 SQLite/MySQL >= 5.7.8/PostgreSQL >= 9.6 三库同时通过。
```

- **优先 GORM 链式 API**（`Create` / `Find` / `Where` / `Updates`），不要写裸 SQL。
- **主键自增**交给 GORM，**禁止**手写 `AUTO_INCREMENT` / `SERIAL`。
- **行锁**：`SELECT ... FOR UPDATE` 必须用 `lockForUpdate(tx)`。**禁止** `tx.Set("gorm:query_option", "FOR UPDATE")`（v2 静默忽略）。
- **方言差异**：
  - PostgreSQL 列名双引号 `"col"`；MySQL/SQLite 反引号 `` `col` ``
  - `group` / `key` 是保留字，用 `commonGroupCol` / `commonKeyCol` 常量
  - 布尔值用 `commonTrueVal` / `commonFalseVal`
  - DB 分支：`common.UsingMainDatabase(...)` / `common.UsingLogDatabase(...)`
- **迁移**：跨三库必须走 GORM `AutoMigrate`。SQLite 不用 `ALTER COLUMN` 用 `ALTER TABLE ... ADD COLUMN`。
- **布尔默认**：**不要**用 `gorm:"default:true"` tag。MySQL/Postgres 标准化不同，会反复 ALTER TABLE。改在业务代码层（请求 normalize / hook / constructor）。
- **window function**：`row_number() over (...)` MySQL/PG OK 但 SQLite 不支持。跨三库时改 `GROUP BY + ORDER BY + 客户端聚合`。

## §3 Relay + Provider 适配铁律

- **新 channel**：先确认上游是否支持 `StreamOptions`。支持 → 加进 `streamSupportedChannels` 常量。
- **请求 DTO**：可选标量字段**必须**用 pointer 类型 + `omitempty`（`*int` / `*uint` / `*float64` / `*bool`）。**禁止**裸标量 + `omitempty`（零值会被吞掉）。
- **零值保留**：client JSON 缺失字段 → `nil` + 不发出；client JSON 显式 `0`/`0.0`/`false` → 非 `nil` + 发出去。
- **relaykit 独立编译**：改 `relaykit/` 必须 `cd relaykit && GOWORK=off go build ./...`。

## §4 计费 + Quota 安全铁律

**这是项目里最容易踩雷的地方**——出过真实损失。

- ⚠️ **修改计费前必读**：[pkg/billingexpr/expr.md](../../../../pkg/billingexpr/expr.md)（如需 import pkg/billingexpr）。计费不变量以 [.agents/rules/billing.md](../../../rules/billing.md) 为准。
- ⚠️ **禁止** `int(float64(quota) * ratio)` / `int(math.Round(...))` / `int(decimal.IntPart())` 裸 cast。
- ✅ 用 `common.QuotaFromFloat`（截断）/ `common.QuotaRound`（half-away-from-zero）/ `common.QuotaFromDecimal`（decimal）。
- ✅ `*Checked` 变体（`QuotaFromFloatChecked` 等）会返回 `*common.QuotaClamp` 当 clamp 发生时——**捕获 clamp 写进日志审计**。
- ✅ 在写 consume/task log 前调用 `attachQuotaSaturation`（`service/log_info_generate.go`），把 saturation 标记嵌套进 `log.other.admin_info.quota_saturation`，并且非 admin 视图自动剥掉 `admin_info`（天然 admin-only）。
- ✅ `types.PriceData.AddOtherRatio` 拒绝非正数/NaN/+Inf 的倍率。`OtherRatios()` 是**只读取值方法**（字段不导出），所以「直接写 OtherRatios」在 Go 层本来就编译不过 ——
  真实风险是**绕过** `AddOtherRatio`：用 `ReplaceOtherRatios` 整表替换、或在别处构造同形状 map 再塞回去，从而跳过校验。这两种写法同样禁止。
- ✅ unsigned pointer 类型（`*uint`）接受超大正数（e.g. `18446744073686646784` 实际是 wrapped 负数）。**`>= 0` 检查不够，必须有 upper bound**。
- ✅ Multiplier 来源：image `n`、video `seconds`、`max_tokens`——全部走 validator 提前 bound。用 `dto.MaxImageN` / `relaycommon.MaxTaskDurationSeconds` / `maxTokensLimit`。**不要**新建 ad hoc 限制。

## §5 i18n（后端）

- 用 `nicksnyder/go-i18n/v2`。翻译文件：`i18n/locales/en.yaml` / `zh-CN.yaml` / `zh-TW.yaml`（三个都要同步）。
- 调用：`i18n.T(c, key, args...)`，或用 `common.TranslateMessage(c, key, args...)` 包装。
- 后端 i18n **不要**写死中英文文本，统一通过 `i18n.MsgXxx` 常量 + 翻译文件。

## §6 鉴权与权限层级

```
middleware.UserAuth()    → common.RoleCommonUser (=1)
middleware.AdminAuth()   → common.RoleAdminUser  (=10)
middleware.RootAuth()    → common.RoleRootUser  (=100)
```

- controller 通过 `c.GetInt("role")` 拿当前用户角色
- `c.GetString("username")` / `c.GetString("token_id")` / `c.GetString("token_key")` 是 middleware set 好的
- 路由分组时把 middleware 挂到 `apiRouter.Group(...)` 上
- `authHelper` 失败会写 `c.AbortWithStatusJSON`，**不要**继续 c.Next()

## §7 TDD 测试铁律（**新增**）

> **核心原则**：每个生产代码 change 必须前有一个 RED 测试。

### 7.1 必须覆盖的测试维度

| 维度 | 必含 | 示例 |
|---|---|---|
| **正常路径** | happy path | 正常请求返回正确结果 |
| **边界** | 0 / 空 / nil / max | `int.MaxValue`、空字符串、空数组 |
| **bogus** | 非法 / 越界 / 注入 | SQL 注入、超大 uint、未授权 |
| **invariant** | 业务不变量 | 计费不产生 credit、token 不泄漏、锁必释放 |
| **错误路径** | 返回 error 不 panic | DB 连不上、JSON 反序列化失败、context cancel |

### 7.2 测试质量红线

- ✅ **保护真实行为**——API contract、计费/账目 invariant、数据兼容、回归路径。
- ❌ **禁止**覆盖率凑数测试 / random-input fuzz / sleep 性能测试 / log-only assertion。
- ❌ **禁止**重复测试（不同名字但同一分支）。
- ❌ **禁止**断言私有常量 / select 字段 / helper 内部。
- ✅ **确定性**：table tests + 显式输入 + 精确期望输出。
- ✅ **数据库/上下文 fixture**：测试内**显式**初始化 DB / user / settings / cache 状态。
- ✅ **必须**用 `testify/require` 做 fatal 断言，`testify/assert` 做非 fatal。
- ❌ **禁止**写自定义断言 helper（除非编码项目特定 invariant）。

### 7.3 测试骨架模板（纯逻辑测试可直接用）

> **`t.Parallel()` 只适用于无共享状态的测试。** 触及 `model.DB` / `model.LOG_DB` / Redis / 全局 setting 的测试不要并行，
> 或为每个用例建独立临时库（SQLite `file:...?mode=memory` 或独立 schema）后再并行。
> 下面的模板是纯函数测试的形态，套到 DB 测试时必须先解决隔离问题。

```go
package mypackage

import (
    "testing"

    "github.com/stretchr/testify/assert"
    "github.com/stretchr/testify/require"
)

func TestMyBehavior(t *testing.T) {
    t.Parallel()

    tests := []struct {
        name    string
        input   any
        want    any
        wantErr bool
    }{
        {"happy path", validInput(), expectedOutput(), false},
        {"boundary: empty", "", "", true},
        {"boundary: max", maxInput(), maxOutput(), false},
        {"bogus: nil", nil, nil, true},
    }

    for _, tt := range tests {
        t.Run(tt.name, func(t *testing.T) {
            t.Parallel()
            got, err := MyFunction(tt.input)
            if tt.wantErr {
                require.Error(t, err)
                return
            }
            require.NoError(t, err)
            assert.Equal(t, tt.want, got)
        })
    }
}
```

### 7.4 RED → GREEN → REFACTOR 在 Go 中的具体命令

```bash
# RED: 写测试 + 跑测试 + 看到 FAIL（在仓库根执行，包路径从根算）
cd <repo root>
go test -run TestMyBehavior ./<pkg>/... -v
# 期望看到: --- FAIL: TestMyBehavior (or subtest)
# 把 FAIL 输出贴到 commit message

# GREEN: 写最小实现
# <编辑 <pkg>.go>
go test -run TestMyBehavior ./<pkg>/... -v
# 期望看到: --- PASS

# 确认包内其他测试没坏
go test ./<pkg>/...

# 跨包确认（含 relaykit 独立编译）
cd <root>
go build ./...
cd relaykit && GOWORK=off go build ./...

# REFACTOR: 重构 + 每步 go test
go test ./<pkg>/...
```

### 7.5 RED 阶段的"哪些测试不算"

下面这些**不能算**合格的 RED：

- ❌ **编译错**当 RED（`undefined: MyFunc`）→ 测试本身有问题，先修测试
- ❌ **import 错**当 RED → 测试本身有问题，先修测试
- ❌ **panic**当 RED（除非你故意测 panic 路径）→ 不算 RED
- ❌ **跳过测试**当 RED（`t.Skip()`）→ 不算

合法的 RED：测试**编译通过 + 运行起来 + 断言失败**。

## §8 复用代码速查（按功能）

| 功能 | 位置 |
|---|---|
| 鉴权 | `middleware/auth.go` |
| Rate limit | `common/limiter/` + `common/rate-limit.go` |
| Redis | `common/redis.go` |
| 限流 middleware | `middleware/` |
| 计费计算 | `common/quota_math.go` + `pkg/billingexpr/` |
| 错误响应 | `common.ApiError` / `common.ApiErrorMsg` |
| JSON 编解码 | `common.Marshal` 等 |
| 日志 | `common.SysLog` / `logger.LogInfo` / `logger.LogWarn` |
| 上下文工具 | `c.GetInt` / `c.GetString` / `c.GetInt64` |
| 写日志审计 | `attachQuotaSaturation` in `service/log_info_generate.go` |
| Billing expression | `pkg/billingexpr/`（读 expr.md 后再用） |
| **TDD 断言** | `github.com/stretchr/testify/require` + `assert` |

## §9 路由注册约定

```go
dataRoute := apiRouter.Group("/data")
    dataRoute.GET("/", middleware.AdminAuth(), controller.GetAllQuotaDates)
    dataRoute.GET("/self", middleware.UserAuth(), controller.GetUserQuotaDates)

channelRoute := apiRouter.Group("/channel")
    channelRoute.Use(middleware.AdminAuth())
```

- 路由文件：`router/api-router.go`（API）、`router/relay-router.go`（relay）、`router/web-router.go`（前端静态）
- 新接口请在对应 group 下加，**不要**散落独立