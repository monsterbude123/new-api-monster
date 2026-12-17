# new-api-dev Data & Billing — 数据库与计费的具体写法与测试骨架

> 本文件是**细节补充文档**，不是规则权威源。
>
> **权威源**：数据库规则在 `AGENTS.md`（Core Rule 1 + §Backend details §Database）；计费不变量在
> `.agents/rules/billing.md`。本文件只补具体 GORM 写法、跨方言差异表、计费链路检查清单与 RED 测试骨架。
> 与权威源冲突时以权威源为准，并删除本文件的冲突内容。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。详见主 SKILL.md §2。

## §1 数据库兼容铁律

**所有 DB 代码必须 SQLite/MySQL ≥ 5.7.8/PostgreSQL ≥ 9.6 三库同时通过。**

### 1.1 GORM tag 规范

```go
type Model struct {
    Id        int    `gorm:"primaryKey"`
    UserId    int    `gorm:"index"`
    Username  string `gorm:"index;size:64;default:''"`
    TokenId   int    `gorm:"index;default:0"`
    TokenKey  string `gorm:"index;size:64;default:''"`
    CreatedAt int64  `gorm:"bigint;index"`
    Quota     int    `gorm:"default:0"`
}
```

- `size:64` 避免超过默认 varchar
- `default:''` / `default:0` 给安全初值（GORM AutoMigrate 加列时不会失败）
- ⚠️ **`gorm:"default:true"`** 禁止（MySQL/Postgres 标准化布尔默认值不同）
- `index` 加索引（涉及 WHERE / JOIN 字段）
- 复合索引 `index:idx_name,priority:N;size:64`

### 1.2 跨三库常见差异

| 差异 | SQLite | MySQL | PostgreSQL |
|---|---|---|---|
| 列名引号 | `"col"` 也支持 | `` `col` `` | `"col"` 强制 |
| 自增 PK | INTEGER PRIMARY KEY | AUTO_INCREMENT | SERIAL/BIGSERIAL |
| 布尔 | INTEGER 0/1 | TINYINT(1) | BOOLEAN |
| 字符串函数 | GROUP_CONCAT | GROUP_CONCAT | STRING_AGG |
| ALTER COLUMN | 不支持 | 支持 | 支持 |
| window function | 不支持 ROW_NUMBER() OVER | 支持 | 支持 |
| 日期函数 | DATE('now') | DATE_FORMAT | TO_CHAR |

**解决**：跨三库查询时**优先**用 GORM 链式 API；必须用方言特定功能时用 `common.UsingMainDatabase()` 分支。

### 1.3 关键 GORM 模式

```go
// 行锁
lockForUpdate(tx).Where("id = ?", id).First(&model)

// 保留字 column
commonGroupCol = `"group"`  // model/main.go
commonKeyCol   = `"key"`   // model/main.go

// Boolean 字面量
commonTrueVal  // "1" / "true" / "TRUE" 跨方言
commonFalseVal // "0" / "false" / "FALSE" 跨方言
```

### 1.4 AutoMigrate vs 手工迁移

- GORM AutoMigrate 处理**新增列**和**新增表**是安全的
- **删除列** / **改列类型** / **改列名** 必须手工写迁移脚本
- SQLite 只能用 `ALTER TABLE ... ADD COLUMN`，没有 `DROP COLUMN`

### 1.5 quota_data 表的特殊规则

quota_data 是看板的核心数据源，写入频繁，读路径多。**新加字段时**：

1. 写 LogQuotaData 时把所有新字段同步写入
2. 缓存 key `logQuotaDataCache` 加新字段（避免小时聚合丢失信息）
3. SaveQuotaDataCache / increaseQuotaData 的 WHERE 同步加新字段
4. 读路径（GetAllQuotaDates / GetQuotaDataByUsername / GetFlowQuotaData）的 GROUP BY 同步加新字段
5. 测试：seedFlowQuotaData 至少 3 行覆盖 happy / 空 / bogus 三个场景

