# ========== BUILD ==========
FROM golang:1.26 AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build \
    -trimpath -ldflags="-s -w" \
    -o /app \
    .

# ========== SERVER ==========
# The slim runtime: the binary, git (the platform clones the template repo and pushes the generated code
# to the user's repo) and ca-certificates (https to GitHub / Google). Build it with
# `docker build --target server .` for GENERATOR=cloudrun-job, where generation runs elsewhere.
FROM debian:12-slim AS server

RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --create-home --uid 10001 app

COPY --from=builder /app /app

USER app

EXPOSE 8080

ENTRYPOINT ["/app"]
# "serve" runs the API and the Temporal worker in one process (local, docker compose).
# In Cloud Run the same image runs as two services: `api` and `worker` (the `args` in service.yml and worker.yml).
CMD ["serve"]

# ========== GENERATOR ==========
# server + what real Claude generation needs: the `claude` CLI, then `go vet` / `go test` on what it wrote.
# The CLI needs Node >= 22 (Debian 12's apt nodejs is 18), so Node comes from the official image; the Go
# toolchain from the build stage. This is the LAST stage, so a plain `docker build .` (compose, GENERATOR=claude,
# in-process generation) still produces the full image. It is also the image of the Cloud Run Job
# (`generate-job`, GENERATOR=cloudrun-job).
FROM server AS generator

USER root
COPY --from=node:22-bookworm-slim /usr/local/ /usr/local/
COPY --from=builder /usr/local/go /usr/local/go
# vet/test only need bin, pkg and src; drop the toolchain's docs, samples and its own test suite
RUN rm -rf /usr/local/go/test /usr/local/go/doc /usr/local/go/misc /usr/local/go/api
ENV PATH="/usr/local/go/bin:${PATH}"
RUN npm install -g @anthropic-ai/claude-code && npm cache clean --force
USER app
