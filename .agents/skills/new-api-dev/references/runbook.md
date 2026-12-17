# new-api-dev Runbook — 本地开发 + TDD 调试 + 验证

> 本文件是 `new-api-dev` skill 的子文档。**先 invoke 主 skill**，遇到本地环境/调试步骤再读本文件。
>
> **核心方法论**：严格 TDD（RED → GREEN → REFACTOR）+ Smoke。详见主 SKILL.md §2。

## §1 最短开发路径（5 分钟启动）

> 所有命令都在**仓库根**执行，路径用相对路径；不要 `cd` 到某个机器的绝对路径。

### 1.1 启动 dev 栈

```bash
make dev            # = dev-api + dev-web，两步都在前台顺序执行
```

拆开看这两步各自做什么（`makefile:26-40`）：

| 目标 | 做什么 | 在哪跑 |
| --- | --- | --- |
| `make dev-api` | `docker compose -f docker-compose.dev.yml up -d`，只起 new-api / redis / postgres，**compose 里没有 web 服务** | 后台（`-d`） |
| `make dev-web` | `bun install` + `bun run dev -- --host 0.0.0.0 --port 5173`，**前台阻塞**，占住当前终端 | 宿主机 |

因为 `make dev` 的第二半会在前台阻塞，它是"一个跑后端的终端 + 一个跑前端的终端"的串联写法；想两个终端分开开就分别跑 `make dev-api` 和 `make dev-web`。`up -d` 是后台启动，**看不到后端日志**——要看日志用 `docker compose -f docker-compose.dev.yml logs -f new-api`。

后端监听 **3000**。**替代**：本地进程 `go run main.go`（需自行配 SQLite / env）。

### 1.2 前端 dev server 与端口

端口取决于你怎么起：

- `make dev-web` → **5173**（`DEV_WEB_PORT ?= 5173`，通过 `--port` 显式传入）
- 直接 `cd web && bun run dev` → **Rsbuild 默认 3000**，且与后端 3000 冲突时会自动递增

dev server 不重新 embed 后端，**改完前端要走 §1.4**。已跑 `make dev` 时不要再单独起 dev server，否则第二个实例会撞端口。

### 1.3 账户

- `root` / `root12345`（本地 smoke 用）
- 本地 root 用户由安装向导创建；状态错乱时 `make reset-setup` 重置后重建
- **生产禁止使用**

### 1.4 改完前端重建 embed

```bash
make build-web
# 然后重启后端进程：
#   docker 栈   → docker compose -f docker-compose.dev.yml restart new-api（或 make dev-api-rebuild 重建镜像）
#   本地进程    → 重跑 go run main.go
```

⚠️ **改 web/ 下任何文件后必须跑这一步**——否则浏览器拿到 embed 的旧 bundle，UI 不生效（最常见踩坑 #1）。

### 1.5 验证 smoke

```bash
make test            # root + relaykit 双模块全量单测
go test ./<pkg>/... -run TestX   # 针对性验证
```

端到端 smoke：起 dev 栈后 curl 打 `/api/status` 等公开接口 + 登录 root 打受保护接口（见 §4 骨架）。

## §2 TDD 驱动的 Bug 排查流程（**升级版**）

> **核心铁律**：**先写一个失败的回归测试，再修 bug**。这是 TDD 在 bug fix 上的应用，叫 **regression-driven debugging**。

按 `diagnosing-bugs` skill 的 6 阶段门禁 + TDD 红绿循环：

