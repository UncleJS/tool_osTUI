# SPDX-License-Identifier: AGPL-3.0-or-later
# Copyright (C) 2026 UncleJS
#
# Multi-stage build for ostui. Every stage is labelled (first instruction after
# FROM) so uninstall.sh can find the image and all intermediate layers.
#   --target tidy     gofmt + go mod tidy; UPDATE=1 also upgrades every module
#                     (scripts/tidy.sh [--update] copies results back)
#   --target vulncheck govulncheck ./... (scripts/vulncheck.sh)
#   --target fmt      gofmt -w DIRS (scripts/fmt.sh copies them back)
#   --target builder  vet + test (PKGS, default ./...) + build (scripts/test.sh)
#   (default)         scratch image holding only /ostui (scripts/build.sh)

ARG GO_IMAGE=docker.io/library/golang:1.27.5-alpine

FROM ${GO_IMAGE} AS tidy
LABEL io.ostui.project=ostui
WORKDIR /src
ENV CGO_ENABLED=0
COPY . .
ARG UPDATE=
RUN if [ -n "$UPDATE" ]; then go get -u ./... && go get -u golang.org/x/text; fi && \
    gofmt -w . && go mod tidy

FROM ${GO_IMAGE} AS vulncheck
LABEL io.ostui.project=ostui
WORKDIR /src
ENV CGO_ENABLED=0
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go run golang.org/x/vuln/cmd/govulncheck@latest ./...

FROM ${GO_IMAGE} AS fmt
LABEL io.ostui.project=ostui
WORKDIR /src
COPY . .
ARG DIRS=.
RUN gofmt -w ${DIRS}

FROM ${GO_IMAGE} AS builder
LABEL io.ostui.project=ostui
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG PKGS=./...
RUN dirs="$(go list -f '{{.Dir}}' ${PKGS})" && bad="$(gofmt -l $dirs)" && \
    { test -z "$bad" || { echo "gofmt needed (scripts/fmt.sh):"; echo "$bad"; exit 1; }; }
RUN go vet ${PKGS} && go test ${PKGS}
RUN go build -ldflags "-s -w -X main.version=${VERSION}" -o /out/ostui ./cmd/ostui

FROM scratch
LABEL io.ostui.project=ostui \
      org.opencontainers.image.title=ostui \
      org.opencontainers.image.licenses=AGPL-3.0-or-later
COPY --from=builder /out/ostui /ostui
ENTRYPOINT ["/ostui"]
