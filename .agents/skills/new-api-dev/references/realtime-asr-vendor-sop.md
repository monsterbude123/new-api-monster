# 实时语音/流式渠道接入 SOP（探针先行四段法）

> 来源：Phase 06（qwen-3.1/fun-asr/豆包 ASR 三家接入，2026-12-08~09）实测复盘，经独立对抗审批。
> 适用：任何「网关透传上游 WS 流式协议」的新渠道接入（ASR/TTS/实时对话族）。
> 配套：全局 tdd skill Anti-patterns「Fake server as co-conspirator」条；mm-gsd-core#51 F5-DOC（gate 措辞）。

## 核心判据（MUST/NEVER）

- **MUST 探针先行**：写适配器/fake 之前，先用 raw WS 客户端（手写帧或最小脚本）对真实上游跑通一次最小会话——以**服务端返回原文**为协议族指纹（`task-failed: Missing header.action` ⇒ DashScope 族；`session.failed: Invalid X-Api-Key` ⇒ key 体系错，非协议错）。NEVER 凭文档摘要直接写协议代码。
- **MUST 逐字对照官方示例**：fake fixture 的帧字段名/嵌套层级/取值枚举，逐字对照官方文档示例或真实抓帧——fixture 与解析器**共用同一个错键时会互相印证制造双绿假象**（实测：`task_parameters` vs `parameters`、`streaming: out/in` vs `duplex`，fake 全绿、真上游必现）。
- **NEVER 以「fake 全绿」证明协议正确**：fake 不校验协议细节；fake 绿只证管道通，协议正确性唯一判据 = 真实上游会话（H3 前置）。
- **MUST key 体系先探后用**：同厂商不同产品线（如火山方舟 vs 语音技术）key **不通用**（实测方舟 key 对 openspeech 域 401 Invalid X-Api-Key；百炼管理面 key（sk-ws-）对语音端点挂起不响应）。鉴权探测通过（101/握手指纹）才进入协议实现。
- **MUST usage 取终帧勿相加**：流式 ASR 的 usage（duration/tokens）为会话累计值，官方口径「勿相加」——tap 取**最后一次出现**（终帧覆盖语义），逐帧相加=重复计费（实测 qwen/豆包均为累计非递减）。

## 四段 SOP（每段的产出与放行判据）

```
段1 探针（raw WS/最小脚本）
  产出：服务端原文帧样（鉴权形态/事件名/错误原文）——写进渠道研究档案
  放行：真实会话全序列（created→音频→closed）走通，协议族指纹确认
段2 fake 集成测
  产出：适配器 + fake server 表测/回放（fixture 逐字对照段1抓帧）
  放行：表测+回放全绿（注意：这只证管道通，不证协议——见核心判据第 2 条）
段3 真实上游 E2E
  产出：真实 key 经适配器全序列 + usage 采集（对账基准）
  放行：转写/usage 与上游实报一致；异常断开路径按兜底规则实测
段4 经网关端到端
  产出：业务 token → 网关鉴权 → 渠道分发 → 上游 → 消耗日志
  放行：转写正确 + 计费公式与消耗日志分毫对账
```

## 已知坑位速查（三家实测）

| 坑 | 实测表现 | 处置 |
|---|---|---|
| 火山两条产品线 key 不互通 | 方舟 key（ark- 前缀）对语音端点 401 Invalid X-Api-Key | 语音用语音技术控制台 key；渠道密钥整值直传 |
| 百炼管理面 key（sk-ws-）≠ 语音端点凭据 | 对 openspeech 挂起无响应 | 百炼 WS ASR 用 sk-ws- key；豆包语音域不认 |
| ws 库升级被 400（服务端拒压缩协商） | ws 包握手 400，raw upgrade 挂起（=101 已接受） | perMessageDeflate:false 仍 400 时改 raw upgrade+手写帧 |
| Go 枚举零值抢分发路由 | ApiType int 零值=APITypeOpenAI，测试构造零值命中错行 | 分发表主路由用 payload 类型、ApiType 降级兜底；测试显式设 ApiType |
| 客户端无麦克风（HTTP+IP 直访） | getUserMedia undefined / Requested device not found | 浏览器加 `--unsafely-treat-insecure-origin-as-secure` 白名单 flag + `--use-file-for-fake-audio-capture=<wav>`；生产上 HTTPS |

## 四段各自的价值实证（为什么不能跳段）

- 跳过段1（凭文档摘要写协议）：豆包 v2 事件名/配置形态实测与摘要提取一致 ✓，但**阿里 qwen 的音频字段**摘要漏了「二进制帧」关键句——段1 的服务端原文是唯一免幻觉来源。
- 跳过段2：fake 不校验 → fixture 与解析器同错键双绿（M2 事故）。
- 跳过段3：H3 真实联调抓出 fake 永远测不出的策略解析键 bug（M2/M3 同源）+ usage 口径实证。
- 跳过段4：计费公式只有对到消耗日志/账单才闭环（06-R2 quota=369 分毫吻合实证）。
