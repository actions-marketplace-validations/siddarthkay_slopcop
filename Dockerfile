# Two images from one file.
#
#   docker build --target slim -t slopcop:slim .
#   docker build --target full -t slopcop:full .
#
# slim is the binary and nothing else: about 20MB, native rules only. It is
# enough for prose, comments, generation artifacts and Go, because the Go
# analyser is the standard library's own parser and needs nothing installed.
#
# full pins every linter SlopCop delegates structure to. Use it in CI and for
# the App deployment, so a verdict depends on the code rather than on what
# happened to be on the runner.

# Build the binary once; both images copy it out.

FROM golang:1.23-alpine AS build

ARG VERSION=dev
ARG COMMIT=

WORKDIR /src
RUN apk add --no-cache git

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 go build \
      -trimpath \
      -ldflags "-s -w -X github.com/siddarthkay/slopcop/internal/version.Version=${VERSION} -X github.com/siddarthkay/slopcop/internal/version.Commit=${COMMIT}" \
      -o /out/slopcop ./cmd/slopcop

RUN go test ./... > /dev/null

# The binary and nothing else.

FROM alpine:3.20 AS slim

RUN apk add --no-cache ca-certificates git tini \
 && adduser -D -u 10001 slopcop

COPY --from=build /out/slopcop /usr/local/bin/slopcop

USER slopcop
WORKDIR /workspace
ENV PORT=3000
EXPOSE 3000

ENTRYPOINT ["/sbin/tini", "--", "slopcop"]
CMD ["--help"]

# The binary plus every linter it delegates structure to.

FROM alpine:3.20 AS full

# Versions are pinned so that upgrading a linter is a commit somebody reviewed,
# not something that happens to a repository overnight.
ARG GOLANGCI_VERSION=2.1.5
ARG RUFF_VERSION=0.8.4
ARG SEMGREP_VERSION=1.97.0
ARG ESLINT_VERSION=9.17.0

ENV SLOPCOP_TOOLCHAIN=/opt/slopcop \
    SLOPCOP_ESLINT_CONFIG=/opt/slopcop/share/slopcop/eslint.config.mjs \
    NODE_PATH=/opt/slopcop/node_modules \
    PATH=/opt/slopcop/bin:/usr/local/go/bin:$PATH \
    PORT=3000

RUN apk add --no-cache \
      ca-certificates git tini \
      nodejs npm \
      python3 py3-pip \
 && adduser -D -u 10001 slopcop \
 && mkdir -p /opt/slopcop/bin /opt/slopcop/share/slopcop

# golangci-lint, for Go structure.
RUN wget -qO- "https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_VERSION}/golangci-lint-${GOLANGCI_VERSION}-linux-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz" \
      | tar xz -C /tmp \
 && mv /tmp/golangci-lint-*/golangci-lint /opt/slopcop/bin/ \
 && rm -rf /tmp/golangci-lint-*

# ruff, for Python.
RUN pip install --no-cache-dir --break-system-packages \
      "ruff==${RUFF_VERSION}" "semgrep==${SEMGREP_VERSION}" \
 && ln -sf "$(command -v ruff)" /opt/slopcop/bin/ruff \
 && ln -sf "$(command -v semgrep)" /opt/slopcop/bin/semgrep

# eslint and the plugins SlopCop's config imports. They live in the image, not
# in the repository being scanned, so a project with no node_modules is still
# linted.
RUN npm install --silent --prefix /opt/slopcop --no-audit --no-fund \
      "eslint@${ESLINT_VERSION}" \
      eslint-plugin-sonarjs@3 \
      eslint-plugin-unicorn@56 \
      typescript-eslint@8 \
      typescript@5 \
 && ln -sf /opt/slopcop/node_modules/.bin/eslint /opt/slopcop/bin/eslint \
 && npm cache clean --force

# Go itself, so golangci-lint can type-check. Without a toolchain it can parse
# but not resolve, and half its answers become guesses. Taken from the official
# image because Alpine's package lags and refuses modules that ask for a newer Go.
COPY --from=golang:1.24-alpine /usr/local/go /usr/local/go

COPY --from=build /out/slopcop /usr/local/bin/slopcop
COPY internal/adapters/embed/eslint.config.mjs /opt/slopcop/share/slopcop/eslint.config.mjs

RUN chown -R slopcop:slopcop /opt/slopcop

USER slopcop
WORKDIR /workspace
EXPOSE 3000

# Prove the image is what it claims to be. A missing linter here is a build
# failure rather than a silently degraded scan six months later.
RUN slopcop doctor --root / | tee /dev/stderr | grep -q "Self-check passed"

ENTRYPOINT ["/sbin/tini", "--", "slopcop"]
CMD ["--help"]
