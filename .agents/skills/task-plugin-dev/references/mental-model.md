# 心智模型：三层与三个模型名集合

> 本文是 `task-plugin-dev` 的知识附件：理解任务链路的前提，最容易踩坑的一节。
> 流程见 [../SKILL.md](../SKILL.md)。

一次任务请求穿过三层，三层各认一套"模型"：

```
客户端 ──▶ 宿主路由层 ──▶ 分发层(选渠道) ──▶ 插件适配器 ──▶ 上游
          PinTaskPluginEndpoint  能力表 abilities   jsplugin adaptor
```

## 1. 三个模型名集合（务必分清）

| 集合 | 谁定义 | 装在哪 | 作用 |
|------|--------|--------|------|
| **插件声明名** | 插件作者 | `meta.models`（`plugins/tasks/<key>/plugin.js`） | 插件**内部**的模型标识，也是协议索引的键 |
| **渠道暴露名** | 运维在后台填 | 渠道的「模型」列（`channels.models`） | **客户端提交**的名字；能力表按它建条目 |
| **映射后名字** | 运维在后台填 | 渠道的「模型映射」（`channels.model_mapping`） | 暴露名 → 声明名的翻译，供上游使用 |

**关键事实**：`AddAbilities`（`model/ability.go`）**只按渠道的「模型」列**建能力条目。插件声明名不在能力表里，渠道暴露名也不在插件里。两者靠 `model_mapping` 打通。

## 2. 由此推出的三个必然结论

1. **客户端只能提交渠道暴露名**。提交插件声明名 → 能力表查不到 → 分发阶段 503 `model_not_found`。
2. **插件 key 与模型名无关**。`meta.key` 是插件身份（决定用哪个插件），`meta.models` 是模型标识。两者同名是巧合，不是约定。
3. **渠道类型 ≠ 插件**。`taskPluginKeys`（`relay/relay_adaptor.go`）把**渠道类型**映射到插件 key，例如 `ChannelTypeOpenAI`(1) → `sora`。于是「一个 OpenAI 类型的老渠道」在任务链路上会以 Sora 插件的身份被处理。**这会让请求落进完全不相干的插件的请求形态校验里。**

## 3. 端点与协议：路由先于一切

| 协议 | 端点 | 非插件兜底 |
|------|------|-----------|
| `openai_audio` | `POST /v1/audio/transcriptions/tasks`、`GET /v1/audio/transcriptions/tasks/:task_id` | **无** |
| `openai_video` | `POST /v1/videos` 等 | 有（普通渠道） |
| `openai_image` | `POST /v1/images/generations` 等 | 有 |
| `openai_responses` | `POST /v1/responses` 等 | 有 |

**「无兜底」意味着**：模型没被插件认领时，若放行到分发，请求会被送到**能力表里碰巧带这个模型的那条渠道**（可能是另一个 provider 的渠道），然后由那个 provider 对应的插件处理，最终报出**与真实原因无关的错误**。

`openai_audio` 正是这种端点，所以宿主在提交链路对它做专门判定（见 [host-redlines.md](host-redlines.md) §1）。其它端点有兜底，**不得**套用同一判定。

## 4. 模型名核对流程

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
          → 改用该任务插件渠道「模型」列里的名字
```

**实测示例**（同一网关上两个 ASR 渠道）：

| 提交的 model | 能力指向 | 结果 |
|-------------|---------|------|
| 老同步渠道的模型名 | 老同步渠道（type 1） | 400 `prompt is required`（被当成那个 provider 的任务处理） |
| 插件声明名 | 无 | 503 `model_not_found` |
| **任务插件渠道「模型」列里的名字** | 任务插件渠道（type 61） | **200 → succeeded** |
