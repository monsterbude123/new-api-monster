# Ali Bailian ASR 实时语音识别 — 运维口径（ops）

适用范围：渠道类型 `Ali Bailian ASR`（ChannelTypeAliBailianASR = 64），端点 `GET /v1/realtime/asr?model=<model>`，模型 `fun-asr-realtime`（按秒计费）与 `qwen-audio-3.1-asr-flash-streaming`（按 token 计费）。本文是运维配置口径的唯一入库载体（裁决 R1-W7）；`.planning/` 不作为运维依据。

## 1. 并发三件套（D-15 配置口径，无新代码）

### 1.1 上游限流查证 ——【人工项 H1：官方证据已入档（2026-12-08），实证档位待 §3.1 探测】

**官方文档证据（help.aliyun.com/zh/model-studio/rate-limit，2026-12-08 取证）：**

- 限流口径：流式 ASR 限的是**新建会话频率**——fun-asr-realtime **RPS 20**（每秒新建 20 路）；qwen-audio-3.1-asr-flash-streaming RPM 1200。**不是同时保持连接数**。
- 限流维度：**主账号级**——RAM 子账号、业务空间、API Key 调用量**合并计算**；业务空间可单独设限流值，未设则共享账号级配额。⚠ 修正早期「按 workspace 计」假设：默认共享账号级，**横扩多 workspace 不增并发上限**，除非逐空间单设限流值。
- 并发连接硬顶：官方无公开数字，动态上限走 `Throttling.Concurrency` 错误码（模型服务错误码页官方原文）——**真实路数只能实证**（§3.1 阶梯探测）。
- 提额：无自助按钮，联系商务经理/工单；「充值不改变静态 RPM/TPM 阈值」。
- 免费额度期（36,000 秒/90 天）限流与付费**同口径**。
- 控制台查证入口：`bailian.console.aliyun.com/cn-beijing/costing-balance/quota-managements`（模型限额）与 `/model/telemetry`（QPS 峰值监控）。

**容量规划口径（据此更新）：**

- 新建频率侧：RPS 20 ⇒ 20 路长连接会话的建连瞬发远低于上限，**新建频率无提额需求**。
- 并发路数侧：动态硬顶未知 ⇒ 以 §3.1 `ASR_E2E_CONCURRENCY` 阶梯探测的实证下界为准（探测即 H1 收口动作）。
- 横扩策略修正：多 workspace 用于**绕开动态并发硬顶**（若实证 <20）或计费隔离，而非绕开 RPS（RPS 账号级共享，横扩不增）。

**实证记录（2026-12-08，真实上游探测，默认业务空间/免费额度期）：**

- qwen-audio-3.1-asr-flash-streaming 并发阶梯：5/5、10/10、**20/20 全成功**，零 `Throttling.Concurrency` 拒绝——动态并发硬顶实证下界 **≥20 路**，20 路业务需求**无需提额**。
- RPS 侧：20 路会话在 ~7s 内建连完成（建连频率 ~3/s），远低于 RPS 20 上限。
- 剩余动作：月账单出账后由运营在控制台核对一次实际计费口径（H4 控制台侧）。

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

### 3.1 真实上游联调 runbook（env 门控 harness：H2/H3/H4/H5）

入口 `relay/channel/ali_bailian_asr/realupstream_test.go`，驱动方式与 fake 集成矩阵一致（适配器直驱 `DoResponse`，两端 websocket 进 `RelayInfo`），仅上游从 fake 换真；无 `ASR_E2E_KEY` 时整体 Skip，不占 CI、不耗真实配额。

**① 设置环境变量：**

```bash
export ASR_E2E_KEY=sk-xxxxxxxx        # 真实 DashScope API key（裸 key，非渠道 JSON 形态；测试内拼 {"api_key","workspace_id"}）
export ASR_E2E_WORKSPACE=<workspace_id>
export ASR_E2E_REGION=cn-beijing.maas.aliyuncs.com/api-ws/v1/inference   # 可选，缺省即此值
export ASR_E2E_AUDIO=/path/to/probe.wav   # 可选，缺省测试内生成 2 秒 16k 单声道正弦 wav
export ASR_E2E_MODEL=fun-asr-realtime     # 可选，缺省 fun-asr-realtime（H2 首验对象）
```

