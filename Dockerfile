# syntax=docker/dockerfile:1

FROM golang:1.25 AS build
WORKDIR /src
ENV CGO_ENABLED=0
ENV GOPROXY=https://goproxy.cn,https://proxy.golang.org,direct
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG BUILD_TIME=unknown
RUN go build -trimpath -ldflags "-s -w -X mailhub/internal/version.Version=${VERSION} -X mailhub/internal/version.BuildTime=${BUILD_TIME}" -o /out/mailhub ./cmd/mailhub

FROM alpine:latest
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /out/mailhub /usr/local/bin/mailhub
WORKDIR /app
RUN mkdir -p /app/data
EXPOSE 8025 1025
ENTRYPOINT ["/usr/local/bin/mailhub", "-config", "/app/config.yaml"]
