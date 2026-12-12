FROM golang:1.26.12-alpine AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/ses ./cmd/ses \
 && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/stub ./cmd/stub

FROM alpine:3.20

RUN apk add --no-cache ca-certificates \
 && adduser -D -u 10001 app

COPY --from=build /out/ses /out/stub /usr/local/bin/

RUN mkdir -p /var/lib/ghost-mailgun-proxy/queue \
 && chown -R app:app /var/lib/ghost-mailgun-proxy

ENV PORT=3000 \
    QUEUE_DIR=/var/lib/ghost-mailgun-proxy/queue
WORKDIR /var/lib/ghost-mailgun-proxy
USER app
EXPOSE 3000
HEALTHCHECK --interval=30s --timeout=5s --start-period=5s \
  CMD wget -qO- http://127.0.0.1:${PORT}/health >/dev/null || exit 1

CMD ["stub"]