## §2 计费安全铁律（生产事故红线）

**这是项目里最容易爆雷的地方**——出过真实损失。

### 2.1 绝对禁止

```go
// ❌ 裸 cast
int(float64(quota) * ratio)
int(math.Round(100.5))
int(decimal.IntPart())

// ❌ 直接写 PriceData.OtherRatios
priceData.OtherRatios["foo"] = 0  // 跳过 ratio 校验

// ❌ gorm:"default:true" 在 quota 相关字段
Quota int `gorm:"default:true"`  // MySQL/PG 会反复 ALTER

// ❌ unsigned 字段只做 >= 0 检查
Count *uint // 用户传 18446744073686646784（实际 -1234）会通过校验
```

### 2.2 正确做法

```go
// ✅ 走 common.QuotaFromFloatChecked（带 clamp 审计）
quota, clamp := common.QuotaFromFloatChecked(price * ratio)
if clamp != nil {
    // 捕获 clamp → 写日志
    relayInfo.QuotaClamp = clamp
}

// ✅ 写 consume log 前调用 attachQuotaSaturation
attachQuotaSaturation(log, clamp)

// ✅ MaxImageN / MaxTaskDurationSeconds / maxTokensLimit 复用
if imageN > dto.MaxImageN {
    return error.New("image count exceeds limit")
}
```

### 2.3 关键函数位置

| 函数 | 文件 | 用途 |
|---|---|---|
| `common.QuotaFromFloat` / `*Checked` | `common/quota_math.go` | float product |
| `common.QuotaRound` / `*Checked` | `common/quota_math.go` | 浮点 round |
| `common.QuotaFromDecimal` / `*Checked` | `common/quota_math.go` | decimal product |
| `attachQuotaSaturation` | `service/log_info_generate.go` | 把 clamp 写到 log.other.admin_info.quota_saturation |
| `types.PriceData.AddOtherRatio` | `types/` | 倍率校验（非正数/NaN/+Inf 拒绝） |

### 2.4 计费链路检查清单（每条 billing 改动必走）

```
[ ] validator: 限制用户可控数量（image n / video seconds / max_tokens / batch）
[ ] EstimateBilling: 倍率走 AddOtherRatio，禁止裸写
[ ] quota conversion: 走 *Checked 变体捕获 clamp
[ ] pre-consume: saturated 不足 quota 时 fail（不能 wrap 负）
[ ] settle/refund: 与 pre-consume 同向 clamp
[ ] audit: clamp 写进 admin_info.quota_saturation，非 admin 自动隐藏
[ ] regression test: 每个 invariant 在它对应的 unit test 里保护
```

### 2.5 已有 invariant 回归测试位置

- [relay/helper/openai_image_request_test.go](../../../../relay/helper/openai_image_request_test.go)
- [relay/common/relay_utils_test.go](../../../../relay/common/relay_utils_test.go)
- [common/quota_math_test.go](../../../../common/quota_math_test.go)

修改计费相关代码后**必须**跑这些回归。

## §3 RED-first 计费测试模板（**新增**）

> 计费改动最容易踩雷是因为**没测就开始写**。所有 billing 改动必须 RED → GREEN → REFACTOR，缺一不可。
> 下面只是**示意**（非可直接编译的生产代码），落地时套用真实签名与表结构。

### 3.1 RED 阶段：覆盖 §2.4 的 7 项 invariant

每条计费链路都对应**至少 7 个 RED 测试**（每个 invariant 一个）。

下面只是**示意骨架**，除了第 2 项的真签名外，函数名一律要用你实际改动的那个：
第 1 项的 `validateImageCount` 是占位名，仓库里没有这个函数；真实边界在
`relaykit/dto/openai_image.go`（`n > dto.MaxImageN`）、`relay/helper/valid_request.go`（`maxTokensLimit`）、
`service/image_billing.go`。照抄占位名会直接编译失败。