key 安全：真实 key 不落盘、不进日志——测试日志只打前 6 位掩码；跑完 `unset ASR_E2E_KEY`。`ASR_E2E_AUDIO` 请用 16k 单声道 wav（run-task 按此声明 sample_rate=16000 / format=wav）。

**② 单会话全序列（H2/H3，产出 H4 对账数据）：**

```bash
go test ./relay/channel/ali_bailian_asr/ -run RealUpstream -count=1 -v
```

**③ 并发阶梯探测（H5/H1 实证）：**

```bash
ASR_E2E_CONCURRENCY=20 go test ./relay/channel/ali_bailian_asr/ -run RealUpstream -count=1 -v
```

`ASR_E2E_CONCURRENCY>1` 时追加并发档测试：按 5/10/20 逐档（仅跑 ≤ 该值的档位）各发一波并发会话，复用同一 wav，加速送帧（5× 实时）。

**判读：**

- **H2**：看 `H2 evidence:` 行——捕获 ≥2 个带 usage 的非心跳帧时，测试已断言逐帧非递减（D-05 累计口径的直接证据），并输出首末 duration 差；不足 2 帧会显式打 inconclusive。若断言失败（帧间递减），说明上游是增量口径，需回改 tap（D-05 挂 reversible 可逆）。
- **H3**：`task-started` / `task-finished` 两个 require 通过 + `settlement usage:` 行即全事件序列（含网关 usage 旁路与结算）打通。
- **H4**：把 `settlement usage:` 行（duration / tokens / forwarded_bytes / declared）与网关消耗日志（`asr_duration_seconds`、兜底原因 `admin_info.fallback_reason`）、百炼控制台用量账单三方并排核对。
- **H5/H1**：看逐档 `tier N | sessions N | ok X | failed Y` 表→反推 workspace 真实并发档位：某档全绿即实测并发下界；上游拒绝形态逐行列出（`task-failed <code>` / `handshake rejected (HTTP 4xx)` / 无 task-started 等）。查证结果回填 §1.1，并同步 §1.3 的网关并发上限。

### 3.2 用户层验收页（浏览器，无需跑测试）

`web/public/asr-realtime-playground.html` 随前端构建伺服于 **`/asr-realtime-playground.html`**：填网关地址 + API Token（sk-…，仅存本机 localStorage）+ 模型 → 点「开始识别」说话，页面展示 task-started / 实时转写 / task-finished usage / task-failed 错误码。鉴权走 WS 子协议 `openai-insecure-api-key.<token>`（TokenAuth 既有通道，token 不进 URL；middleware/auth.go）。音频：麦克风 16k PCM16 白名单直推。结束后按 §3.1 的 H4 口径三方对账：页面用量 vs 网关消耗日志（quota、`asr_duration_seconds`）vs 百炼账单。麦克风需安全上下文（https/localhost）；模型未配价时网关 fail-closed 拒连属预期（D-03）。

**部署后计费冒烟（2026-12-10 新增，每次换库/重部署必做）**：任选一模型在验收页跑一次 ≥10 秒真实语音，三查——

1. 日志页出现**消费**行（type=消费、quota>0、明细含计费口径：表达式模型带 `billing_mode=tiered_expr`，按秒模型带 `asr_duration_seconds`）；
2. **无新增失败行**（正常收尾不记失败；失败行=定价缺失 `model_price_error` 或客户端协议族用错 `header.action`）；
3. 余额减少量 = 用量 × 单价（分毫对账）。

三者缺一即定价/部署未生效，按 §6 引言核对载体后重配再冒烟。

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

H2/H3/H4/H5 已具备 env 门控 harness（§3.1，`relay/channel/ali_bailian_asr/realupstream_test.go`）：拿到真实 key 后一条命令可跑；无 key 时全部 Skip，不占 CI。

## 6. 定价换算与管理台配置（pricing）

