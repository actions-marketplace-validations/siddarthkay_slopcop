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

# 3.22 for its Node: the pinned eslint and its plugins need 22.13 or newer.
FROM alpine:3.22 AS full

ENV SLOPCOP_TOOLCHAIN=/opt/slopcop \
    SLOPCOP_ESLINT_CONFIG=/opt/slopcop/share/slopcop/eslint.config.mjs \
    NODE_PATH=/opt/slopcop/node_modules \
    PATH=/opt/slopcop/bin:/usr/local/go/bin:$PATH \
    PORT=3000

RUN apk add --no-cache \
      ca-certificates curl git tini \
      nodejs npm \
      python3 py3-pip \
 && adduser -D -u 10001 slopcop

# The versions are pinned in the script, so that upgrading a linter is a commit
# somebody reviewed, not something that happens to a repository overnight.
COPY scripts/install-linters.sh /src/scripts/
COPY internal/adapters/embed/eslint.config.mjs /src/internal/adapters/embed/
RUN sh /src/scripts/install-linters.sh /opt/slopcop all && npm cache clean --force

# Go itself, so golangci-lint can type-check. Without a toolchain it can parse
# but not resolve, and half its answers become guesses. Taken from the official
# image because Alpine's package lags and refuses modules that ask for a newer Go.
COPY --from=golang:1.27-alpine /usr/local/go /usr/local/go

COPY --from=build /out/slopcop /usr/local/bin/slopcop

USER slopcop
WORKDIR /workspace
EXPOSE 3000

# Prove the image is what it claims to be. A missing linter here is a build
# failure rather than a silently degraded scan six months later.
RUN slopcop doctor --root /workspace | tee /dev/stderr | grep -q "Self-check passed"

ENTRYPOINT ["/sbin/tini", "--", "slopcop"]
CMD ["--help"]