```
Step 1 — 复现：拿到具体的复现步骤、错误日志、HTTP 状态码
Step 2 — 假设：列 3-5 个可能根因，按可能性排序
Step 3 — 验证：用代码分析工具 / 日志 / debug 排除假设
Step 4 — 写 RED 回归测试 + 最小修复：
   [R-1] 写一个测试，明确**复现 bug 的输入 → 期望正确输出**
         # 例：bug = "某 adaptor 对合法输入返回空"
         func TestMyAdaptor_ReturnsBodyForValidInput(t *testing.T) {
             got := myAdaptorConvert(validRequest)   // 换成真实函数名
             assert.NotEmpty(t, got)
         }
   [R-2] 跑测试 → **确认它失败**（必须红灯）
         go test -run TestMyAdaptor_ReturnsBody ./<pkg>/... -v
         # 期望 FAIL（断言失败，不是编译错 / import 错）
   [R-3] 最小修复（不重构、不优化、不顺手改其他东西）
   [R-4] 跑测试 → **确认变绿**
         go test -run TestMyAdaptor_ReturnsBody ./<pkg>/... -v
         # PASS
   [R-5] 跑包内全部测试，确认没回归
         go test ./<pkg>/...
   [R-6] 报告里说明 bug + 红灯输出 + 修复 diff
```

### 2.1 Bug fix 反模式

| 反模式 | 后果 | 正确做法 |
|---|---|---|
| 凭感觉改代码再补测试 | "补"的测试只验证你写的代码，可能不是用户期望 | **先写测试看到红灯**，证明 bug 复现 |
| 修 bug 时顺手重构 | 难以定位"哪一行修了 bug"，diff review 困难 | **只改必要的代码**，REFACTOR 留到下个循环 |
| 修 bug 不写测试 | 下次回归不知道 | RED 回归测试是修复的**凭证** |
| 写一个测试覆盖整个 bug 区域 | 测试粒度太粗，定位不了具体修复点 | **每个失败路径一个测试** |

### 2.2 常见 bug 路径

| 症状 | 可能根因 | 排查方法 |
|---|---|---|
| 前端改了 UI 不生效 | embed 旧 bundle | 跑 `make build-web` + 重启后端进程 |
| 后端 go build 失败 | 改 relaykit 后未单独编译 | `cd relaykit && GOWORK=off go build ./...` |
| i18n 切某语言看到 key 字符串 | 漏翻译 | 走 `i18n-translate` skill 的核对流程，看哪个 locale 缺 |
| GORM AutoMigrate 失败 | 跨方言字段类型不匹配 | 看日志中的方言差异，加 fallback |
| 接口返回空但应该有数据 | controller 没读 + 没传 | 看 controller handler 代码 |
| 跨页 reload 丢登录态 | cookie SameSite 配置 | 看 `common/session_cookie.go` |
| embed bundle 突然变大 | 引入了大依赖 | `bun run build` 后看产物 |
| **计费扣成负数** | 裸 cast 或 missing clamp | 跑 `references/data-and-billing.md` §3.1 的 7 项 invariant RED 测试，看哪项 FAIL |
| **mock 测试总是绿** | 测试没断言关键 invariant | review 测试代码，确认 RED 步骤存在 |

## §3 embed 重建的循环（最常踩坑）

```
改 web/src/**/*
     ↓
make build-web（bun run build → 写入 web/dist/）
     ↓
[必须] 重启后端进程（docker: docker compose restart new-api；本地: 重跑 go run main.go）
     ↓
后端重新编译，embed web/dist 到二进制
     ↓
浏览器 Ctrl+Shift+R 强制刷新（避免缓存旧 dist）
```

**关键**：
- 不重建后端 → embed 旧 bundle → UI 不变
- 不强制刷新 → 浏览器缓存旧 dist → UI 不变

如果忘了这两步，看起来代码改了但无变化，**90% 是这两个原因**。

## §4 后端 smoke 骨架（无 python 脚本，直接用 curl）

仓库已移除旧的 `verify_*.py` 脚本。后端 smoke 用 curl + make test：

```bash
# 起 dev 栈后：
curl -s http://127.0.0.1:3000/api/status          # 公开接口

# 登录 root 拿 access_token（路径按当前 API 为准，见 router/ 注册）
TOKEN=$(curl -s -X POST http://127.0.0.1:3000/api/user/login \
  -H "Content-Type: application/json" \
  -d '{"username":"root","password":"root12345"}' | python -c "import sys,json;print(json.load(sys.stdin)['data']['access_token'])")

# 带鉴权打受保护接口（已注册的 GET：/api/data/ 、/api/data/self 、/api/data/users 、/api/data/flow）
curl -s -H "Authorization: Bearer $TOKEN" "http://127.0.0.1:3000/api/data/self"
```

