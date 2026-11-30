# syntax=docker/dockerfile:1.7

FROM --platform=$BUILDPLATFORM node:24-trixie-slim AS frontend
WORKDIR /src/frontend
COPY frontend/package*.json ./
RUN npm ci
COPY frontend/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.26-trixie AS backend
ARG TARGETOS
ARG TARGETARCH
ARG APP_VERSION=dev
ARG VCS_REF=unknown
ARG BUILD_TIME=unknown
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=frontend /src/internal/webui/static ./internal/webui/static
RUN CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath \
      -ldflags="-s -w -X xianyu-go/internal/version.Version=$APP_VERSION -X xianyu-go/internal/version.Commit=$VCS_REF -X xianyu-go/internal/version.BuildTime=$BUILD_TIME" \
      -o /out/xianyu-server ./cmd/server \
    && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w -X main.version=$APP_VERSION" -o /out/ydxianyu-cli ./cmd/ydxianyu-cli \
    && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o /out/xianyu-dbseed ./cmd/dbseed \
    && CGO_ENABLED=0 GOOS="$TARGETOS" GOARCH="$TARGETARCH" go build -trimpath -ldflags="-s -w" -o /out/xianyu-dbverify ./cmd/dbverify

# 本地 Docker 构建没有主机 runtime 缓存时使用此工具下载一次；CI 会优先复制缓存，
# 不会走这个兜底路径。
FROM --platform=$BUILDPLATFORM golang:1.26-trixie AS browser-install-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/browser-install ./cmd/browser-install
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/browser-install-host ./cmd/browser-install

# Docker CI 会把与独立安装包相同的目标架构 runtime 放到
# .docker/playwright-runtime，构建时直接复制，不在 Dockerfile 内重复下载浏览器。
FROM --platform=$BUILDPLATFORM node:24-trixie-slim AS playwright-runtime
ARG TARGETARCH
ENV PLAYWRIGHT_DRIVER_PATH=/ms-playwright-go
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright
ENV PLAYWRIGHT_NODEJS_PATH=/usr/local/bin/node
COPY --from=browser-install-builder /out/browser-install-host /usr/local/bin/browser-install
COPY .docker/playwright-runtime /prebuilt-playwright-runtime
RUN set -eux; \
    apt-get update; \
    apt-get install -y --no-install-recommends ca-certificates; \
    update-ca-certificates; \
    mkdir -p /ms-playwright-go /ms-playwright; \
    case "$TARGETARCH" in \
      amd64) runtime_arch=amd64 ;; \
      arm64) runtime_arch=arm64 ;; \
      *) echo "不支持的 Docker 架构：$TARGETARCH" >&2; exit 1 ;; \
    esac; \
    if [ -f "/prebuilt-playwright-runtime/$runtime_arch/playwright-driver/package/cli.js" ]; then \
      cp -R "/prebuilt-playwright-runtime/$runtime_arch/playwright-driver/." /ms-playwright-go/; \
      cp -R "/prebuilt-playwright-runtime/$runtime_arch/playwright-browsers/." /ms-playwright/; \
    else \
      case "$TARGETARCH" in \
        amd64) playwright_platform=debian13-x64 ;; \
        arm64) playwright_platform=debian13-arm64 ;; \
      esac; \
      PLAYWRIGHT_HOST_PLATFORM_OVERRIDE="$playwright_platform" /usr/local/bin/browser-install \
        -driver-dir /ms-playwright-go \
        -browser-dir /ms-playwright; \
    fi; \
    test -f /ms-playwright-go/package/cli.js; \
    chromium_revision="$(node -e 'const b=require("/ms-playwright-go/package/browsers.json").browsers; process.stdout.write(b.find(x=>x.name==="chromium").revision)')"; \
    headless_revision="$(node -e 'const b=require("/ms-playwright-go/package/browsers.json").browsers; process.stdout.write(b.find(x=>x.name==="chromium-headless-shell").revision)')"; \
    test -d "/ms-playwright/chromium-$chromium_revision"; \
    test -d "/ms-playwright/chromium_headless_shell-$headless_revision"; \
    find /ms-playwright -type f -perm -111 \( -name chrome -o -name chrome-headless-shell -o -name headless_shell \) -print -quit | grep -q .

FROM node:24-trixie-slim AS runtime
ENV TZ=Asia/Shanghai
ENV BROWSER_HEADLESS=true
ENV PLAYWRIGHT_DRIVER_PATH=/ms-playwright-go
ENV PLAYWRIGHT_NODEJS_PATH=/usr/local/bin/node
ENV PLAYWRIGHT_BROWSERS_PATH=/ms-playwright
ENV PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1
ENV SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt
WORKDIR /app
COPY --from=backend /out/xianyu-server /app/xianyu-server
COPY --from=backend /out/ydxianyu-cli /usr/local/bin/ydxianyu-cli
COPY --from=backend /out/xianyu-dbseed /app/xianyu-dbseed
COPY --from=backend /out/xianyu-dbverify /app/xianyu-dbverify
COPY --from=playwright-runtime /ms-playwright-go /ms-playwright-go
COPY --from=playwright-runtime /ms-playwright /ms-playwright
# 浏览器文件本身不包含 Linux 动态链接库。使用与 runtime 同捆的 Playwright
# driver 只安装 Chromium 所需系统依赖，并在同一镜像层清理 apt/npm/临时缓存。
RUN set -eux; \
    node /ms-playwright-go/package/cli.js install-deps chromium; \
    apt-get update; \
    apt-get install --reinstall -y --no-install-recommends ca-certificates; \
    update-ca-certificates --fresh; \
    test -s "$SSL_CERT_FILE"; \
    grep -q -- '-----BEGIN CERTIFICATE-----' "$SSL_CERT_FILE"; \
    test -x "$PLAYWRIGHT_NODEJS_PATH"; \
    test -f "$PLAYWRIGHT_DRIVER_PATH/package/cli.js"; \
    find "$PLAYWRIGHT_BROWSERS_PATH" -type f -perm -111 \( -name chrome -o -name chrome-headless-shell -o -name headless_shell \) -print -quit | grep -q .; \
    apt-get clean; \
    rm -rf /var/lib/apt/lists/* /var/cache/apt/* /root/.cache /tmp/* /var/tmp/*; \
    mkdir -p /app/data /app/browser_data
EXPOSE 59188
CMD ["/app/xianyu-server", "-addr", ":59188"]
