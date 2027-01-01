# syntax=docker/dockerfile:1

# Build the application (backend and frontend) as a docker image
# -> run in the project root folder `docker build -t denglerchr/mediahub_oss:latest -f ./docker/Dockerfile .`
# or multiarch build
# -> run `docker buildx build --platform linux/amd64,linux/arm64 -t denglerchr/mediahub_oss:latest -f ./docker/Dockerfile . --push`
# Start a container with, e.g.,
# docker run -d \
#   --name mediahub \
#   -p 8080:8080 \
#   -v $(pwd)/mediahub_config:/config \
#   -v $(pwd)/mediahub_storage:/storage \
#   -e MEDIAHUB_PASSWORD="admin-password-123" \
#   denglerchr/mediahub_oss:latest

# ==========================================
# STAGE 1: Frontend Builder
# ==========================================
FROM --platform=$BUILDPLATFORM node:24-trixie-slim AS frontend-builder
WORKDIR /app/frontend

# Cache Node modules first
COPY frontend/package*.json ./
RUN --mount=type=cache,target=/root/.npm \
    npm ci --no-audit --no-fund

# Copy frontend source and build (outputs to /app/cmd/mediahub/frontend_embed)
COPY frontend/ ./
RUN npm run build -- --configuration production


# ==========================================
# STAGE 2: Backend Builder
# ==========================================
FROM --platform=$BUILDPLATFORM golang:1.26-trixie AS backend-builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /app

# Cache Go modules first
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod \
    go mod download

# Copy only Go sources to keep cache layers independent from frontend/docs changes
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY docs/ ./docs/

# Copy built frontend files for go:embed
COPY --from=frontend-builder /app/cmd/mediahub/frontend_embed ./cmd/mediahub/frontend_embed

# Cross-compile static binary natively for the target platform
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /app/mediahub ./cmd/mediahub


# ==========================================
# STAGE 3: The Final Production Image
# ==========================================
FROM debian:13-slim
ARG DEBIAN_FRONTEND=noninteractive

# 1. Install runtime basics (ca-certificates for outbound HTTPS & FFmpeg 9 TLS verification, tzdata for TZ)
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    tzdata \
    && rm -rf /var/lib/apt/lists/*

# 2. Grab FFmpeg seamlessly
# Docker automatically handles pulling the ARM64 or AMD64 version based on your build target!
COPY --from=mwader/static-ffmpeg:9.1 /ffmpeg /usr/local/bin/
COPY --from=mwader/static-ffmpeg:9.1 /ffprobe /usr/local/bin/

# 3. Setup folders
RUN mkdir -p /config /storage

# 4. Copy artifacts
WORKDIR /app
COPY --from=backend-builder /app/mediahub .
COPY config.toml /config/config.toml

# 5. Config
ENV MEDIAHUB_STORAGE_TYPE=local \
    MEDIAHUB_DATABASE_DRIVER=sqlite \
    MEDIAHUB_DATABASE_SOURCE=/storage/mediahub.db \
    MEDIAHUB_STORAGE_LOCAL_ROOT=/storage \
    MEDIAHUB_CONFIG_PATH=/config/config.toml \
    MEDIAHUB_INIT_CONFIG=/config/initconfig.toml

EXPOSE 8080
ENTRYPOINT ["./mediahub"]
CMD ["serve"]
