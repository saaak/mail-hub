# syntax=docker/dockerfile:1

FROM golang:1.26-bookworm AS build

ARG GOPROXY=https://proxy.golang.org,direct
ARG WINRES_VERSION=v0.3.2
ARG VERSION=0.3.0

ENV GOPROXY=${GOPROXY}

RUN GOBIN=/usr/local/bin go install github.com/tc-hib/go-winres@${WINRES_VERSION}

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# x86 = 32-bit Windows. The generated rsrc_windows_386.syso embeds the icon,
# version info, and GUI manifest into the executable.
RUN go-winres simply \
        --arch 386 \
        --manifest gui \
        --icon assets/icon.png \
        --product-name "mail-hub 通知" \
        --file-description "mail-hub 通知 验证码通知客户端" \
        --product-version "${VERSION}" \
        --file-version "${VERSION}" \
        --original-filename "mailhub-notify.exe" \
        --out rsrc

RUN CGO_ENABLED=0 GOOS=windows GOARCH=386 \
    go build -trimpath \
        -ldflags "-s -w -H=windowsgui -X main.version=${VERSION}" \
        -o /out/mailhub-notify.exe .

FROM scratch AS export
COPY --from=build /out/mailhub-notify.exe /
