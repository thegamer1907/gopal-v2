# gopal-bot image: static Go binary + ffmpeg (needed from M3 for voice notes).
# Build context is bot/ (see docker-compose.yml).

# The build stage runs on the builder's own platform and cross-compiles (CGO is off), so
# CI's multi-arch build (bot-image.yml: amd64 + arm64) doesn't emulate the Go compiler.
FROM --platform=$BUILDPLATFORM golang:1.25-alpine AS build
ARG TARGETOS=linux
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/gopal-bot ./cmd/gopal-bot

FROM alpine:3.22
LABEL org.opencontainers.image.source=https://github.com/thegamer1907/gopal-v2
LABEL org.opencontainers.image.description="gopal-bot, the Telegram assistant for gopal-v2"
RUN apk add --no-cache ca-certificates tzdata ffmpeg \
 && adduser -D -u 10001 bot \
 && mkdir -p /data && chown bot:bot /data
COPY --from=build /out/gopal-bot /usr/local/bin/gopal-bot
USER bot
ENV DATA_DIR=/data
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/gopal-bot"]
