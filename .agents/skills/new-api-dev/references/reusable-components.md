# 可复用组件清单（不要重新造）

> 本文是 `new-api-dev` 的知识附件：动手前先在这里找现成实现。
> 流程见 [../SKILL.md](../SKILL.md)。

## 后端

| 用途 | 位置 | 备注 |
|---|---|---|
| JSON marshal/unmarshal | `common/json.go`（`common.Marshal` / `Unmarshal`） | 业务代码禁止直接 `encoding/json` |
| 限流 | `common/limiter` + `common/rate-limit.go` | 按 IP/用户/全局多种维度 |
| Redis | `common/redis.go` | go-redis v8 |
| 计费四则运算 | `common/quota_math.go`（`QuotaFromFloat`/`QuotaRound`/`QuotaFromDecimal` + `*Checked` 变体） | 禁止裸 `int(float64*ratio)` |
| Auth | `middleware/auth.go`（`UserAuth` / `AdminAuth` / `RootAuth` / `TokenAuthReadOnly`） | middleware 工厂按权限层级 |
| 上下文工具 | `c.GetString("username")` / `c.GetInt("id")` / `c.GetInt("role")` | auth middleware 已 set |
| Billing expression | `pkg/billingexpr/` | ⚠️ 改前必读 `pkg/billingexpr/expr.md` |
| **TDD 断言库** | `github.com/stretchr/testify/require`（fatal）+ `assert`（非 fatal） | **强制**，禁止手写 helper |
| JS plugin 扩展 | `plugins/tasks/<new-key>/plugin.js`（+ 可选 `icon.svg/png` sidecar） | 自动 embed 注册，0 行 Go（见 loc-rule §3.1） |

## 前端

| 用途 | 位置 | 备注 |
|---|---|---|
| Dashboard 筛选弹窗 | `web/src/features/dashboard/components/models/models-filter-dialog.tsx` | 直接改这个文件 |
| 图表 | `@visactor/react-vchart` | 看 `model-charts.tsx` |
| Combobox autocomplete | `web/src/components/ui/combobox.tsx`（LegacyComboboxInput） | `options: ComboboxInputOption[]` |
| Dialog / Select / Input / Button / Label / ScrollArea | `web/src/components/ui/` | Base UI 包装 |
| DateTimePicker | `web/src/components/datetime-picker.tsx` | |
| 通用弹窗布局 | `web/src/components/dialog.tsx` | |
| 删除/危险确认 | `web/src/components/confirm-dialog.tsx` | |
| 复制按钮 | `web/src/components/copy-button.tsx` | |
| 数据表格 | `web/src/components/data-table/`（先读其 README.md） | |
| 空/加载/错误态 | `web/src/components/empty-state.tsx` / `loading-state.tsx` / `error-state.tsx` | |
| API client | `web/src/lib/api.ts`（axios 实例，已配 baseURL/withCredentials） | |
| 状态 | Zustand `web/src/stores/` | `useAuthStore((s) => s.auth.user)` 选择器订阅 |
| i18n | `useTranslation()` + `t('English key')` | 7 语言文件同步 |
| **TDD 测试框架** | Vitest + Testing Library + `bun run test` | 组件 snapshot + render + interaction |
| 队列播报卡（生命周期环形 feed） | `web/src/features/concurrency/components/queue-feed-card.tsx` + `service/concurrency/queue_feed.go` | 环形 50、条目锁、快照深拷贝；前端单定时器契约（勿逐行开 timer） |
