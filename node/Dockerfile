FROM golang:1.26.12-alpine AS builder

WORKDIR /src/node

COPY node/go.mod node/go.sum ./
RUN go mod download

COPY node/ ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/teon-server ./cmd/server

FROM alpine:3.22

RUN apk --no-cache add ca-certificates \
    && addgroup -S teon \
    && adduser -S -G teon -h /app teon

WORKDIR /app

COPY --from=builder /out/teon-server ./bin/teon-server
COPY web/index.html web/styles.css web/i18n.js web/app.js web/README.md ./web/
RUN mkdir -p /app/data/wallets /app/data/tx_archive \
    && chown -R teon:teon /app

USER teon

EXPOSE 8080

ENV TEON_PROJECT_DIR=/app
ENV TEON_DATA_DIR=/app/data
ENV TEON_BIND_ADDRESS=0.0.0.0

CMD ["./bin/teon-server"]