```go
// 1. validator: 限制用户可控数量 —— 定位到真实校验点，不要用占位函数名
func TestValidator_RejectsHugeImageN(t *testing.T) {
    // 在 relaykit/dto/openai_image.go 或 relay/helper/valid_request.go 的校验函数上写断言
}

// 2. multiplier map: AddOtherRatio 静默忽略非法值（真实签名，无返回值）
//    func (p *PriceData) AddOtherRatio(key string, ratio float64)
//    <=0 / NaN / +Inf 被丢弃，所以只能断言可观测结果：key 不在 OtherRatios() 里。
func TestEstimateBilling_RejectsInvalidRatio(t *testing.T) {
    t.Parallel()
    p := &types.PriceData{}
    p.AddOtherRatio("foo", -1)
    p.AddOtherRatio("bar", math.NaN())
    p.AddOtherRatio("baz", math.Inf(1))
    ratios := p.OtherRatios()
    require.NotContains(t, ratios, "foo")
    require.NotContains(t, ratios, "bar")
    require.NotContains(t, ratios, "baz")
}

// 3. quota conversion: *Checked 变体返回 *common.QuotaClamp
//    真实字段（common/quota_math.go:43-48）：Op / Kind / Original / Clamped
func TestQuotaConversion_CapturesClamp(t *testing.T) {
    t.Parallel()
    q, clamp := common.QuotaFromFloatChecked(math.MaxFloat64)
    require.NotNil(t, clamp)
    assert.NotEmpty(t, clamp.Op)     // "QuotaFromFloat" | "QuotaRound" | ...
    assert.NotEmpty(t, clamp.Kind)   // "overflow" | "underflow" | "nan"
    assert.GreaterOrEqual(t, q, 0)
}

// 4. pre-consume: saturated 不足时 fail 成 insufficient-quota，不 wrap 成负
//    真实错误码：relaykit/types/error.go:113 ErrorCodeInsufficientUserQuota
//    注意：那是错误码字符串（"insufficient_user_quota"），不是 Go error 变量名。
func TestPreConsume_FailsOnInsufficientQuota(t *testing.T) { /* 按被测 pre-consume 的真实签名与错误类型断言 */ }

// 5. settle: 与 pre-consume 同向，永不产生 credit
//    pre-consume 100、实际结算 50 → 应退回 50，而不是记 +50 的 credit
func TestSettle_NeverProducesCredit(t *testing.T) { /* 断言最终扣费 >= 0 且 == 实际 usage * ratio */ }

// 6. audit: clamp 挂到 log 的 other.admin_info.quota_saturation
//
//    attachQuotaSaturation(ctx, relayInfo, other) 是 service/ 内的**非导出**函数，
//    只有 service/ 里的计费路径能调。channel adaptor、task plugin 走的是导出 seam：
//        service.NoteQuotaClamp(relayInfo, &common.QuotaClamp{...})
//    参照 service/quota_saturation_test.go:39-47 与 :142-168 的真实写法。
func TestAudit_AttachesClampToLog(t *testing.T) {
    t.Parallel()
    other := model.NewLogOther()
    other.SetPublic("model_price", 0.004)
    attachQuotaSaturation(ctx, relayInfo, other) // ctx = *gin.Context；relayInfo.QuotaClamp 先设好

    adminInfo, ok := other.Snapshot()["admin_info"].(map[string]any)
    require.True(t, ok, "admin_info should be created")
    sat, ok := adminInfo["quota_saturation"].(map[string]any)
    require.True(t, ok, "quota_saturation should be nested under admin_info")
    require.Equal(t, "QuotaFromDecimal", sat["op"]) // 按实际触发的转换函数改
}

// 7. regression: 完整链路（请求 → 预扣 → 结算 → 写 log）
//    不变量：最终扣的 quota == 真实 usage * ratio。必须真写断言，空函数体的测试
//    会永久绿灯，比没有测试更糟（§3.3 已把这种情况排除在 RED 之外）。
func TestRealScenario_BillingRoundTrip(t *testing.T) { /* 断言具体数值，不留注释占位 */ }
```

