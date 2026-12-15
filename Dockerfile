# syntax=docker/dockerfile:1

# ---- 1. 前端构建（产物随后嵌入 Go 二进制） ----
FROM node:22-alpine AS web
WORKDIR /src/web
# 依赖清单先入层：依赖没变就命中缓存，npm ci 秒级
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY web/ ./
RUN npm run build

# ---- 2. 后端构建（静态二进制 + 内嵌前端） ----
FROM golang:1.27-alpine AS gobuild
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
# 放到 go:embed 期望的位置：internal/web/web_static.go -> //go:embed all:dist
COPY --from=web /src/web/dist internal/web/dist
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -tags embedweb -trimpath -ldflags="-s -w" -o /out/llmgate ./cmd/server

# ---- 3. 运行镜像：alpine + ca-certificates/tzdata，非 root ----
FROM alpine:3.20
# tzdata 不装：cmd/server 已 import _ "time/tzdata"，时区数据内嵌在二进制里
RUN apk add --no-cache ca-certificates su-exec \
    && adduser -D -u 10001 llmgate \
    && mkdir -p /app /data /app/data \
    && chown llmgate:llmgate /data /app/data
WORKDIR /app
COPY --from=gobuild /out/llmgate /app/llmgate
COPY docker-entrypoint.sh /docker-entrypoint.sh
RUN chmod 755 /docker-entrypoint.sh /app/llmgate
EXPOSE 3210
VOLUME ["/data"]
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -qO- http://127.0.0.1:3210/healthz >/dev/null || exit 1
ENTRYPOINT ["/docker-entrypoint.sh"]
CMD ["-config", "/app/config.yaml"]
