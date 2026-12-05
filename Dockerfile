# 前端构建
FROM node:22-alpine AS frontend-builder

WORKDIR /app
COPY webui/ ./
RUN npm install -g pnpm@10.7.0 && \
    pnpm install --frozen-lockfile && \
    pnpm build && \
    rm -rf node_modules

# 后端构建
FROM golang:1.26-bookworm AS backend-builder

# 安装 HarfBuzz / FreeType 开发库和构建工具
RUN apt-get update && apt-get install -y \
    libharfbuzz-dev \
    libfreetype6-dev \
    pkg-config \
    gcc \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /app
COPY backend/ ./
COPY --from=frontend-builder /app/dist/ ./web/

# 设置CGO环境变量并构建
ARG TAG
ENV CGO_ENABLED=1
ENV GOOS=linux
RUN go version && \
    go build -ldflags "-X github.com/MangataL/BangumiBuddy/internal/upgrade.BuildVersion=${TAG}" -o BangumiBuddy && \
    chmod +x BangumiBuddy && \
    ls -la BangumiBuddy

# 运行时镜像 - 使用Debian以保持与构建环境的一致性
FROM debian:bookworm-slim

# 安装运行时依赖
RUN apt-get update && apt-get install -y \
    ca-certificates \
    tzdata \
    libharfbuzz0b \
    libharfbuzz-subset0 \
    libfreetype6 \
    && rm -rf /var/lib/apt/lists/* \
    && ln -sf /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo "Asia/Shanghai" > /etc/timezone

WORKDIR /app
RUN mkdir -p /data/log /config
COPY --from=backend-builder /app/BangumiBuddy /app/
COPY --from=backend-builder /app/web/ /app/web/

# 添加调试命令
RUN chmod +x /app/BangumiBuddy 

EXPOSE 6937

# 创建数据卷
VOLUME ["/config", "/data"]

CMD ["/app/BangumiBuddy"]