**结构化验证优先写成 Go 测试**（`make test` 覆盖），临时冒烟用 curl 即可——不要安装 requests / httpx 等依赖，只允许标准库。

## §5 代码分析工具调试技巧

- `codegraph explore "<符号或问题>" --max-files 8` 拿逐字源码 + 调用链 + blast radius（主力，等价 MCP `codegraph_explore`）
- `codegraph callers <符号>` / `codegraph callees <符号>` 单点追上下游
- `codegraph impact <符号>` 评估修改影响面
- `codegraph affected <文件...>` 或 `git diff --name-only | codegraph affected --stdin` 提交前看受影响的测试
- `codegraph status` 索引缺失 / 过期时先确认，再由主代理 `codegraph sync`

工具无关铁律见 `.agents/skills/codegraph/SKILL.md`（`AGENTS.md` Core Rule 7 的细则），命令全表见其 `references/cli.md`。

## §6 提交前 checklist

**清单本体在 `.agents/skills/new-api-dev/SKILL.md` §7.1（TDD 完整性）与 §7.2（构建 + 集成），本文件不复制**——两份副本已经漂移过一次（旧副本缺 `bun run test` 与 `bun run build`）。这里只补一条 SKILL.md 里没有的：

```
[ ] 改动文件用 git diff 人工 review 一遍
```

## 面板数据真实性对账（并发/队列面板）

面板行是否"假数据"，三方对账一次定论：
1. **Redis 租约**：`conc:<scope>` ZSET 按 score(到期 ms) 分活/过期——`ZCount key nowMs +inf` 为真在途，
   `ZCard−live` 为泄漏（acquire 懒回收前的僵尸）。
2. **DB 令牌/渠道名**：面板行主体应与 tokens.name / channels.name 对上（feed 已存 tokenName/channelName）。
3. **上游连接**：宿主 `ss -tn state established | grep <上游端口>`——处理中但无 ESTABLISHED = 上游已断、
   网关还在等（客户端断开不熔断上游流，STREAMING_TIMEOUT 内一直挂着，这是当前已知行为）。

## §N 面板/前端改动的交付验证协议（2026-12-17 并发页多轮返工教训）

单测绿 + 部署成功 ≠ 交付。面板改动必须完成「真启动 + 亲眼看 + 截图」三步才算用户层交付：

1. **真启动**：本地或 devcontainer 起一个真实网关实例（SQLite 全新卷即可，root 走首次向导自设
   ——**本地私有实例凭据自管，不涉及共享凭据**）。注意网关薄镜像无 ENTRYPOINT 时需显式
   `/new-api --log-dir /app/logs`（缺日志卷+参数会**静默 exit 0 零日志**，pitfall #23 同源）。
2. **造真流量**：管理 API 建渠道（base_url 指向慢上游桩）+ 令牌；慢桩用 node http 挂 25s 再回首包
   （进程须脱离 shell 存活：容器化或独立启动，Git Bash 作业随 shell 重置死亡）。
3. **亲眼看**：浏览器 MCP 打开目标页，覆盖默认视图/切换视图/空态三态截图。

### 共享凭据/配置修改协议（ai_admin 密码事故教训）

- 修改任何**多人共享**环境的凭据/配置，动手前必须向用户报备取得同意；改前备份原值。
- 还原后必须实测验证（如 curl login）并等待缓存同步窗口（SYNC_FREQUENCY，默认 60s）——
  还原后立刻让用户重试仍会失败（用户缓存），要先自证再交回。

### 面板数据真实性对账

见上节「面板数据真实性对账」——三方对账（Redis 活租约 × DB 令牌名 × 上游 ESTABLISHED）能一次
分辨"假数据"与"真滞留"。时区怀疑一律先跑 容器 date vs 宿主 date（本栈 TZ=Asia/Shanghai 双侧对齐）。
