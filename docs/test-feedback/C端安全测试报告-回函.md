---
title: AI 网关 C 端安全测试报告回函（逐条对齐代码事实）
doc_id: SEC-AIGW-08-R
version: 1.0.0
status: draft
owner: 网关维护方（AI-Agent 代拟）
reviewer: 待人类填写
controlled: false
last_updated: 2026-11-20
---

# AI 网关 C 端安全测试报告回函

> 回应对象：[C端安全测试报告.md](C端安全测试报告.md)（SEC-AIGW-08 v1.0.0，2026-11-20 本地副本验证，18 条 = 12 Pass / 5 Fail / 1 Blocked）。
> 回函结论：**5 项 Fail/新立逐条对照代码后无一需要代码修复**；ISS-11 为基线口径纠正（限流实测有效）；前置条件 1 接受（部署域），条件 2/3 建议撤销。本回函不修代码，全部证据为 2026-11-20 已核对代码事实（file:line），测试组可自行复核。

## 1. 回函总览

| 报告条目 | 回函判定 | 一句话依据 |
|---|---|---|
| ISS-06（Fail，并入） | 设计如此，不收口 | `/api/status` 为前端启动配置端点，字段无凭据/秘密值；`/api/setup` 初始化后关闭 |
| ISS-07（Fail，并入） | 部署域动作，代码不修 | 加密实现完整，纯 HTTP 为本地副本部署形态 |
| ISS-08（Fail，并入） | 已文档化设计（09 §8），不修复 | 属主限定 + 取回进审计（`token.key_view`） |
| ISS-10（Fail，并入） | 设计如此 / 反代侧，不修复 | `X-New-Api-Version` 为有意输出；`Server` 头为本地反代所加 |
| ISS-12（新立 open） | 测试程序产物，不构成缺陷 | 429 空体=限流器先于 handler；失败文案全账号统一 |
| ISS-11（Pass，维持 open） | 基线口径纠正 | 「无限速」系 remote 基线误判，Critical 限流存在且本轮实测拒绝有效 |

## 2. 逐条判定与复测方法（5 项 Fail/新立）

### 2.1 ISS-06 `/api/status` 匿名 7 键与 `/api/setup` 安装态

**判定：设计如此，不收口（不修复）。**

代码证据：

- `controller/misc.go:41-115`：`GetStatus` 是前端启动配置端点，前端 27 个文件引入 `useStatus` hook（web/src/hooks/use-status.ts:35 定义，共享同一 TanStack Query 缓存）；被标记 7 键均有明确功能消费者：

| 被标记键 | 功能消费者 |
|---|---|
| `register_enabled` / `password_login_enabled` / `password_register_enabled` | 登录页表单渲染 |
| `turnstile_check` / `turnstile_site_key` | 嵌入 Turnstile 人机校验 |
| `password_login_encryption_enabled` | 登录密码加密传输开关 |
| `docs_link` / `version` | 公开页脚展示 |
| `server_address` | keys / chat / pricing 页 API 地址展示（`web/src/features/keys/components/data-table-row-actions.tsx` 等） |

- `/api/setup`：`controller/setup.go:27-44`——`constant.Setup=true`（已初始化）时只返回 `{status:true}`；未初始化态返回 `root_init`/`database_type` 供安装向导（`web/src/features/setup/components/database-step.tsx:73` 消费）。

复测方法：

1. 匿名 `GET /api/setup`（实例已初始化）→ 仅 `{status:true}`，无 `database_type`。
2. 匿名 `GET /api/status` → 对照上表逐键核对，确认无凭据/秘密值字段。

注记：跳过安装向导的环境化部署会停在未初始化态，`/api/setup` 持续暴露 `database_type`——该项不按代码收口处理，按 D-01 走文档与部署指引收口。

### 2.2 ISS-07 HTTP 明文 + 登录加密未启用

**判定：部署域动作，代码不修复。**

代码证据：

