# 多阶段构建：前端静态生成 -> 后端嵌入静态资源编译 -> 极简运行镜像
# 默认全部使用 alpine 版本：镜像小、下载快，国内网络更友好
# 基础镜像可通过 build-arg 替换为国内镜像站，例如：
#   docker build --build-arg NODE_IMAGE=docker.1ms.run/library/node:20.19.1-alpine .

ARG NODE_IMAGE=node:20.19.1-alpine
ARG GO_IMAGE=golang:1.23.3-alpine
ARG RUNTIME_IMAGE=alpine:latest

# ---------- 阶段 1：前端 ----------
FROM ${NODE_IMAGE} AS front
WORKDIR /app
ARG NPM_REGISTRY=https://registry.npmmirror.com
ARG PNPM_VERSION=10.10.0
RUN npm config set registry ${NPM_REGISTRY} \
 && npm install -g pnpm@${PNPM_VERSION} \
 && pnpm config set registry ${NPM_REGISTRY}
COPY front/package.json front/pnpm-lock.yaml front/pnpm-workspace.yaml ./
RUN pnpm install
COPY front/. .
# nuxt.config.ts 里 ssr:false，generate 产出纯静态 SPA
RUN pnpm run generate

# ---------- 阶段 2：后端 ----------
FROM ${GO_IMAGE} AS backend
ARG VERSION=mod
ARG COMMIT_ID=local
ARG GOPROXY_URL=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY_URL}
ENV GOSUMDB=off
ENV CGO_ENABLED=0
WORKDIR /app
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/. .
COPY --from=front /app/.output/public /app/public
RUN go build -tags prod -ldflags="-s -w -X main.version=${VERSION} -X main.commitId=${COMMIT_ID}" -o /app/moments

# ---------- 阶段 3：运行 ----------
FROM ${RUNTIME_IMAGE}
ARG ALPINE_MIRROR=dl-cdn.alpinelinux.org
WORKDIR /app/data
RUN sed -i "s|dl-cdn.alpinelinux.org|${ALPINE_MIRROR}|g" /etc/apk/repositories \
 && apk add --no-cache ca-certificates tzdata
ENV PORT=3000
ENV TZ=Asia/Shanghai
COPY --from=backend /app/moments /app/moments
RUN chmod +x /app/moments
EXPOSE 3000
CMD ["/app/moments"]
