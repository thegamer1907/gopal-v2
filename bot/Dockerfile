# gopal-bot image: static Go binary + ffmpeg (needed from M3 for voice notes).
# Build context is bot/ (see docker-compose.yml).

FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/gopal-bot ./cmd/gopal-bot

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata ffmpeg \
 && adduser -D -u 10001 bot \
 && mkdir -p /data && chown bot:bot /data
COPY --from=build /out/gopal-bot /usr/local/bin/gopal-bot
USER bot
ENV DATA_DIR=/data
VOLUME ["/data"]
ENTRYPOINT ["/usr/local/bin/gopal-bot"]
