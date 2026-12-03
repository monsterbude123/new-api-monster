# 改宿主时的红线

> 本文是 `task-plugin-dev` 的知识附件：动宿主代码（`relay/`、`pkg/jsplugin/`、`middleware/`）时必须遵守的判定规则。
> 流程见 [../SKILL.md](../SKILL.md)。

## 1. 判定必须落在正确的层

**本 skill 最重要的一条工程教训。**

> 判断「这个请求对不对」，必须放在**能区分各种错误的那个层**，不能放在你以为的那层。

踩过的实例：某次把「模型不属于该插件」的判定加在了**插件适配器内部**（按 `meta.models` 判定）。但实际故障是：客户端填了另一个 provider 的模型名，能力表把它分到了那条渠道，而该渠道的类型在平台解析里对应**另一个插件**（`ChannelTypeOpenAI` → `sora`），于是请求由 Sora 插件的适配器处理——那个判定根本没执行。

**自查三问**：

1. 这个判定在**所有**相关路径上都会被执行吗？（适配器层的判定，在请求被别的插件接管时就不执行）
2. 判定的**基准**是谁的集合？模型名有三套（见 [mental-model.md](mental-model.md) §1），判错集合就会误伤。
3. 误伤谁？任何"只对某类端点成立"的判定，若加在更宽的路径上，会打断**有兜底**的端点。

## 2. 端点专属的判定要用端点专属的判据

`openai_audio` 无非插件兜底，所以宿主在提交链路对它做判定；其它端点有兜底，判定会打断正常流量。判据用**协议能力**，不用**模型名**：

```go
// relay/channel/adapter.go
type OpenAIAudioTaskProvider interface {
    ProvidesOpenAIAudioTask() bool
}

// relay/relay_task.go（提交链路）
if info.RelayMode == relayconstant.RelayModeAudioTaskSubmit {
    provider, ok := adaptor.(channel.OpenAIAudioTaskProvider)
    if !ok || !provider.ProvidesOpenAIAudioTask() {
        // 503 model_not_found，点名模型
    }
}
```

## 3. 插件模型名相关的其它约定

- 宿主折叠模型名只做 ASCII A–Z → a–z，**不剥离分隔符**（`pkg/jsplugin/model_fold.go` 的 `asciiFold`）。判定模型名相等时用同样的折叠规则，别用会剥离字符的比较。
- `ResolveTaskModelAlias` 的别名表由**启用渠道的 `model_mapping`** 构建，且别名必须在该渠道的「模型」列里。
- 客户端提交的模型名若与插件声明名大小写不同，`CanonicalModel` 会归一；`meta.models` 之外的拼写不会被认领。

## 4. 渠道配置（运维侧）

| 字段 | 取值 |
|------|------|
| 类型 | `Task Plugin`(61) |
| 插件 | 后台按 `setting.task_plugin_key` 绑定，**必须是 `meta.key`** |
| 密钥 | 按 `meta.auth` 的分段要求填（见 §5） |
| 模型 | **客户端提交的名字**，即渠道暴露名 |
| 模型映射 | 暴露名 → 插件声明名 |
| 基础地址 | 留空则用 `meta.baseUrl` |

- 创建/编辑 type 61 渠道需要 `task_plugin.bind` 权限（`authz.TaskPluginBind`）。
- 插件系统总开关 `TaskPluginEnabled` 关闭时提交返回 `task_plugin_system_disabled`。
- 渠道的 `setting` 是 **JSON 字符串**（`{"task_plugin_key":"..."}`），不是 JSON 对象。

## 5. 密钥分段：后台只有一个输入框

`meta.auth: "api_key"` 且插件需要多段凭据时，后台的「密钥」仍是**一个字段**，约定用竖线 `|` 连接。插件侧 `credentialsFrom()` 负责切分并**校验段数与非空**，段数不对直接抛错。

- **段序由插件定义，必须写进插件头部的注释与运维文档**。
- 段序写反**不会在保存渠道时报错**，要等到提交任务、上游拒绝才暴露。插件侧要把"段数不对"与"段序不对"这两类失败分别给出可读的 message。
- 命名陷阱：上游配置文件的字段名未必与段序一致。**文档必须给出「配置字段名 → 第几段」的对照表。**

## 6. `model_not_found` 的两种 message

`503` + `code=model_not_found` 有两种成因，处置完全不同：

| message | 成因 | 处置 |
|---------|------|------|
| `No available channel for model X under group Y` | 网关完全没找到承载 `X` 的渠道 | 建渠道 / 启用渠道 / 调整分组 |
| `...: the model is claimed by a task plugin, which has no enabled channel serving it` | 模型名**是对的**（已被插件认领），但插件没有可用渠道 | 核对渠道状态、渠道分组、渠道「模型」列与提交值逐字一致 |

第二种常见于「模型名对了但服务端没配完」。文案见 `i18n.MsgDistributorNoAvailableChannelTaskPlugin`，由 `middleware/distributor.go` 的 `noAvailableChannelMessage` 依据上下文里是否有 pinned plugin 区分。**改客户端代码对这两种都无用。**
