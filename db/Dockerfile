# PostgreSQL for the audit log. The API creates and migrates its own tables on start,
# so this image only pins the version and adds a health check.
FROM postgres:16-alpine
LABEL org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.vendor="KodeMill" \
      org.opencontainers.image.url="https://kodemill.com"
HEALTHCHECK --interval=5s --timeout=5s --retries=10 CMD pg_isready -U "$POSTGRES_USER" -d "$POSTGRES_DB" || exit 1
