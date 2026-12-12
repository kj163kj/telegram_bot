# Telegram's own Bot API server (tdlib/telegram-bot-api), built from a pinned
# revision of its source. The bot runs it when the owner configures a local
# Bot API server; it is not started otherwise.
FROM alpine:3.20 AS botapi
RUN apk add --no-cache alpine-sdk linux-headers git zlib-dev openssl-dev gperf cmake
ARG TELEGRAM_BOT_API_COMMIT=5df614c91dab8662cfbb24a501ec89949fdcfebb
RUN git clone --recursive https://github.com/tdlib/telegram-bot-api.git /src/telegram-bot-api \
    && cd /src/telegram-bot-api \
    && git checkout "$TELEGRAM_BOT_API_COMMIT" \
    && git submodule update --init --recursive \
    && cmake -S . -B build -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX:PATH=/usr/local \
    && cmake --build build --target install -j 4 \
    && strip /usr/local/bin/telegram-bot-api \
    && rm -rf /src/telegram-bot-api

FROM golang:1.27.3-alpine AS build

WORKDIR /src
COPY go-backend/go.mod go-backend/go.sum ./
RUN /usr/local/go/bin/go mod download
COPY go-backend ./
RUN /usr/local/go/bin/go test ./...
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/bot ./cmd/bot

FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget libstdc++ openssl zlib \
    && mkdir -p /app/data/uploads /app/data/telegram-bot-api
COPY --from=botapi /usr/local/bin/telegram-bot-api /usr/local/bin/telegram-bot-api
COPY --from=build /out/api /app/api
COPY --from=build /out/bot /app/bot
WORKDIR /app
EXPOSE 8000 8443
CMD ["/app/api"]