> **定价载体（2026-12-10 更新，上游合并引入计费表达式系统后）**：两个载体并存，按模型族选择——
>
> - **按 token 的 ASR 模型（qwen 系）**：首选**控制台「模型定价」页的计费表达式**（USD 真价格，无需 ÷2 换算）：`tier("base", p * <输入USD/M> + c * <输出USD/M>)`。qwen-3.1-asr-flash-streaming 官方价（北京按量付费，2026-12-10 业务部提供官方定价页截图）为**输入 0.8 元/M、输出 2.7 元/M**，折 USD 即 `tier("base", p * 0.1111 + c * 0.375)`。结算走冻结快照（`TryTieredSettle`），与全站 token 计价同链路；ASR 结算已接入该载体（2026-12-10 修复，此前只读旧倍率表导致定价 UI 配置对 ASR 不生效、会话全量 fail-closed）。旧版倍率载体仍兼容但已弃用，勿双载体并存。
> - **按秒的 ASR 模型（fun-asr / seed-asr 系）**：仍走**旧版「模型固定价格 ModelPrice」**（USD/秒）。定价 UI 的 token 表达式在按秒族会被 fail-closed 拒绝（token 表达式对时长计价模型恒为零，防白嫖）；按次 `fixed()` 表达式在 realtime 端点准入即拒。
> - **fail-closed 口径（D-03）**：模型无可用计费配置时拒绝结算、零计费、只落失败日志（预扣费接线 G-06-2 后提前到建连拒绝）。**计费配置是环境态数据，不随代码走——换库/重部署后必须重配并按 §3.2 冒烟。**

### 6.1 换算公式与示例值

统一公式：**人民币挂牌价 ÷ 汇率 7.2 = USD 价**。按秒模型直接落 ModelPrice（USD/秒）；按 token 模型换算为表达式系数（USD/M）或旧倍率（倍率 1 ≡ 2 USD/M tokens）。

> **⚠ 更正（2026-12-10）**：本节早前记录的「qwen 输入 6 元/M、输出≈输入×0.75」**有误**，以官方定价页为准（业务部提供的北京按量付费截图）：**输入 0.8 元/M、输出 2.7 元/M**；官方输入折算口径为**每秒音频 ≈ 25 token**，输出按正常人语速 250 token/min 估算，合计 **0.001875 元/min**。

| 模型 | 官方挂牌价（中国内地/北京按量） | 换算（÷7.2） | 管理台载体 | 填入值 |
| --- | --- | --- | --- | --- |
| qwen-audio-3.1-asr-flash-streaming 输入 | 0.8 元/M tokens | 0.1111 USD/M | 定价 UI 表达式 p 系数 | `tier("base", p * 0.1111 + c * 0.375)` |
| qwen-audio-3.1-asr-flash-streaming 输出 | 2.7 元/M tokens | 0.375 USD/M | 同上 c 系数 | （旧载体：ModelRatio `0.0556` + CompletionRatio `3.375`） |
| fun-asr-realtime | 0.00033 元/秒（官方实时语音识别页价格行已核） | 0.0000458 USD/秒 | ModelPrice（USD/秒，旧载体） | `0.0000458` |

