# ========== BUILD ==========
FROM golang:1.26 AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build \
    -ldflags="-s -w" \
    -o /app \
    .

# ========== RUNTIME ==========
# git is needed at runtime: the platform clones the template repo and pushes the
# generated code to the user's repo. ca-certificates for https to GitHub / Google.
FROM debian:12-slim

RUN apt-get update \
 && apt-get install -y --no-install-recommends git ca-certificates \
 && rm -rf /var/lib/apt/lists/* \
 && useradd --system --create-home --uid 10001 app

# Real Claude generation (GENERATOR=claude): the platform runs the `claude` CLI, then
# `go vet` and `go test` on what it wrote. The CLI needs Node >= 22 (Debian 12's apt
# nodejs is 18), so Node comes from the official image; the Go toolchain from the build stage.
COPY --from=node:22-bookworm-slim /usr/local/ /usr/local/
COPY --from=builder /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}"
RUN npm install -g @anthropic-ai/claude-code && npm cache clean --force

COPY --from=builder /app /app

USER app

EXPOSE 8080

ENTRYPOINT ["/app"]
CMD ["serve"]
