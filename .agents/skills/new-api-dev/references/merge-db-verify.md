# 三数据库真实升级验证剧本

项目 AGENTS.md 的硬要求：schema/迁移变更必须在真实 SQLite + MySQL（≥5.7.8）+ PostgreSQL
（≥9.6）上验证升级路径。本剧本用一次性容器完成，2026-12-07 实测全绿，全程约 40 分钟
（大头是镜像构建一次 ~8 分钟，三库并行复用）。

## 物料盘点（动手前核对，缺啥先补）

- 旧版本应用镜像（= 生产在跑版本，如 `new-api:1016`）——升级路径的「旧侧」
- 合并后代码构建的新镜像（`docker build -t new-api:merge-verify --build-arg GOPROXY=https://goproxy.cn,direct .`）
- `postgres:15`、`mysql:8.0`、`mysql:5.7` 镜像（本机已有，无需拉取）

## 容器矩阵

数据库容器只发布到回环端口；应用容器经 `host.docker.internal` 回连（Docker Desktop
无自定义网络依赖，见 repo-env-quirks.md）：

| 容器 | 镜像 | 宿主端口 | 启动参数要点 |
|---|---|---|---|
| mig-verify-pg15 | postgres:15 | 33101 | `-e POSTGRES_USER/PASSWORD/DB` |
| mig-verify-mysql8 | mysql:8.0 | 33102 | `-e MYSQL_ROOT_PASSWORD -e MYSQL_DATABASE=newapi` |
| mig-verify-mysql57 | mysql:5.7 | 33103 | 同上 **+ `--character-set-server=utf8mb4 --collation-server=utf8mb4_unicode_ci`** |
| mig-old-X / mig-new-X | 旧/新应用镜像 | 33111/33112/33113 → 容器 3000 | `-p 127.0.0.1:<应用端口>:3000 -e SQL_DSN=... `（每库一个应用端口） |

MySQL 5.7 不加 charset 参数 = 默认 latin1，应用（新旧版本都）启动即 panic
「schema charset not Chinese-capable」——这不是合并问题，但会中断验证（实测踩过）。

DSN（应用容器视角）：
- PG：`postgres://verifier:verify_pass@host.docker.internal:33101/newapi`
- MySQL：`root:verify_pass@tcp(host.docker.internal:3310X)/newapi`

## 每库四阶段

1. **旧镜像建库**（= 生产 schema 现状）：`docker run -d --name mig-old-X -e SQL_DSN=... new-api:1016`，
   等 `curl http://127.0.0.1:<应用端口>/api/status` 返回 200；记录升级前 `system_tasks` 索引清单（PG：`SELECT indexname FROM pg_indexes WHERE tablename='system_tasks'`；MySQL：`SELECT DISTINCT index_name FROM information_schema.statistics WHERE table_name='system_tasks'`）；seed 一行 `SensitiveWords` option（让敏感词数据迁移有事可做）；停容器。
2. **新镜像升级启动**：同名端口起新镜像，等 200；断言：
   - PG：`pg_indexes` 里 `idx_system_tasks_type_id` 存在且 `indexdef` 为 `(type, id)`；
     旧单列 `idx_system_tasks_type` 残留（GORM 不删旧索引，符合预测）。
   - MySQL：`information_schema.statistics` 中该索引 `seq 1=type, 2=id`。
   - 敏感词 retired 键（`SensitiveWords`/`CheckSensitiveEnabled` 等 5 键）计数 = 0，
     且 `request_plugin_setting.instances` option 行存在。
3. **二次启动幂等**：`docker restart` → 等 200 → 复合索引 count = 1（不重复创建）→
   `docker logs --since 2m` 无 panic/fatal/migration failure。
4. **交付 SQL 语法验证**：在验证容器上执行交付的「可选清理旧索引」语句
   （PG `DROP INDEX`、MySQL `ALTER TABLE ... DROP INDEX`），确认脚本本身可执行。

SQLite 路径：model 测试套件（glebarez 真实引擎）已覆盖 AutoMigrate 全套；
文件库由新镜像无 DSN 启动创建 `one-api.db` 冒烟即可。

## 断言表模板（填满 = 完成）

| 断言 | PG15 | MySQL8 | MySQL5.7 |
|---|---|---|---|
| 复合索引 (type,id) 创建 | | | |
| 旧单列索引残留符合预测 | | | |
| 敏感词 retired 键清零 | | | |
| 二次启动索引不重复 | | | |
| 无 panic/fatal | | | |

## 迁移脚本交付口径

交付物 = 交付说明中的三方言 SQL（DDL + 预检/回滚参考），供生产**低峰预执行或审计**；
仓库侧的迁移主体是 `model/main.go` 的 migrateDB（AutoMigrate + 幂等 Go helper，启动自动执行），
两者结论必须一致（SQL 做的事 = AutoMigrate 会做的事 + 可选清理）。

## 收尾

`docker rm -f mig-*` 清容器；临时脚本/数据目录删除；断言表写进交付说明。
**不动 loc/test/生产任何真实库**——本剧本全部用一次性容器，零共享状态。
