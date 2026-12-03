# 故障排查（troubleshooting）

> 本文是 `special-version-deployment` 的知识附件：定制与部署环节的常见故障。
> 主流程与命令见 [../SKILL.md](../SKILL.md)。

| 现象 | 原因 | 处理 |
| --- | --- | --- |
| `anchor-missing` | 上游改了常量位置，profile 变换器的锚点失效 | 按报错里的文件行号更新 `apply-branding.mjs` 的 `edits` 列表 |
| `tokens not present in upstream stylesheet` | profile 里写了上游没有的 token | 删掉该 token，或加 `--best-effort` 跳过 |
| logo 下载失败 | 网络不通 / URL 失效 | 先在浏览器打开确认 URL；离线环境用 `--offline` + 手动放好 `web/public/<file>` |
| `go build` 报 `web/dist` 缺失 | 前端没构建 | 先跑 `cd web && bun install && bun run build` |
| 镜像里 logo 是旧的 | 浏览器缓存了 favicon | 后端 `Logo` 选项被管理员改过，改回 `/logo.jpg` |
| SSH `Authentication failed` | `.agents/.env` 的 host/凭据与目标机不一致 | 密钥优先；确认 `SSH_KEY_PATH` 指向**本机**真实私钥路径 |
| compose 报 `SESSION_SECRET must be set` | 远端目录缺 `.env` 或变量名为空 | 检查远端 `cat .env`，别把值贴回对话 |
| 容器起来但 502 | 端口冲突 / 应用仍在迁移数据库 | `ss -lnt` 查端口占用；`docker compose logs` 看迁移日志 |
| 换名/logo 后所有用户被登出 | 重渲染 `.env` 时没带 `--keep-secret`，`SESSION_SECRET` 被换 | 用 `--keep-secret` 重跑 `render-deploy-env.mjs` |
