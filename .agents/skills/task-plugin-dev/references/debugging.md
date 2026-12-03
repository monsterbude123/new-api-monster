# 任务插件调试速查

配合 `../SKILL.md` 使用。这里是**实测过的**行为对照，不是推测。

---

## 1. 三个模型名集合

```
客户端提交的          渠道「模型」列        渠道「模型映射」      插件 meta.models
   (客户端契约)        (能力表按它建条目)      (翻译)              (插件声明名)
       │                    │                    │                    │
       └──► 能力表命中 ─────┘                    │                    │
                            └──► model_mapping ───┘                    │
                                                  └──► 上游收到 ───────┘
```

**能用的只有渠道「模型」列里的名字。** 插件声明名提交上去会在分发阶段 503。

宿主折叠模型名只做 ASCII A–Z → a–z，不剥离分隔符（`pkg/jsplugin/model_fold.go`）。

---

## 2. 错误码对照

### 2.1 提交阶段

| 状态码 | code | 真实原因 | 处理 |
|--------|------|---------|------|
| 400 | `invalid_request` + `prompt is required` | **不是要 prompt**。音频异步端点不读这个字段；真因是模型名不属于该端点，或请求未按该端点的形态接管 | 按 §3 核对模型名 |
| 400 | `invalid_request`（其它） | 请求体不是 multipart / 缺 `file` / 音频为空 | 检查表单 |
| 400 | `model_price_error` | 模型没有可用的计费表达式 | 后台配 `plugin_billing_expr["<key>::<model>"]` |
| 400 | `plugin_usage_invalid` | 插件上报的用量事实不合法 | 对齐插件与模型的用量口径 |
| 400 | `plugin_request_invalid` | 插件 `decodeRequest` 抛错或返回结构不对 | 看插件日志 |
| 400 | `task_plugin_system_disabled` | 任务插件总开关关闭 | 后台开 `TaskPluginEnabled` |
| 401 | `invalid_api_key` | 令牌无效 | 检查 `Authorization` |
| 403 | `model_access_denied` | 令牌无权访问该模型 | 后台开通 |
| 429 | `rate_limit_exceeded` | 限流 | 退避重试 |
| 上游的 | `fail_to_fetch_task` | 上游提交失败，状态码取上游的 | `message` 为 `{"detail":"Not Found"}` 时多半是模型名被原样转发给了上游 |
| 503 | `model_not_found` | 没有渠道承载该模型 | 确认渠道已启用、模型在「模型」列里 |
| 503 | `model_not_found` | 该端点没有插件提供这个模型 | 提交了别的 provider 的模型名 |

### 2.2 查询阶段

| 状态码 | code | 真实原因 |
|--------|------|---------|
| 400 | `task_not_exist` | 任务号错，或查询用的令牌与提交时不同 |
| 400 | `task_plugin_disabled` | 承载任务的插件被禁用 |
| 400 | `invalid_api_platform` | 任务记录的平台无法解析 |
| 501 | `not_implemented` | 平台不支持音频任务渲染 |

### 2.3 失败响应的形状

**两个阶段一致**，都是扁平的：

```json
{"code": "...", "message": "...", "data": null}
```

不是 `{"error": {...}}`。提交**成功**时返回的是任务对象本身，不带 `code`/`message` 包装层。

任务**失败**（`status: "failed"`）时，任务对象里带 `error: {code, message}`——那是任务对象的字段，与上面的错误信封是两回事。

---

## 3. 模型名核对流程

```
客户端提交了什么？
  │
  ├─ 是渠道「模型」列里的名字？
  │    └─ 是 → 正常，继续查别的
  │    └─ 否 → 能力表没有它 → 503 model_not_found
  │
  └─ 提交后报错，且是 prompt is required？
       └─ 模型名命中了**别的**渠道（能力表里别的 provider 也带这个名字）
          → 请求被送到那条渠道，按它的 provider 身份处理
          → 改用该 ASR 插件渠道的「模型」列里的名字
```

**实测示例**（同一网关上两个 ASR 渠道）：

| 提交的 model | 能力指向 | 结果 |
|-------------|---------|------|
| 老同步渠道的模型名 | 老同步渠道（type 1） | 400 `prompt is required`（被当成那个 provider 的任务处理） |
| 插件声明名 | 无 | 503 `model_not_found` |
| **任务插件渠道「模型」列里的名字** | 任务插件渠道（type 61） | **200 → succeeded** |

---

## 4. 平台解析：类型会伪装成插件

`relay/relay_adaptor.go` 的 `taskPluginKeys` 把**渠道类型**映射到插件 key：

```go
constant.TaskPlatform(strconv.Itoa(constant.ChannelTypeOpenAI)): "sora",
```

所以一条 type 1（OpenAI 兼容）的老渠道，在任务链路上会以 **Sora 插件**的身份被处理。`GetTaskPlatform` 的取值优先级：

```
c.GetString("task_plugin_key")   ← type 61 渠道才有
  ↓ 为空则
c.GetInt("channel_type")         ← 老渠道走这条
  ↓ 为 0 则
c.GetString("platform")           ← 协议认领时才有
```

**排查这类诡异报错时，第一件事是确认请求最终由哪个插件处理。**

---

## 5. 端点与兜底

| 端点 | 协议 | 非插件兜底 | 判定该不该加 |
|------|------|-----------|------------|
| `POST /v1/audio/transcriptions/tasks` | `openai_audio` | **无** | 该加 |
| `POST /v1/videos` | `openai_video` | 有 | **不该加** |
| `POST /v1/images/generations` | `openai_image` | 有 | **不该加** |
| `POST /v1/responses` | `openai_responses` | 有 | **不该加** |

「无兜底」= 模型没被认领时若放行，请求会掉进**碰巧带这个模型的那条渠道**，由不相干的插件处理，报出与真因无关的错误。

---

## 6. 计费核对

任务日志（`other` 字段）里看：

| 字段 | 期望 |
|------|------|
| `billing_mode` | `tiered_expr` |
| `matched_tier` | 表达式命中的档位名 |
| `usage_facts.duration` | 音频秒数，与实际时长一致 |
| `admin_info.quota_saturation` | 不出现（出现说明有饱和钳制） |

**扣费与时长不成正比** = 表达式没配上（回落成模型倍率的固定额度）。

---

## 7. 上游响应体去哪了

任务提交失败时，上游响应体**只进客户端响应，不进系统日志**（`TaskUpstreamBodyError` 的占位符机制）。所以：

- 客户端 `message` 里有上游返回体 → 正常的
- 系统日志里只有占位符 → 正常的，不是丢日志