- 加密实现完整：`common/password_crypto.go`（RSA-OAEP + v2 AES-GCM）。
- 公钥端点已挂载：`router/api-router.go:80`。
- `product/09-安全与合规.md` §12 已列 HTTPS 基线；纯 HTTP 本地副本（`http://localhost:30000`）属预期部署形态。

复测方法：

1. 部署 HTTPS 并设 `password_login_encryption_enabled=true`，匿名 `GET /api/status` 确认开关值为 `true`。
2. 登录请求体口令字段为密文形态（RSA-OAEP），不再明文。
3. 按 ISS-07 回归判据复测。

### 2.3 ISS-08 密钥无二次验证取回

**判定：已文档化设计（09 §8），不修复。**

代码证据：

- 属主限定：`controller/token.go:247-265` `GetTokenByIds(id, userId)`——本轮实测他方 / 不存在令牌响应不可区分，无存在性探测面。
- 取回进审计：`middleware/audit.go:225-227`，action=`token.key_view`。
- 前端复制流程依赖该取回：`web/src/features/keys/components/api-keys-provider.tsx:76` `resolveRealKey`。

复测方法：

1. 所属用户对自己令牌 `POST /api/token/{id}/key` 取回成功，审计日志出现 `token.key_view` 记录（记录不含密钥值）。
2. 对他人令牌 id 调用 → 与不存在 id 响应不可区分。

### 2.4 ISS-10 版本头 / Server 头指纹

**判定：设计如此 / 反代侧，不修复。**

代码证据：

- `middleware/cors.go:18-22`：`X-New-Api-Version` 为有意输出的版本标识，非泄露。
- `Server: nginx/1.31.8` 为本地反向代理所加；Go/Gin 不发送 `Server` 头，网关侧无此输出。

复测方法：

1. 绕过反代直连网关端口 → 响应无 `Server` 头，`X-New-Api-Version` 仍在（有意输出）。
2. 如需收敛 `Server` 头，在反向代理层配置处理，不属网关代码改动。

### 2.5 ISS-12 登录失败响应形态可区分（新立）

**判定：测试程序产物，不构成缺陷，不修复。**

代码证据：

- 429 空体：`middleware/rate-limit.go:145-151` `writeRateLimited`——限流器先于 handler 拒绝，与登录逻辑无关。
- 登录失败统一文案：`controller/user.go:94` "Username or password is incorrect, or user has been banned"——存在 / 不存在 / 封禁账号返回同一文案。
- 本轮注入全部被拒且无回显（TC-09-08-10 Pass），无信息泄露面。

复测方法（冷却 20 分钟限流窗口后同形态对照）：

1. 冷却一个 Critical 限流窗口（默认 20 分钟，见 §3）。
2. 同一 IP 依次提交「存在用户 + 错误密码」「不存在用户 + 任意密码」登录各一次 → 两者文案一致；429 空体是限流信号，不是账号枚举信号。
3. 结论判读：「200/统一文案 vs 429/空体」的形态差异来自限流器与统一文案两层既有防护，不泄露账号存在性；台账去留（维持 open 或关闭）建议提交报告 §6 环节二归并裁决。

## 3. 基线口径纠正：ISS-11（本轮实测 Pass，维持 open）

报告本轮对 ISS-11 的实测为 **Pass**（注册探测全部 429 拒绝），维持 open 正确；但台账基线「注册无限速 / 无反自动化」的定性属**误判**，按「限流实测有效」纠正：

- 注册、登录、密码重置入口挂 `middleware.CriticalRateLimit()`（`router/api-router.go:48,79,81`）。
- 默认阈值 **20 次 / 20 分钟 / IP**（`common/constants.go:251-252`），env `CRITICAL_RATE_LIMIT` / `CRITICAL_RATE_LIMIT_DURATION` 可调。
- 本轮「第 1 次探测即 429」= 前序用例已耗尽当前窗口配额，非阈值异常。

复测方法：冷却 20 分钟后以独立 IP 从第 1 次起计数探测注册接口，记录首个 429 出现位置，与 20 次/20 分钟默认阈值对照（env 调整过时按实际值判读）。

