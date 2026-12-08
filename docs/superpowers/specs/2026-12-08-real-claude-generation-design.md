# Real Claude generation in the deployed demo: design

Date: 2026-12-08. Status: draft, awaiting approval.

## Intent and why

Deploy and demo mode generate code by cloning a fixed template (`DemoGenerator`).
The goal is for the demo to show **real generation**: the user types a prompt, Claude
writes the app, the tests pass, a PR opens, and after approval the app is deployed.

This is a **demo**, not a product. Simplest working path wins, and a failed live run is
the main thing to avoid.

## Goals

- A `GENERATOR=claude` switch that makes the platform use the existing `Claude`
  generator (`service/claude.go`) even in deploy mode.
- It runs on Cloud Run, in the same container as the API and the Temporal worker.
- Generation is constrained to **tiny apps**, so it finishes fast and passes its checks.
- The demo prompt is written down (below) and works from the deployed URL.

## Non-goals and anti-goals

- No sandbox for untrusted users. Anyone allowed to start a project is trusted.
- No direct Claude API loop (the `claude` CLI stays).
- No changes to the workflow shape: approval, merge and deploy stay as they are, so there
  is no Temporal versioning concern.
- Anti-goal: a live demo that hangs for tens of minutes or deploys something broken.

## Constraints

- The runtime image has no `claude` CLI and no Go toolchain (`Dockerfile`: `debian:12-slim` plus git).
- The platform authenticates the CLI with a Claude Code **OAuth token**
  (`CLAUDE_CODE_OAUTH_TOKEN`, from `claude setup-token`), not an Anthropic API key. Today
  `sandboxEnv` only passes `ANTHROPIC_API_KEY`, `ANTHROPIC_API_KEY` is not wired through CI,
  and deploy mode skips the user's own key.
- The token belongs to a Claude subscription, so usage counts against that plan's limits.
  Check Anthropic's terms for automated use of a subscription token before relying on it.
  Fine for a personal demo; not a basis for a product.
- Cloud Run's `/tmp` is in memory. The service is 1 CPU and 512 Mi, which is too small.
- The generated tests run inside the platform container, which has the runtime service
  account. `sandboxEnv` scrubs environment variables only. Accepted for a demo.

## Approaches considered

| | What | Trade-off |
|---|---|---|
| A | Real generation on a developer machine only | Smallest change, but the demo cannot run from the deployed URL. |
| **B (chosen)** | Real generation on Cloud Run: add the CLI and Go to the image, bigger service, key from Secret Manager | Works from the deployed URL. Bigger image and the sandbox gap above. |
| C | Call the Claude API directly, drop the CLI | Cleaner, but a tool loop is much more work for a demo. |

A and B share the switch, so A also works with the same code.

## Design

1. **Switch.** `GENERATOR=claude` selects `NewClaude(...)` in `main.go`, also when `deploy` is on.
2. **Auth.** `CLAUDE_CODE_OAUTH_TOKEN` is a Secret Manager secret of the same name, passed by
   `render-service.py` as a `secretKeyRef` (like `ENCRYPTION_MASTER_KEY`). `main.go` reads it into
   `ClaudeConfig`, and `sandboxEnv` passes it to the CLI as `CLAUDE_CODE_OAUTH_TOKEN`. It is the
   secret scrubbed from check output. The existing `ANTHROPIC_API_KEY` and BYOK path stay as they
   are for non-deploy mode.
3. **Image.** The runtime stage gains Node, the `claude` CLI and the Go toolchain.
4. **Service size.** At least 2 CPU and 4 GiB, because `/tmp` counts as memory.
5. **Keep it tiny.** Tighten `rules` in `service/claude.go`: Go standard library only, one
   `main.go` plus one `main_test.go`, about 100 lines, at most 2 or 3 endpoints, no database
   or auth. The user prompt cannot override these (it already sits between tags).
6. **Hard limits** (a prompt is only a request): lower `GenerateTimeout` and `MaxAttempts`
   to 2, and shorten the activity's `generateTimeout` from 60 minutes. A failure leaves the
   project `failed` with a clear message.

## The demo prompt

Chosen app: **hello with a health check**. It is the safest to generate and test.

```
A tiny Go web service using only the standard library. GET / returns a greeting that
uses the name from the ?name= query parameter (default "world"), for example
"Hello, world!". GET /health returns the text "ok" with status 200. Include a test
for both endpoints.
```

Fallback: if a live run fails, retry the project with the same prompt.

## Left to the builder

- How the token is generated and rotated (`claude setup-token`; check its lifetime).
- Exact Dockerfile layout and base image for Node plus Go.
- The final CPU and memory values and the lowered timeouts.
- Wording of the extra rules, and whether the CLI supports a turn limit (`claude --help`).
- Tests: the new env wiring and the switch, in the repo's existing test style.
