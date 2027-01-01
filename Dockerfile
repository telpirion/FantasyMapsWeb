# syntax=docker/dockerfile:1

FROM golang:1.24-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY *.go ./
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/fantasymapsweb .

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -u 10001 appuser
WORKDIR /app

COPY --from=builder /out/fantasymapsweb /app/fantasymapsweb
COPY html ./html
COPY styles ./styles
COPY scripts ./scripts
COPY images ./images

RUN mkdir -p /app/output && chown -R appuser:appuser /app
USER appuser

ENV PORT=8080
ENV BIND_ADDR=0.0.0.0
EXPOSE 8080

ENTRYPOINT ["/app/fantasymapsweb"]
