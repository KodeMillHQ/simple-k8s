# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci
COPY . .
RUN npm run build

# Static files + reverse proxy to the API, as an unprivileged nginx.
FROM nginxinc/nginx-unprivileged:1.27-alpine
LABEL org.opencontainers.image.licenses="Apache-2.0" \
      org.opencontainers.image.vendor="KodeMill" \
      org.opencontainers.image.url="https://kodemill.com"
# where /api is forwarded; override for a differently named API service
ENV API_UPSTREAM=api:8080
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY --from=build /app/dist /usr/share/nginx/html
EXPOSE 8080
HEALTHCHECK --interval=15s --timeout=5s --start-period=10s --retries=3 CMD wget -qO- http://127.0.0.1:8080/nginx-health || exit 1
