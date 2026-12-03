# 远端部署（remote deploy）

> 本文是 `special-version-deployment` 的知识附件：镜像出好后推到目标机并拉起来的完整步骤。
> 主流程与命令见 [../SKILL.md](../SKILL.md)。

镜像出好后，把「镜像 + compose + .env」推到目标机并拉起来。
**目标机没有 PostgreSQL / Redis 时走单容器 SQLite 模式**（模板：`templates/docker-compose.school.yml`）。

> 目标机的 IP / 用户 / 端口与部署目录不写进本仓库：一律从仓库根 `.agents/.env` 读取（`SSH_HOST` / `SSH_USER` / `SSH_PORT` / `SSH_PASSWORD` / `SSH_KEY_PATH`），部署目录取 profile 的 `deployment.remoteDir`，对外端口取 `deployment.hostPort`。
> `.agents/.env` 已被 `.gitignore` 排除，密码只落在那里。变量清单见 [../.env.example](../.env.example)。

## 1. 目标机没有 Docker 时先装

```bash
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "SUDO:export DEBIAN_FRONTEND=noninteractive; apt-get update -qq && apt-get install -y -qq docker.io docker-compose-v2 && systemctl enable --now docker && usermod -aG docker \$USER && docker --version && docker compose version"
```

`SUDO:` 前缀表示用 `sudo -S` 跑，密码从 `.agents/.env` 经 stdin 送入，不落到命令行。
装完 `docker.io` + `docker-compose-v2`（Ubuntu 官方源）即可，**不必**加 Docker 官方源。
把用户加进 `docker` 组后可以免 sudo 跑 docker。

## 2. 准备 compose + .env

```bash
cp .agents/skills/special-version-deployment/templates/docker-compose.school.yml <部署目录>/
cp .agents/skills/special-version-deployment/templates/.env.school.example <部署目录>/.env
#    然后填 SESSION_SECRET=$(openssl rand -hex 24)，别提交 .env
```

## 3. 传镜像 + 起服务

```bash
# 本地打包镜像（不进镜像仓库）
docker save new-api-<profileId>:latest | gzip -6 > /tmp/<profileId>-image.tar.gz

# 远端目录先建好（/opt 通常要 root）
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "SUDO:mkdir -p /opt/<profileId>-ai-gateway && chown \$USER:\$USER /opt/<profileId>-ai-gateway"

# 推文件（密码认证走 SSH_ASKPASS，实测 ~10MB/s）
python .agents/skills/special-version-deployment/scripts/scp_upload.py <本地 compose> /opt/<profileId>-ai-gateway/docker-compose.school.yml
python .agents/skills/special-version-deployment/scripts/scp_upload.py <本地 .env>    /opt/<profileId>-ai-gateway/.env
python .agents/skills/special-version-deployment/scripts/scp_upload.py /tmp/<profileId>-image.tar.gz /tmp/<profileId>-image.tar.gz

# 远端 load + up
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "gzip -dc /tmp/<profileId>-image.tar.gz | docker load && rm -f /tmp/<profileId>-image.tar.gz"
python .agents/skills/special-version-deployment/scripts/ssh_run.py \
  "cd /opt/<profileId>-ai-gateway && docker compose -p <profileId>-ai-gateway -f docker-compose.school.yml up -d"
```

> `scp_upload.py` 优先用 `SSH_KEY_PATH`；只有密码时才启用 SSH_ASKPASS（用完即删，不落仓库）。
> 链路偶发 banner 读超时/连接重置，`ssh_run.py` 内置了重试。

## 4. 远端落地结构

```
/opt/<profileId>-ai-gateway/
├── docker-compose.school.yml   # 单容器定义
├── .env                        # SESSION_SECRET / HOST_PORT / IMAGE
├── data/                       # SQLite 主库（容器 /data）
└── logs/                       # 运行日志（容器 /app/logs）
```

要点：

- **端口**：`HOST_PORT` 决定宿主机端口（默认 3100），容器内固定 3000。选端口前先 `ss -lnt` 看占用——同机往往已有别的 new-api 实例占着 3000。
- **数据**：`./data` 与 `./logs` 是 bind mount，`docker compose down` 不丢数据；换镜像只需 `docker compose up -d`。
- **健康检查**：模板用 `wget http://localhost:3000/api/status` 判活（镜像自带 wget），`docker compose ps` 显示 `healthy` 即就绪。
- **不设 `SQL_DSN`** 就是 SQLite 模式；需要 PostgreSQL 时再加 `postgres` 服务并把 `SQL_DSN` 指过去。

## 5. 部署后必查

```bash
# 远端
docker compose -p <project> -f docker-compose.school.yml ps
docker compose -p <project> -f docker-compose.school.yml logs --tail 50
curl -s http://127.0.0.1:<HOST_PORT>/api/status | grep -o '"system_name":"[^"]*"'
```

> **推错机器的善后**：装错的实例必须清干净——`docker compose down --remove-orphans`、
> `rm -rf <远端目录>`、`docker rmi <镜像>`，确认 `docker ps -a` 与 `docker images` 里没有残留。
