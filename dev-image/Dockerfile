# The image agents work in and CI's checks run in. It is public: never build it with a secret.
#
#   docker build -t clubhouse-cli-dev-image dev-image
#   dev-image/smoke-test clubhouse-cli-dev-image

ARG BASE=ghcr.io/nwylynko/agentic-dev-machines/adm-code:sha-93d2e7aa41bd@sha256:b3d34d0b36e6eb304cb7d52d3c66b677c244b5c156c67bc66b1461768dafe5e7

# scripts/devimage_test.go compares the versions here with go.mod, the Makefile and the workflows.
FROM golang:1.26.12-bookworm@sha256:d82c8c8dab5c865232fec0667bc1d1e7796800739ec1cac0c9ba88dd744adeb0 AS go
ARG GOLANGCI_LINT_VERSION=v2.16.0
RUN CGO_ENABLED=0 GOBIN=/out go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION}" \
 && cp "$(go env GOMODCACHE)/github.com/golangci/golangci-lint/v2@${GOLANGCI_LINT_VERSION}/LICENSE" /out/LICENSE
# Go's own tests contain sample private keys.
RUN find /usr/local/go/src \( -name testdata -type d -o -name '*_test.go' \) -prune -exec rm -r {} + \
 && rm /usr/local/go/src/crypto/x509/platform_root_key.pem

FROM ${BASE}

COPY --from=go /usr/local/go /usr/local/go
COPY --from=go /out/golangci-lint /usr/local/bin/golangci-lint
COPY --from=go /out/LICENSE /usr/share/doc/golangci-lint/LICENSE

ARG GITLEAKS_VERSION=8.30.1
ARG GITLEAKS_SHA256=551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb
ADD --checksum=sha256:${GITLEAKS_SHA256} https://github.com/gitleaks/gitleaks/releases/download/v${GITLEAKS_VERSION}/gitleaks_${GITLEAKS_VERSION}_linux_x64.tar.gz /tmp/gitleaks.tar.gz
RUN mkdir /usr/share/doc/gitleaks \
 && tar -xzf /tmp/gitleaks.tar.gz --no-same-owner -C /usr/local/bin gitleaks \
 && tar -xzf /tmp/gitleaks.tar.gz --no-same-owner -C /usr/share/doc/gitleaks LICENSE \
 && rm /tmp/gitleaks.tar.gz

# The Node that tests the npm wrapper and the plugin. ADM's own programs need the base's `node`.
ARG NODE_VERSION=22.24.0
ARG NODE_SHA256=041b90ba23e6cdf953295aa9eb437e4eba1e161eb492d52b63c1860ae428a463
ADD --checksum=sha256:${NODE_SHA256} https://nodejs.org/dist/v${NODE_VERSION}/node-v${NODE_VERSION}-linux-x64.tar.gz /tmp/node.tar.gz
RUN mkdir /opt/node-22 \
 && tar -xzf /tmp/node.tar.gz --no-same-owner --strip-components=1 -C /opt/node-22 \
      --wildcards '*/bin' '*/lib' '*/LICENSE' \
 && rm /tmp/node.tar.gz

ENV GOPATH=/workspace/.adm/go \
    PATH=/workspace/.adm/go/bin:/usr/local/go/bin:$PATH

# Which build this is, readable from inside. An image built on this one adds `digest=sha256:...`,
# the digest its FROM names.
ARG BASE
ARG REVISION=unknown
RUN printf 'image=ghcr.io/nwylynko/clubhouse-cli-dev-image\nrevision=%s\nbase=%s\n' "$REVISION" "$BASE" \
      > /etc/clubhouse-cli-dev-image
