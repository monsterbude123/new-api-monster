# 开发一个新插件

> 本文是 `task-plugin-dev` 的知识附件：插件骨架、meta 字段、协议钩子、计费用量。
> 流程见 [../SKILL.md](../SKILL.md)；契约权威是 `docs/plugin-api/v1.md`（改插件前后必读）。

## 1. 骨架

```
plugins/tasks/<key>/
├── plugin.js          # 插件主体（ESM，导出一个 JavaScript 模块）
├── icon.svg           # 可选，渠道列表图标
└── ...
```

宿主在 `plugins/embed.go` 打包，`pkg/jsplugin/registry.go` 编译与登记。

## 2. `meta` 必备字段

```js
export const meta = {
  apiVersion: 1,
  key: "my-plugin",              // 全局唯一；与渠道的 setting.task_plugin_key 对应
  name: "My Plugin",             // 后台展示名
  version: "1.0.0",
  author: { name: "..." },
  channelTypes: [61],            // 61 = 任务插件渠道；也可用 55/1 等原生类型
  models: ["upstream-model-id"], // 插件声明名（上游侧标识）
  fetchMode: "per_task",         // 或 "batch" 等，见 v1.md
  protocols: ["openai_audio"],   // 认领宿主协议时必填
  usageSchema: { /* 计费用量事实 */ },
  usageProfiles: [ /* 按模型覆盖 usageSchema */ ],
  auth: { /* 密钥分段说明 */ },
};
```

**`meta.models` 与渠道「模型」列的关系**：插件声明名是上游认的；渠道暴露名是给客户端的。两者不同就在渠道上配 `model_mapping`：

```
渠道「模型」列：      my-asr-v1
渠道「模型映射」：    {"my-asr-v1": "upstream-model-id"}
插件 `meta.models`：  ["upstream-model-id"]
```

## 3. 认领宿主协议（推荐路径）

认领协议后，宿主接管端点语义（收包、解码、渲染、错误封装），插件只实现协议钩子：

```js
export const protocols = {
  openai_audio: {
    decodeRequest: (ctx) => ({ kind: "submit", model, requestBody: {...} }),
    render: (ctx) => ({ status: "succeeded", text, duration, segments, language }),
  },
};
```

- `decodeRequest` 的 `ctx.body.kind` 必须是 `"multipart"`（音频）、`"json"`（图片等）；文件以 `ctx.body.files[]` 给出，字段名与 `durationSeconds` 见 v1.md。
- `render` 必须返回**任务对象**；非终态返回 `{}`（宿主会拒绝 null/数组/标量）。
- 宿主**不会**把 `buildSubmitRequest` 的局部变量传给 `parseSubmitResponse`——需要在两次调用间复用的值，随 `requestBody` 持久化。

**不认领协议**时走 legacy 路由：插件自己声明 `routes`，宿主按 `meta.models` 匹配，任务形态由插件自己的钩子决定。

## 4. 计费：用量的来源

宿主在收包时测量上传媒体的时长（能力 `media-duration@1`），把 `durationSeconds` 注入文件引用。插件**不要**自己决定时长口径：

- 宿主没给时长 → 插件必须让请求失败（0 秒预扣等于白送这次转写）。
- 结算期由上游回传的真实时长覆盖提交期的估算值，差额在结算阶段补收或退回。

配置表达式（后台「系统设置」或 `billing_setting.plugin_billing_expr`）：

```
plugin_billing_expr["<插件 key>::<模型名>"] = tier("base", u("duration") * <每秒美元单价>)
```

> **计费相关改动必须先读 `.agents/rules/billing.md` 全文**（`AGENTS.md` 强制读门禁），并读 `pkg/billingexpr/expr.md`。

## 5. 提交与结算的落点

- 预扣：提交期按宿主测量的时长预扣，表达式 `u("duration")` 读取。
- 结算：上游回传真实时长后覆盖，重算差额补收或退回（`RecalculateTaskQuota`）。
- 落库：任务落 `tasks` 表；消费日志带 `billing_mode=tiered_expr`、`matched_tier`、`usage_facts`。
- 轮询：宿主后台轮询上游并推进任务状态，客户端按 `GET` 端点查询。

**结算事实超上限时的处理**：宿主拥有时长上限（`relaycommon.MaxTaskDurationSeconds`）。插件声明了 `media-duration@1` 能力时，提交期测得的是**实测值**，上游回传的是同一量的更好读数，超上限**钳制**到上限；没有该能力时，提交期数字是**请求量**（如视频请求的秒数），上游回传远大于它不可信，**整组丢弃**、保留预扣值。
