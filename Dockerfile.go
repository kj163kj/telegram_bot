FROM golang:1.27.3-alpine AS build

WORKDIR /src
COPY go-backend/go.mod go-backend/go.sum ./
RUN /usr/local/go/bin/go mod download
COPY go-backend ./
RUN /usr/local/go/bin/go test ./...
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/api ./cmd/api
RUN CGO_ENABLED=0 GOOS=linux GOARCH=amd64 /usr/local/go/bin/go build -trimpath -ldflags="-s -w" -o /out/bot ./cmd/bot

FROM alpine:3.20
RUN apk add --no-cache ca-certificates wget \
    && mkdir -p /app/data/uploads
COPY --from=build /out/api /app/api
COPY --from=build /out/bot /app/bot
WORKDIR /app
EXPOSE 8000 8443
CMD ["/app/api"]
