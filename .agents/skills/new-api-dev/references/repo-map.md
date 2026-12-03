# 仓库结构地图（repo map）

> 本文是 `new-api-dev` 的知识附件：改动前先在这里定位要碰哪一层。
> 流程见 [../SKILL.md](../SKILL.md)。

```
new-api-monster/
├── main.go                   # 后端入口（含 //go:embed web/dist）
├── router/                   # Gin 路由
├── controller/               # HTTP handlers
├── service/                  # 业务逻辑（含计费）
├── model/                    # GORM 模型 + 查询（含 quota_data 等看板数据源）
├── relay/                    # AI 上游适配（40+ provider）
│   └── channel/<provider>/   # 单个 provider 适配
├── relaykit/                 # 独立 module，⚠️ 不能 import 根 new-api 任何包
├── middleware/               # 鉴权 / 限流 / CORS / 审计
├── setting/                  # 配置（ratio/model/operation/system/performance）
├── common/                   # JSON / Redis / quota_math / SQLite path / env
├── dto/                       # 请求/响应结构
├── constant/                 # API type / channel type / context key
├── types/                     # relay format / file source / error type
├── i18n/                      # 后端 go-i18n（en/zh）
├── oauth/                     # GitHub / Discord / OIDC 等
├── pkg/                       # cachex / billingexpr / ionet
├── web/                       # 前端
│   ├── web/AGENTS.md          # 前端专项规范
│   └── src/
│       ├── i18n/locales/      # 7 语言：en/zh/zh-TW/fr/ru/ja/vi
│       ├── features/          # dashboard / channels / users / ...
│       ├── components/ui/     # Base UI 组件 + 项目包装（Combobox / Select / Dialog）
│       ├── lib/                # api / utils / time / format
│       └── stores/             # Zustand（auth-store 等）
├── scripts/                  # 启动 / 重建 / 验证 / 测试 env 加载器
└── .agents/
    ├── rules/                # code-analysis-rule / loc-rule / loc-skills-pick
    ├── skills/<skill-name>/  # 项目内部 skill（本目录 / codegraph 等）
```

## 模块边界（改之前先确认）

| 边界 | 规则 |
| --- | --- |
| `relaykit/` | 独立 Go module，**不得** import 根 new-api 的任何包；改完必须 `cd relaykit && GOWORK=off go build ./...` |
| `tokenkit/` | 独立 Go module，**不得**依赖 `relaykit/` 或根模块 |
| 根模块 | JSON 走 `common.Marshal` / `common.Unmarshal`；业务代码不直接 `encoding/json` |
| 计费 | 改动前必读 [.agents/rules/billing.md](../../rules/billing.md)（读全，不许 grep） |
| 前端 | 规范看 `web/AGENTS.md`；组件先在 `web/src/components/` 找现成的 |

## 常用入口

| 入口 | 路径 |
| --- | --- |
| 本地开发 / 构建 / 测试 | 仓库根 `makefile`（`make dev` / `make build-web` / `make test`） |
| 代码分析工具 | `.agents/skills/codegraph/SKILL.md` |
| 子代理派发契约 | `.agents/templates/dispatch-gate.yaml` |
