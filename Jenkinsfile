// ai-gateway(new-api)测试环境 CI/CD —— SSOT 在仓库,job 侧只挂 "Pipeline script from SCM"
// 改流水线 = 改本文件提交;目标:190 测试机(10.255.80.190),
//   构建镜像 → 部署 /data/ai-gateway-2(容器 new-api-1/2-190-2;入口 30000 可切,由 nginx-190 承接)
// 前置(190 宿主一次性):基础镜像直连 Docker Hub 不通,经 docker.1panel.live 拉取后 retag 原名:
//   oven/bun:1.4.4 / golang:1.26.10-alpine / debian:bookworm-slim
// 构建期依赖源(190 出网白名单实测):Go=goproxy.io(通),bun=npmmirror(通);npmjs/goproxy.cn 不通
// 部署零文件覆盖:tag 经 compose 变量注入(IMAGE_TAG_NEW_API),不动宿主 .env
pipeline {
  agent any
  options {
    timeout(time: 60, unit: 'MINUTES')
    disableConcurrentBuilds()
    buildDiscarder(logRotator(numToKeepStr: '10'))
    timestamps()
  }
  stages {
    stage('Checkout') {
      steps {
        checkout scm
      }
    }
    stage('Build image') {
      steps {
        // 基础镜像退化为无 digest 引用(命中本地预载,见 Dockerfile 头注);
        // Go 依赖走 goproxy.io,bun 依赖走 npmmirror(190 白名单实测可达)
        // 版本真值门禁:VERSION 文件即界面显示号来源,构建日志强制回显可核对
        sh 'echo "building version=$(cat VERSION) commit=$(git rev-parse --short HEAD)" && docker build --build-arg BUN_IMAGE=oven/bun:1.4.4 --build-arg GO_IMAGE=golang:1.26.10-alpine --build-arg BASE_IMAGE=debian:bookworm-slim --build-arg GOPROXY=https://goproxy.io,direct --build-arg NPM_REGISTRY=https://registry.npmmirror.com -t new-api:ci-$BUILD_NUMBER .'
      }
    }
    stage('Deploy') {
      steps {
        sh 'docker tag new-api:ci-$BUILD_NUMBER new-api:latest'
        // 一次性容器挂 docker.sock + 宿主 /data,compose 插值优先取 shell env 的 IMAGE_TAG_NEW_API
        //   → 只换镜像 tag,不改 /data/ai-gateway-2/.env(零文件覆盖)
        // -p 必带:宿主容器由 deploy.sh -p ai-gateway-190-2 创建;不带则项目名=目录名 ai-gateway-2,
        //   compose 视为全新创建 → 容器名冲突(build #3 实录)
        // --no-deps:不重建 redis-1902(healthy 且与镜像无关)
        // --force-recreate:190 为 compose v1,up -d 对已存在同名容器是 no-op,必带
        sh 'docker run --rm --group-add 999 -v /var/run/docker.sock:/var/run/docker.sock -v /data:/data -e IMAGE_TAG_NEW_API=ci-$BUILD_NUMBER -w /data/ai-gateway-2 --entrypoint docker jenkins-190:2.541.3-r2 compose -p ai-gateway-190-2 up -d --no-deps --force-recreate new-api-1 new-api-2'
        // 节点重建换 IP,刷新常驻入口 30000 的 upstream 解析(graceful,零中断)
        sh 'docker exec nginx-190 nginx -s reload'
      }
    }
    stage('Verify') {
      steps {
        // 双节点容器内 wget 探 /api/status(debian slim 镜像含 wget);new-api 启动有窗口,重试最多 2 分钟
        sh '''
          for i in $(seq 1 24); do
            ok1=$(docker exec new-api-1-190-2 wget -q -O - http://localhost:3000/api/status 2>/dev/null | grep -c '"success":true' || true)
            ok2=$(docker exec new-api-2-190-2 wget -q -O - http://localhost:3000/api/status 2>/dev/null | grep -c '"success":true' || true)
            if [ "$ok1" = "1" ] && [ "$ok2" = "1" ]; then
              echo "both nodes OK after ${i} tries"
              docker inspect -f 'new-api-1 health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' new-api-1-190-2
              docker inspect -f 'new-api-2 health={{if .State.Health}}{{.State.Health.Status}}{{else}}none{{end}}' new-api-2-190-2
              # 版本真值门禁:运行实例上报的 version 必须等于仓库 VERSION 文件,
              # 不一致 = 忘记 bump 或注入链路断了 —— 构建直接失败,不让假版本上线
              # (比较两侧都规约成纯值,避开 groovy→shell 的引号转义坑)
              expected=$(cat VERSION)
              got1=$(docker exec new-api-1-190-2 wget -q -O - http://localhost:3000/api/status 2>/dev/null | grep -o '"version":"[^"]*"' | head -1 | cut -d'"' -f4)
              got2=$(docker exec new-api-2-190-2 wget -q -O - http://localhost:3000/api/status 2>/dev/null | grep -o '"version":"[^"]*"' | head -1 | cut -d'"' -f4)
              echo "version expected=$expected node1=$got1 node2=$got2"
              if [ "$got1" != "$expected" ] || [ "$got2" != "$expected" ]; then
                echo "VERSION MISMATCH: running binary does not report VERSION file value"; exit 1
              fi
              exit 0
            fi
            sleep 5
          done
          echo "verify FAILED"; docker logs --tail 50 new-api-1-190-2; exit 1
        '''
      }
    }
  }
}