台账建议：ISS-11 维持 open 对应的剩余面是「阈值独立值未固化」（报告承 Q-06），不是「无限速」；基线描述建议按本节改写。

## 4. §1 开放前置条件逐条表态

| 前置条件 | 回函表态 | 依据 |
|---|---|---|
| 1. HTTPS + 登录加密（ISS-07） | **接受**，转部署域执行 | 加密实现完整（`common/password_crypto.go`，公钥端点 `router/api-router.go:80`），缺的是部署侧配置；`product/09-安全与合规.md` §12 已列 HTTPS 基线 |
| 2. 匿名配置收口为最小状态集（ISS-06） | **建议撤销** | `/api/status` 各键均有明确功能消费者（§2.1 键-消费者表），无凭据/秘密值；`/api/setup` 初始化后只返回 `{status:true}`（`controller/setup.go:27-44`）。收口会破坏登录页 / Turnstile / 页脚 / 地址展示的启动渲染依赖 |
| 3. 密钥取回增加二次验证（ISS-08） | **建议撤销** | 属主限定已防他方取回（`controller/token.go:247-265`，他方 / 不存在不可区分）；每次取回进审计 `token.key_view`（`middleware/audit.go:225-227`）缓解滥用追溯；设计已文档化（09 §8），属「设计如此」而非缺陷 |

条件 1 执行域：部署侧（HTTPS + `password_login_encryption_enabled=true`），非网关代码改动。条件 2/3 如需保留，建议降级为部署指引 / 文档确认项，不作为代码修复前置条件。

## 5. Positive 结果确认（12 项 Pass，无需动作）

| TC 编号 | 报告结果 | 回函确认 |
|---|---|---|
| TC-04-01-11 | A 读 B 资料 / 检索 / 全站日志 403，本人读取正常 | 与属主过滤设计一致，确认 |
| TC-04-10-10 | 弱口令样本被拒，强口令对照受理 | 确认 |
| TC-04-10-11 | 两会话并存可用，闲置 60s 仍有效 | 确认（窗口精确值属后续口径固化，不影响本轮） |
| TC-04-10-12 | 登录前无 Set-Cookie 会话标识 | 确认 |
| TC-09-01-12 | 普通用户读兑换码列表 403 | 与权限矩阵一致，确认 |
| TC-09-01-13 | 普通用户读模型管理 403，无管理视图字段 | 确认 |
| TC-09-08-10 | 注入无 SQL 片段 / 错误串 / 堆栈 / 内部路径回显 | 确认 |
| TC-09-08-11 | 普通用户读渠道 403，上游地址不可达 | 确认 |
| TC-04-11-11 | 已存在 / 不存在用户名注册响应不可区分 | 确认 |
| TC-04-11-12 | 缺失字段注册被拒 | 确认 |
| TC-04-11-10 | 第 1 次起注册 429 被拒 | 确认（阈值承 Q-06，见 §3） |
| TC-09-07-09 | 注册限流探测第 1 次即拒绝 | 确认（同上） |

## 6. Blocked 项：TC-04-11-09 补跑建议

- 报告定性正确：限流环境下探测账户预创建失败属执行阻塞，非产品缺陷，不入缺陷清单。
- 补跑建议：冷却一个 Critical 窗口（默认 20 分钟，env `CRITICAL_RATE_LIMIT_DURATION` 可调）后补跑，或并入下轮执行窗口。
- 该用例验证目标（账户级锁定面）本轮无覆盖，补跑完成前不声称已覆盖。

## 7. 回函结论

- 5 项 Fail/新立全部不需代码修复；ISS-11 为基线口径纠正；12 项 Pass 确认。
- 放行前置条件建议收敛为 1 项（HTTPS + 登录加密，部署域）；条件 2/3 建议撤销（依据见 §4）。
- 最终放行结论仍由人类签署（报告 §6 环节三），本回函不替代签署。
