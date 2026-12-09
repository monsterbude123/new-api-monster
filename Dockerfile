# 构建镜像可覆盖:默认钉 digest(供应链安全);190 CI 传无 digest 引用以命中本地预载镜像
# (190 buildkit 对 digest 引用会走 daemon mirror 链解析 blob,mirror DNS 不通,2026-12-09 实测)
ARG BUN_IMAGE=oven/bun:1.4.4@sha256:1d22548f177f4ff38e0c15baa3c2c46c6c2060ba2d1bc573bb4720b407548f1d
# GO/BASE 镜像同样参数化:ARG 必须声明在第一个 FROM 之前(全局作用域),
# stage 间声明的 ARG 对后续 FROM 不可见(${GO_IMAGE} 会解析为空,2026-12-09 build#2 实录)
ARG GO_IMAGE=golang:1.26.10-alpine@sha256:9ce231b28998b32e116927c61aa5c406183061d4f3f2d61b292c88e7f6bdf7ca
ARG BASE_IMAGE=debian:bookworm-slim@sha256:f06537653ac770703bc45b4b113475bd402f451e85223f0f2837acbf89ab020a
FROM ${BUN_IMAGE} AS builder

WORKDIR /build/web
# NPM_REGISTRY:CI 构建可覆盖(190 出网白名单无 npmjs,走 npmmirror);默认保持官方源
ARG NPM_REGISTRY=https://registry.npmjs.org
COPY web/package.json web/bun.lock ./
RUN printf 'install.registry = "%s"\n' "$NPM_REGISTRY" > /root/bunfig.toml && bun install --frozen-lockfile
COPY ./web ./
COPY ./VERSION /build/VERSION
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat /build/VERSION) bun run build

FROM ${GO_IMAGE} AS builder2
ENV GO111MODULE=on CGO_ENABLED=0 GOWORK=off

ARG TARGETOS
ARG TARGETARCH
ARG GOPROXY
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc
ENV GOPROXY=${GOPROXY:-https://proxy.golang.org,direct}

WORKDIR /build

ADD go.mod go.sum ./
# relaykit, tokenkit and pluginkit are local submodules referenced via replace;
# their go.mod files must be present for go mod download to resolve the main
# module graph.
ADD relaykit/go.mod ./relaykit/go.mod
ADD tokenkit/go.mod ./tokenkit/go.mod
ADD pluginkit/go.mod ./pluginkit/go.mod
RUN go mod download

COPY . .
COPY --from=builder /build/web/dist ./web/dist
RUN go build -pgo="$(go list -m -f '{{.Dir}}' github.com/MoeForge/moejs)/default.pgo" -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)'" -o new-api

FROM ${BASE_IMAGE}

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

COPY --from=builder2 /build/new-api /
COPY LICENSE NOTICE THIRD-PARTY-LICENSES.md /licenses/
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
