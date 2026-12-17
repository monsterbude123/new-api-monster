# 本机环境怪癖（Windows + Git Bash + Docker Desktop）

2026-12-07 合并会话实测；动手前先对照，能省掉整轮试错。

## git 与路径

- `git -C /d/workplace/...` 报 "cannot change to directory"：git.exe 不认 MSYS 风格路径。
  用 Windows 风格 `git -C "<盘符>:/workplace/<仓库>/..."`，或干脆在仓库 cwd 内执行、不用 -C。
- 在 shell 里 `cd /tmp/xxx` 后再跑 git 命令 = "not a git repository"：临时目录不在仓内。
  临时产物放 `$TEMP` 或仓内未跟踪目录，git 命令保持仓库 cwd，用 `git -C` 不如不挪窝。
- `git show BASE:file` 中 BASE 若是字符串变量名（未展开）会静默失败返回空——dump 前先
  `echo` 确认引用的是 commit hash。

## MSYS / node / python 路径错位

- bash 的 `$HOME` 在部分调用里解析成 `D:\c\Users\...`（错误）：node/python 一律用显式
  `「盘符:/...」Windows 风格绝对路径，不用 `$HOME`。
- bash 写文件到 `/tmp`，node 读 `path` 时 `/tmp` 被解析成 `D:\tmp`——两边看到的不是同一
  个文件。**跨 bash/node 传递数据文件时，路径用 `cygpath -m` 换算后作为参数传入**；更稳的
  做法是不传文件：让 node 直接 `execSync('git show ...')` 从 git 对象读（这也是 locale
  重建铁律的由来，见 locale-rebuild.md）。
- `python` 不存在，`py` launcher 存在（Python 3.9，同样只认 Windows 风格路径）。
- node 脚本放仓内未跟踪临时目录（如 `web/tmp-xxx/`）比放 /tmp 可靠，用完即删。

## grep 是 ugrep

- `grep -n "pattern"` 某些形态报 `invalid option -t TYPES`（如模式含 `-` 或以特定字符开头）。
  绕法：`grep -- "pattern"`、`grep -F -e "literal"`，或改用 `awk '/pattern/ {print NR": "$0}'`。

## Docker Desktop（本机自部署验证）

- 自定义网络 `docker network create` 返回 ID 但 `network ls` 里没有、`docker run --network`
  报 not found：不可靠。**弃用自定义网络**，数据库容器发布到 `127.0.0.1:<port>`，应用容器用
  `host.docker.internal:<port>` 访问（Docker Desktop 标准能力）。
- 容器名冲突：create 失败后留下的 "Created" 态容器会占名字，先 `docker rm -f <名>` 再重跑。
- `docker ps -a` 是判断本机服务存活的第一探针（必带 -a）；loc 部署包在
  部署工作区仓库根下的 `loc/`（ai-gateway = new-api 本地双节点，compose 头注释是
  端口/依赖真源）。
- MySQL 容器默认 latin1：应用启动即 panic「schema charset not Chinese-capable」。
  启动参数钉 `--character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci`。

## web 工具链

- `bun run typecheck` = `bun check -b`，本机 bun 1.4.2 无 `check` 子命令 → 用等价的
  `bunx tsgo -b`（tsconfig references 项目构建）。
- 合并后首次跑前端检查前先 `bun install`；install 中断会留下残缺包（如
  `@hookform/resolvers/zod` 子目录为空），报 "Cannot find module" 时先
  `rm -rf node_modules/<包> && bun install --force` 再怀疑代码。
- 后台跑 `go test` 超时被中断后任务可能被杀且无输出：宁可分包前台跑（relay/helper、
  service 各几分钟内）。

## 环境假失败甄别（worktree 对照法）

测试失败先判定是否合并引入，再动手修：
```bash
git worktree add <临时盘>/premerge-check HEAD   # 路径必须 Windows 风格
cd <临时盘>/premerge-check && go test -run '<失败用例>' ./<pkg>/
git worktree remove <临时盘>/premerge-check --force
```
同用例在合并前 HEAD 上同样失败 ⇒ 环境问题（如日志句柄锁导致的 TempDir 清理失败），
不改代码、如实记录。本仓已知环境假失败：middleware 的
`TestAccessAndPanicLogsFollowLogRotation`（Windows 文件锁）。

## node:sqlite 与 WAL 库（2026-12-17 实测）

- `node:sqlite` 读 WAL 模式 SQLite：只 docker cp 主文件（缺 -wal/-shm）会 prepare 报错。
  要么三件套一起拷，要么先 `docker stop` 让 WAL checkpoint 再拷。
- host bash 生成的 hash 用 `cut -c7-` + 重定向截尾会**砍掉最后 1 字符**（bcrypt 60→59 导致
  登录验证永远失败）。校验长度（`awk '{print length}'`）后再入库。
- `psql -c "DROP DATABASE ...; CREATE DATABASE ..."` 多语句整体在事务块里 → DROP 报错。
  分两条 `-c` 执行。

## Jenkins scriptText（190 运维探针）

- Groovy 里含 `$( )`、嵌套单引号的复杂命令会被双层展开打碎——用文件方式
  `--data-urlencode "script@<文件>"`，内容避免 `$` 与单引号嵌套；管道放
  `["bash","-c","..."].execute()` 里（文件方式已实测稳定）。