时长上限查证（2026-12-10，官方 [实时语音识别文档](https://help.aliyun.com/zh/model-studio/real-time-speech-recognition) 规格表逐字核验）：qwen-audio-3.1-asr-flash-streaming 与 fun-asr-realtime 的「音频大小/时长」官方口径均为**「不限」**——文档与网关侧的「单连接 ≤ 1 小时」是**网关自设防护**（D-06：`MaxTaskDurationSeconds`/`MaxAsrAudioSeconds`=3600s），**不是厂商限制**；对外口径与反代配置（§2）按网关上限表述即可。

fun-asr 系填价后由 `billing_usage_schema.seconds` 在定价页展示为「语音识别单价」（D-13）。计费 fail-closed（D-03）：模型未配价即拒绝结算、零计费（预扣费接线 G-06-2 后提前到建连拒绝）。

### 6.2 管理台应用路径与 PUT /api/option/ 载荷示例

路径：**系统设置 → 倍率设置 → 模型价格 / 模型倍率 / 补全倍率** 三处 JSON 编辑框（旧载体；按秒族的 ModelPrice 仍走这里。按 token 的 qwen 系改走「模型定价」页表达式，见 §6 引言）。

注意：三处 JSON 均为**整表替换**（后端 `LoadFromJsonString` 全量覆盖，非单键 patch）。先从编辑框（或 `GET /api/option/`）取当前全量 JSON，追加条目后整体提交；漏带旧条目会把既有定价清空。API 直更（管理员会话）：

```bash
# 模型价格：fun-asr-realtime 秒单价（USD/秒）
curl -X PUT 'https://<网关>/api/option/' -H 'Authorization: Bearer <admin-token>' -H 'Content-Type: application/json' \
  -d '{"key":"ModelPrice","value":"{\"fun-asr-realtime\":0.0000458}"}'

# 模型倍率：qwen-audio-3.1-asr-flash-streaming 输入价（官方 0.8 元/M ÷7.2 ÷2，2026-12-10 更正）
curl -X PUT 'https://<网关>/api/option/' -H 'Authorization: Bearer <admin-token>' -H 'Content-Type: application/json' \
  -d '{"key":"ModelRatio","value":"{\"qwen-audio-3.1-asr-flash-streaming\":0.0556}"}'

# 补全倍率：qwen-audio-3.1-asr-flash-streaming 输出 2.7 元/M ÷ 输入 0.8 元/M = 3.375
curl -X PUT 'https://<网关>/api/option/' -H 'Authorization: Bearer <admin-token>' -H 'Content-Type: application/json' \
  -d '{"key":"CompletionRatio","value":"{\"qwen-audio-3.1-asr-flash-streaming\":3.375}"}'
```

`value` 是整表 JSON 的**字符串**形态（option 表按字符串存储）。控制台操作等价：在对应 JSON 编辑框粘贴含新条目的全量 JSON → 保存。更新后到定价页确认两模型分别显示秒单价与 token 双价，再按 §3 灰度。

## 6.3 附录：百炼管理面 ACS3 签名自动化脚本（实测可用，2026-12-08）

以下脚本已实测打通 ModelStudio OpenAPI 2026-02-10（ROA 表单扁平编码）：`ListWorkspaces` / `CreateApiKey` / `ListApiKeys` / `DisableApiKey`（PUT `/modelstudio/apikeys/{id}/disable`，注意版本号带横线 `2026-02-10`、表单键扁平化 `auth.accessibleModels.1` 形态、禁用为 PUT 斜杠路径）。AK/SK 从 `ALIBABA_CLOUD_ACCESS_KEY_ID` / `ALIBABA_CLOUD_ACCESS_KEY_SECRET` 读取（建议 RAM 子账号，用后轮换）。GET 版（改 POST+form 体能做创建/禁用）：

```js
// acs3-msapi.mjs — 用法: node acs3-msapi.mjs ListWorkspaces cn-beijing '{"workspaceName":"..."}'
import crypto from "node:crypto";
const ak = process.env.ALIBABA_CLOUD_ACCESS_KEY_ID, sk = process.env.ALIBABA_CLOUD_ACCESS_KEY_SECRET;
const [action, region, qsJson] = process.argv.slice(2);
const extra = qsJson && qsJson !== "{}" ? JSON.parse(qsJson) : {};
const host = `bailian.${region}.aliyuncs.com`; // 管理面: modelstudio.cn-beijing.aliyuncs.com
const params = new URLSearchParams({ Action: action, Version: "2026-02-10", ...extra });
const canonicalQS = [...params.entries()].sort(([a],[b]) => a<b?-1:1)
  .map(([k,v]) => encodeURIComponent(k)+"="+encodeURIComponent(v)).join("&");
const now = new Date().toISOString().replace(/\.\d{3}Z$/, "Z");
const nonce = crypto.randomUUID();
const payloadHash = crypto.createHash("sha256").update("").digest("hex");
const signedHeaders = "content-type;host;x-acs-action;x-acs-content-sha256;x-acs-date;x-acs-signature-nonce;x-acs-version";
const canonicalHeaders = `content-type:application/json\nhost:${host}\nx-acs-action:${action}\nx-acs-content-sha256:${payloadHash}\nx-acs-date:${now}\nx-acs-signature-nonce:${nonce}\nx-acs-version:2026-02-10\n`;
const canonical = `GET\n/\n${canonicalQS}\n${canonicalHeaders}\n${signedHeaders}\n${payloadHash}`;
const sts = `ACS3-HMAC-SHA256\n${crypto.createHash("sha256").update(canonical).digest("hex")}`;
const sig = crypto.createHmac("sha256", sk).update(sts).digest("hex");
const res = await fetch(`https://${host}/?${canonicalQS}`, { headers: {
  "content-type": "application/json", "host": host, "x-acs-action": action,
  "x-acs-content-sha256": payloadHash, "x-acs-date": now, "x-acs-signature-nonce": nonce,
  "x-acs-version": "2026-02-10",
  "Authorization": `ACS3-HMAC-SHA256 Credential=${ak},SignedHeaders=${signedHeaders},Signature=${sig}`,
}});
console.log("HTTP", res.status, (await res.text()).slice(0, 3000));
```

坑位记录（实测踩过）：① 管理面与推理面是两个 host（`modelstudio.*` vs `bailian.*`），动作集不同；② ROA 表单体必须**扁平键**（`auth.accessibleModels.1`），嵌套 JSON 会报 "Flat format is required"；③ 版本号**必须带横线**（`2026-02-10`），`20260210` 报 InvalidVersion；④ 禁用 key 是 **PUT** `/modelstudio/apikeys/{id}/disable`（冒号式路径 404）。

### 6.3.1 复核（2026-12-08 晚间）：RPC query 式已失效，ROA 路径式可用

上表 GET 版脚本（`?Action=ListWorkspaces&Version=2026-02-10` query 风格、bailian host）**当日晚间复测全部报 `InvalidVersion`**——正确形态是 **ROA 路径式**：路径承载资源、`x-acs-version` 头承载版本、**query 里不放 Action/Version**（放就报 InvalidVersion）。实测可用清单（host=modelstudio.cn-beijing.aliyuncs.com，AK/SK 同前）：

| 动作 | 形态 |
| --- | --- |
| 列 workspace | `GET /modelstudio/workspaces` → `workspaces[].workspaceId`（本账号默认空间 `llm-70f4n8u7mfozfvim`，apiHost 与推理 wss 子域一致） |
| 列 key | `GET /modelstudio/apikeys`（`disabled` 0/1；列表与详情的 `apiKeyValue` 一律打码） |
| **铸 key** | `POST /modelstudio/apikeys`，表单扁平键：`workspaceId`、`description`、`auth.accessibleModels.1=<model>`、`auth.accessibleModels.2=<model>`——**创建响应是全值唯一来源** |
| 禁用 key | `PUT /modelstudio/apikeys/{apiKeyId}/disable` |

本地验收实例已用此流程铸 scoped key（9422324，仅两 ASR 模型可用）挂入渠道并完成真实百炼 E2E 对账；不再需要时禁用该 keyId 即可。

### 6.3.2 厂商帧合同实测（2026-12-08 晚，真实上游；晚间二次复核修正）

- **转写文本**在 `payload.output.sentence.text`（分句进行中 `sentence_end=false`，完结 `true`）。TTS 合成语音实测转写准确（15 帧中 13 帧非空文本，整句近乎全对）；无语音内容（正弦音/静音）时识别帧照常返回但 text 为空串。
- **usage 回显与语音内容相关**（初期「不回 usage」的结论系正弦音所致，修正）：真实语音时 `result-generated` 与 `task-finished` 均携带累计 `{"duration":8}` 口径（duration 为厂商累计计秒，与音频文件长度不必相等）；无语音内容时不回。**两种情况网关均有设计内结算路径**（有 usage → 秒/Token 结算；无 → 字节兜底 + `fallback_reason` 审计），对账时以消耗日志的 `fallback_reason` 区分口径即可。
- 验收页自带「🔊 试听上行音频」：回放网关实际转发的 16k PCM——听到自己说话 = 采集链 OK（转写应出现）；听不到/杂音 = 麦克风采集问题（换输入设备或在真实 Chrome 中测试，内置 Browser 面板无音频端点）。