### 3.2 GREEN → REFACTOR 阶段

- **GREEN**：让上面 7 个测试**同时**绿。注意"同时"——逐个改会让中间态绿。
- **REFACTOR**：识别重复（如 `if clamp != nil` 在多处出现 → 抽 helper）。

### 3.3 RED 阶段的"哪些不算"

- ❌ 测试只检查"返回了值"（不检查是否 clamp）→ 不算 RED
- ❌ 测试用 `t.Skip()` 跳过边界 → 不算 RED
- ❌ 测试断言"没 panic" → 不算 RED（要看具体 invariant）

## §4 billingexpr（表达式计费）

`pkg/billingexpr/` 提供 **表达式驱动的动态计费**：

- 改之前**必读**：[pkg/billingexpr/expr.md](../../../../pkg/billingexpr/expr.md)
- 表达式语言：`channel { model: "gpt-4" } * 2.0`
- token 归一化规则、quota 换算都在 expr.md 里
- 表达式版本化：`expr.Version` 字段
- 修改 expr 涉及 token 计量时：**先读 expr.md**，**不要凭直觉改**
- **内置价目**：新内置模型价目以自包含 billing expression 定义在 `setting/billing_setting/builtin_billing.go`（真实 USD/百万 tokens）——不要加进 legacy ratio 表；保留管理员显式覆盖。
- **2026-09 定价编辑器新特性**：per-request fixed pricing、time-based（时段）定价编辑器、站点货币（site currency）换算、表达式预览。改动这些路径时保持表达式自包含、可预览。

### 4.1 billingexpr TDD 模式（**新增**）

`pkg/billingexpr/` 已有 golden tests。**新加表达式 / 修改行为时**：

1. RED：在 `internal/<feature>/<x>_test.go` 写一个失败的 golden test
2. GREEN：修改表达式解析器 / evaluator，让测试通过
3. 跑 `GOWORK=off go test ./relayconvert -run TestGolden` 验证
4. 确认后跑 `GOWORK=off go test ./relayconvert -run TestGolden -update` 更新快照

参考：`relaykit/relayconvert/testdata/golden/response/*.golden.json`
## 渠道压力分析方法学（2026-12-17 Qwen4-35B 五渠道实测）

压测/滞留分析的标准 SQL 与判据（logs.other 的 frt=首包毫秒，unix 秒时间戳）：

1. **逐渠道压力画像**（窗口内 reqs/token 吞吐/frt p50·p90/max/err）：
   `substring(other from '"frt":([0-9]+)')::bigint` 提取首包；err 用 `type=5` 计数。
2. **并发 vs 首包相关曲线**：相关子查询重建并发在途
   （`start_ts <= q.start_ts + q.use_time AND end_ts >= q.start_ts` 的同渠道重叠数），
   按 inflight 分桶出 frt p50/p90——实证 35B×Pro6000D 并发 1→18 首包 p90 仅 3.7→8.7s（平缓）。
3. **无首包行单独计数**（frt IS NULL）：= 挂起/中止从未回首包的请求，完成日志统计会低估它们。
4. **并发度建议法**：取 p90 首包仍 < 客户端看门狗(90s) 的最大并发；给排队留余量
   （并发包 queue 深度 = min(ratio×limit, cap)）。实测 Qwen4-35B/Pro6000D 单点 8 合理，
   SGLang+RadixAttention 命中率高的场景 16-18 仍平缓。
5. **上游引擎识别**：GET /v1/models 的 `owned_by` 字段（sglang/vllm）与 `max_model_len`；
   SGLang 自带 RadixAttention（前缀命中率高的长上下文会话首包极快），/metrics 默认不暴露。
