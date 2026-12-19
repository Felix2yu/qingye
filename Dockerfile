# 「清野」运行时镜像：二进制由 CI 预编译，前端已 go:embed 进二进制。
#
# 编译期依赖（node_modules、Go 工具链）全部留在 CI，不进镜像。
# SQLite 为纯 Go 驱动（glebarez/sqlite），无需 gcc/musl-dev。
# 前端由 frontend-stage-command 摆进 internal/web/dist 后随 go:embed 打进二进制；
# WEB_DIR 仍可指向磁盘目录做覆盖（可选）。
#
# 基镜 ghcr.io/felix2yu/base:alpine-3.24 提供 ca-certificates、tzdata、su-exec
# 与 PUID/PGID 降权入口（/app/data 与 /app/uploads 两个数据目录都要 chown）。
FROM ghcr.io/felix2yu/base:alpine-3.24

WORKDIR /app

COPY --chmod=755 bin/qingye /app/qingye

RUN mkdir -p /app/data /app/uploads

ENV QINGYE_PORT=8081 \
    QINGYE_DB_PATH=/app/data/qingye.db \
    QINGYE_UPLOAD_DIR=/app/uploads \
    QINGYE_CORS_ORIGINS=* \
    GIN_MODE=release \
    APP_DATA_DIR="/app/data /app/uploads"

EXPOSE 8081
VOLUME ["/app/data", "/app/uploads"]

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://localhost:8081/healthz >/dev/null || exit 1

CMD ["/app/qingye"]
