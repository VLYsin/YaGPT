FROM golang:1.26.12-alpine AS builder
WORKDIR /src
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY *.go ./
RUN CGO_ENABLED=0 go build -mod=vendor -trimpath -ldflags="-s -w" -o /out/ya-chatgpt-core .

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata pulseaudio-utils && addgroup -g 1000 app && adduser -D -u 1000 -G app app
COPY --from=builder /out/ya-chatgpt-core /usr/local/bin/
COPY assets /app/assets
ENV HOME=/tmp
WORKDIR /app
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/ya-chatgpt-core"]
