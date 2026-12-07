# Ali Bailian ASR 实时语音识别 — 运维口径（ops）

适用范围：渠道类型 `Ali Bailian ASR`（ChannelTypeAliBailianASR = 64），端点 `GET /v1/realtime/asr?model=<model>`，模型 `fun-asr-realtime`（按秒计费）与 `qwen-audio-3.1-asr-flash-streaming`（按 token 计费）。本文是运维配置口径的唯一入库载体（裁决 R1-W7）；`.planning/` 不作为运维依据。

## 1. 并发三件套（D-15 配置口径，无新代码）

### 1.1 workspace 并发配额查证 ——【人工项 H1，挂账中】

- 阿里云百炼实时 ASR 的并发配额按 **workspace** 维度计（待 H1 联调查证确认：workspace vs 账号维度 + 当前档位数值）。
- 查证方法：登录百炼控制台 → 目标 workspace → 模型服务限流页，记录 fun-asr-realtime 的并发路数档位。
- 在 H1 完成前，容量规划按「每 workspace ≥ 20 路可用」保守估计（本仓 20 路门槛已在 fake-upstream 层验证通过，见 §4）。

### 1.2 多 workspace 横扩 —— 网关零代码

- 渠道 key 每行一个 JSON：`{"api_key": "...", "workspace_id": "..."}`；不同 workspace 填不同行。
- 渠道选择多 key 模式（MultiKeyMode 轮询/随机）后，网关按行轮询分发，推理域名自动带上 `wss://<workspace_id>.<region-host>` 前缀。
- 扩容动作 = 在渠道 key 里追加 workspace 行，不改网关配置与代码。

### 1.3 排队保护 —— 把上游配额同步为并发上限

- 将 H1 查证所得的每 workspace 并发配额，同步配置为网关 `ConcurrencyMiddleware` 对应用户/分组的并发上限。
- 超出上限的建连请求进入既有等待队列排队，不直击上游；队列超时报 "Timed out waiting"。
- 上游提额后，先改网关并发上限，再观察消耗日志中的会话时长分布。

## 2. 部署面：反代 / 网关 WebSocket 长连接

- **读超时**：反代（nginx `proxy_read_timeout` / HAProxy `timeout tunnel` / 云 LB idle timeout 等）必须 **≥ 单连接最大时长**。网关侧单连接上限默认 3600s（`relaycommon.MaxTaskDurationSeconds`，业务上限 `MaxAsrAudioSeconds` 同为 3600），建议反代配置 ≥ 3700s。
- **空闲超时**：网关默认 60s 无帧即断（上游有 heartbeat 帧，判定基于任意帧）；反代 idle 超时应 ≥ 70s，避免抢在网关守卫前掐断空闲连接。
- **帧上限**：网关单帧读上限 256KB；反代如有 `proxy_buffering`/消息大小限制需允许该值。
- **容量参考**：每个活跃 ASR 连接占用网关 **2-3 个 goroutine**（上行/下行/守卫泵，经 gopool 池化）。20 路并发 ≈ 60 goroutine 增量，内存增量可忽略；按「并发路数 × 3」预估即可。
- **升级头**：确认反代对 `/v1/realtime/asr` 路径透传 `Upgrade` / `Connection` 头（与既有 `/v1/realtime` OpenAI 路径同组中间件链）。

## 3. 线上灰度开关建议

1. **定价先行（fail-closed）**：未配置单价的 ASR 模型会拒绝建连（合成 task-failed），属预期行为。开灰度前先在定价页确认：fun-asr 系显示秒单价（billing_usage_schema.seconds 已代码级装填），qwen-3.1 系显示 token 双价。
2. **单 workspace → 多 key**：先配 1 行 key 的渠道灰度 1-2 个租户；消耗日志核对（时长 `asr_duration_seconds`、兜底原因 `admin_info.fallback_reason`）无异常后，再追加 workspace 行横扩。
3. **并发阶梯**：并发上限从 5 → 10 → 20 阶梯放开，每档观察守卫触发（idle timeout / max duration）与兜底分级比例；异常断连兜底是审计口径，非常态计费路径，占比高说明链路质量有问题。
4. **回滚**：下线渠道（禁用渠道或移除模型）即切断新连接；存量连接由守卫与强断开关（wsmanager KindRealtime 管理员强断）收尾。

## 4. 并发验收记录（fake-upstream 层）

- 入口：适配器直驱（`relay/channel/ali_bailian_asr/load_test.go` TestAsrConcurrentSessions），前置中间件语义由既有中间件/集成测试承载。
- **20 路为门槛**：全部会话正常完成、终局 usage 正确、在途会话计数归零、goroutine 回落基线（无泄漏）——CI 绿。
- 50 路 / 100 路为**观察项**（同断言，仅记录，不作为产品门槛），见该测试日志。
- **真实上游 20 路并发属人工项 H5，挂账中**：任一路径凑齐 20 路容量（D-15：不等提额审批，可用 §1.2 横扩凑齐）后执行真实 E2E 验收。

## 5. 人工项挂账一览（本 phase 遗留）

| 项 | 内容 | 状态 |
| --- | --- | --- |
| H1 | workspace 并发配额口径查证（维度 + 档位） | 挂账，§1.1 |
| H2 | Fun-ASR duration 累计/增量口径联调首验 | 挂账 |
| H3 | 真实上游 E2E（全事件序列） | 挂账 |
| H4 | 计费对账（消耗日志 vs 账单） | 挂账 |
| H5 | 真实 20 路并发验收 | 挂账，§4 |
