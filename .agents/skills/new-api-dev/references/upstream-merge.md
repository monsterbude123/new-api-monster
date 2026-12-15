# upstream main 合并进工作分支（fork 同步全流程）

> 通用冲突语义方法论归全局 `git-conflict-craft`（合并前必加载，hook 强制）；
> 本文补 fork 特有：schema 变更识别、冲突模式分类批量解法、locale 重建口径、
> 本机环境怪癖（[repo-env-quirks.md](repo-env-quirks.md)）、三数据库真实验证。
> 来源：2026-12-07 合并 origin-main（40 冲突）实测蒸馏。

## 主轴（六阶段）

1. **同步** —— fetch upstream（本机直连被重置：`git -c http.proxy=socks5://127.0.0.1:10808 fetch upstream main`）→ `git branch origin-main upstream/main`。完成判据：origin-main 指向 upstream 最新 commit。
2. **预演** —— `git merge-tree --write-tree --name-only HEAD origin-main` 拿冲突清单；`comm -12` 求双方都改过的风险区。完成判据：冲突数与风险文件数两个数字到手。
3. **schema 变更识别（生产在跑，必须先出迁移脚本再合并）** —— 以 `model/main.go` 的 AutoMigrate 清单为权威边界，对清单内**每个 struct 做整体 diff**（禁只 grep `gorm:` 行——无标签导出字段同样建列），扫 raw SQL 与绕过 migrateDB 的 AutoMigrate 调用点。完成判据：新表/新列/索引/数据迁移四类结论各有一条证据。
4. **模式化解算** —— 先给全部冲突分类（六模式见 [merge-conflict-patterns.md](merge-conflict-patterns.md)），同模式批量处理；fork 特有契约（读不回写、饱和豁免、限流降级）不可让渡。完成判据：`grep -c '<<<<<<<'` 全仓为 0，且 `git status --porcelain` 无 Unmerged 路径（UU/UD 等）。
5. **检查** —— `go build/vet ./...` + 三独立模块 `GOWORK=off go build` + 受影响包测试 + web `tsgo -b`/vitest/build + 失真引用扫描（扫描仍指向已搬迁旧路径的引用；历史叙述文档允许保留，活文档归零）。测试失败先甄别环境假失败（worktree 对照法）。完成判据：全绿或假失败有对照证据。
6. **三数据库真实验证** —— 一次性容器矩阵（[merge-db-verify.md](merge-db-verify.md)）：旧版本镜像建库 → 新镜像升级 → 断言索引 → 双启动幂等。完成判据：PG/MySQL8/MySQL5.7 三列断言表填满。

## 铁律（每条带 2026-12-07 实战反例）

- **MUST locale 等自动合并数据文件出问题时，用 `git merge-file -p ours base theirs` 从三个 git 对象确定性重建**，禁止用落盘的中间 dump 文件当恢复源。反例：restore 脚本读过期 dump（MSYS /tmp 与 node 路径错位），把 fork 未改过的 key 恢复成 fork 旧值，7 个 locale 多轮返工。口径 → [merge-locale-rebuild.md](merge-locale-rebuild.md)。
- **MUST locale 分歧判定基准 = merge-base**：fork 值 ≡ base 值 ⇒ fork 没动过，upstream 改动胜；fork 值 ≠ base 值 ⇒ fork 刻意改过，fork 胜。拿 fork 直接比 upstream 会把「upstream 改进而 fork 没动」的 key 错误回滚（同日反例：缓存术语 key 被回滚成 fork 旧值）。
- **NEVER 按行号区间删除「已验证存在」的内容后不做符号归零核对**——验证时的行号在删除区间内时照样会被删掉。反例：routing.go 验证 `ProtocolOpenAIAudio` 在 102/115/118 行后执行 `sed 18,230d`，连带删掉协议注册，编译期才暴露。规则：任何 >20 行的删除，删后立即 `git grep` 被删区域内的关键符号清单，数量必须等于预期保留值。
- **MUST schema 识别以 AutoMigrate 清单为权威边界**并逐 struct 整体 diff；`gorm:` 行级 grep 会漏掉无标签导出字段（同样建列）。
- **MUST 批量探针禁多子进程循环**：探针按 AutoMigrate 清单数 × 变更文件数逐个 `git show`（上次实测 36×26 ≈ 2000 子进程，120s 超时；计数以当次清单为准）；改为每侧一次性 dump 到临时文件再本地 diff。
- **MUST 本机怪癖先查 [repo-env-quirks.md](repo-env-quirks.md) 再动手**（git -C 路径风格、MSYS/node 路径错位、grep=ugrep、Docker Desktop 网络）——同日会话这些摩擦重复踩了 5+ 次。

## 效率要点（实测复盘的结论）

- 低效源排序：locale 多轮实验 >> 同模式冲突逐个处理 > 本机摩擦重复踩坑 > 慢探针循环 > 过删返工。
- 对应解法：locale 走确定性重建一次成型；冲突先分类后批量；动手前查环境怪癖表；探针用 dump 法。
- 每个冲突文件解完先 `gofmt -l` 再 `git add`，把括号/格式错误当场清零。

## 中止与退出

合并中发现不可解冲突（两侧契约根本互斥且无法判断取舍）时：列出冲突清单升级用户裁决，
不许静默硬解；需中止时 `git merge --abort` 保留现场重评（仅在无未暂存自有改动时安全）。
退出条件：冲突清零 + 检查全绿（或假失败有对照证据）+ 三库矩阵断言表填满 +
迁移脚本结论与实测一致 + merge commit 落盘。
