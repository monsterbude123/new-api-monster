# Profile 字段全表（profile schema）

> 本文是 `special-version-deployment` 的知识附件：一份 profile 的全部字段与语义。
> 流程与命令见 [../SKILL.md](../SKILL.md)。

**新增一个部署版本 = 复制一份 profile 改内容，不改代码。** 产品名、logo、主题色、部署位置全部在 profile 里。

复制 `profiles/special-version-deployment-example.json` 改四块：

```jsonc
{
  "id": "xxx-school",                    // 决定默认分支名 / worktree 名 / 镜像名前缀
  "displayName": "XXX学院大模型服务平台（TokenHub）",
  "product": {
    "name": "XXX学院大模型服务平台（TokenHub）",  // 产品名（前后端展示名、文档标题）
    "description": "……",                 // 首页 meta description
    "logo": {
      "sourceUrl": "https://…/logo.jpg",  // 直接可访问的 logo 图片
      "fileName": "logo.jpg",             // 落到 web/public/ 的文件名
      "publicPath": "/logo.jpg"           // 前端 / 后端默认 logo
    }
  },
  "deployment": {                         // 可选：这一版部署在哪、叫什么、哪个端口
    "imageName": "new-api-xxx-school",
    "remoteDir": "/opt/xxx-ai-gateway",
    "project": "xxx-ai-gateway",
    "containerName": "xxx-ai-gateway",
    "hostPort": 3100,
    "timezone": "Asia/Shanghai"
  },
  "currency": {                           // 可选：金额展示口径（符号 / 币种 / 汇率）
    "displayType": "CNY",                // USD | CNY | TOKENS | CUSTOM
    "symbol": "￥",                       // 本土化符号（中文习惯用全角￥）
    "usdExchangeRate": 7.3               // 1 USD = X CNY
  },
  "theme": {
    "light": { "--primary": "oklch(...)" },   // 浅色模式 token 覆盖
    "dark":  { "--primary": "oklch(...)" }    // 深色模式 token 覆盖
  }
}
```

## currency 块做了什么

金额展示默认是 USD（`$`）。给 profile 加 `currency` 块后，定制脚本会同时改**后端默认值**和**前端默认值**：

| 位置 | 改动 |
| --- | --- |
| `setting/operation_setting/general_setting.go` | `QuotaDisplayType` 默认值、CNY 符号、自定义符号 |
| `setting/operation_setting/payment_setting_old.go` | `USDExchangeRate` 默认值 |
| `web/src/stores/system-config-store.ts` | `DEFAULT_CURRENCY_CONFIG` 的展示类型 / 汇率 / 符号 |
| `web/src/lib/currency.ts` | Intl 输出的窄符号 `¥`(U+00A5) 归一化为全角 `￥`(U+FFE5) |

要点：

- **改的是默认值，不是运行时配置**：管理员在「系统设置 → 通用设置 → 额度显示类型」里改的话，以管理员为准。所以这套定制适合"新装的空库"；已经有数据的库需要在管理后台改一次。
- 后端 `/api/status` 下发 `quota_display_type` / `usd_exchange_rate`，前端优先用后端值，前端默认值只是加载期的兜底——两边都改才不会闪。
- `displayType` 用 `CUSTOM` 时，`symbol` 就是显示的符号、`usdExchangeRate` 就是该符号对美元的汇率。

## 只改名字或 logo 时（同一个部署版本）

```bash
# 1) 改 profile 里的 product.name / product.logo
# 2) 重新定制（worktree 会被重置到开发版本再走一遍）
bash .agents/skills/special-version-deployment/scripts/new-deployment.sh \
  --base <开发分支> --profile <profile.json> --force
# 3) 重新出镜像并推同一台目标机（目录、端口、容器名都不变 → 原地升级）
```

`deployment` 块里的字段会经 `scripts/render-deploy-env.mjs` 渲染成 compose 的 `.env`：

```bash
node .agents/skills/special-version-deployment/scripts/render-deploy-env.mjs \
  --profile <profile.json> --out <部署目录>/.env [--keep-secret]
```

`--keep-secret` 会沿用目标文件里已有的 `SESSION_SECRET`——**只换名字/logo 时务必带上**，否则所有用户会话会被登出。
