# Real Claude Generation in the Deployed Demo: Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let the deployed demo generate the app with the real `claude` CLI (authenticated by `CLAUDE_CODE_OAUTH_TOKEN`) instead of cloning the template, keeping generated apps tiny.

**Architecture:** A `GENERATOR=claude` setting makes `main.go` use the existing `service.Claude` generator even in deploy mode. `Claude` learns to pass an OAuth token to the CLI and to redact it. The image gains Node, the CLI and Go. `render-service.py` wires the secret and a bigger service only when `GENERATOR=claude`, so existing deploys do not change.

**Tech Stack:** Go (`service/claude.go`, `main.go`), Docker, Python (`scripts/render-service.py`), GitHub Actions, Secret Manager.

**Spec:** `docs/superpowers/specs/2026-12-08-real-claude-generation-design.md`

## Global Constraints

- Auth is `CLAUDE_CODE_OAUTH_TOKEN` (Secret Manager secret of the same name, from `claude setup-token`), not an Anthropic API key.
- Generated apps: Go standard library only, one `main.go` plus one `main_test.go`, about 100 lines, at most 2 or 3 HTTP endpoints, no database or auth.
- `MaxAttempts` default 2; `GenerateTimeout` default 5 minutes. Service size at least 2 CPU and 4 GiB when `GENERATOR=claude`.
- Unset `GENERATOR` must change nothing: deploy and demo mode keep using `DemoGenerator`, and no new secret reference is added.
- Do not change the workflow shape (no Temporal versioning needed). Commit steps run only if the user asked to commit; add files by explicit path (the tree has unrelated uncommitted changes).

## Review Focus

- Both a BYOK API key and the OAuth token present: the API key wins and the token is not passed (Task 1).
- A generated test that prints the OAuth token: it must be redacted from check output and from the fix prompt (Task 1).
- `GENERATOR` mistyped (for example `clude`): startup error, not a silent fallback to demo (Task 3).
- `GENERATOR=claude` in deploy mode with no token or key: fail at startup, not on the first project (Task 3).
- `GENERATOR` unset: render script adds no `CLAUDE_CODE_OAUTH_TOKEN` reference and leaves resources alone, otherwise existing deploys break on a missing secret (Task 5).

---

### Task 1: OAuth token support in `Claude`

**Files:**
- Modify: `service/claude.go` (`ClaudeConfig`, `GenerateAndTest`, `sandboxEnv`, `check`, `run`)
- Test: `service/claude_test.go`

**Interfaces:**
- Produces: `ClaudeConfig.OAuthToken string`. Internal: `sandboxEnv(home, apiKey, oauthToken string) []string`; `check` and `run` take `secrets []string` instead of `secret string` and redact every non-empty entry with `***`.

- [ ] **Step 1: Write failing tests** in `service/claude_test.go`, using `newClaudeEnv` and the `1.env` / `2.prompt` captures as the existing tests do:
  - `TestClaude_OAuthTokenUsedWhenNoAPIKey`: `OAuthToken = "oauth-SECRET"`, no API key. `1.env` contains `CLAUDE_CODE_OAUTH_TOKEN=oauth-SECRET` and no `ANTHROPIC_API_KEY=`.
  - `TestClaude_APIKeyWinsOverOAuthToken`: request has BYOK `sk-ant-BYOK`, config has the token. `1.env` contains `ANTHROPIC_API_KEY=sk-ant-BYOK` and does not contain `CLAUDE_CODE_OAUTH_TOKEN`.
  - `TestClaude_OAuthTokenRedacted`: the fake generated test fails with `token=%s` of `os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")`. `GenerationError.Output` contains `token=***`, neither it nor `2.prompt` contains `oauth-SECRET`.
- [ ] **Step 2: Run** `go test ./service -run 'TestClaude_(OAuth|APIKeyWins)' -v`. Expected: FAIL (field `OAuthToken` undefined).
- [ ] **Step 3: Implement.** In `GenerateAndTest`, after the key is resolved (request key, else `cfg.APIKey`), use `cfg.OAuthToken` only when that key is empty. Pass both to `sandboxEnv` and both (non-empty) as redaction secrets.
- [ ] **Step 4: Run** `go test ./service -run TestClaude -v`. Expected: all PASS, including the existing sandbox and BYOK tests.
- [ ] **Step 5: Commit** `git add service/claude.go service/claude_test.go && git commit -m "feat(claude): authenticate the CLI with CLAUDE_CODE_OAUTH_TOKEN"`

### Task 2: Tiny-app rules and demo-sized defaults

**Files:**
- Modify: `service/claude.go` (`rules`, `defaultMaxAttempts`, `defaultGenerateTimeout`), `service/project_workflow.go:18` (`generateTimeout`)
- Test: `service/claude_test.go`

**Interfaces:**
- Consumes: `buildPrompt` output, visible to tests as the captured `1.prompt`.

- [ ] **Step 1: Write failing tests:**
  - `TestClaude_PromptKeepsTheAppTiny`: `1.prompt` contains `Go standard library only`, `main_test.go`, `100 lines`, and still wraps the user's text inside `<user_request>`.
  - `TestClaude_DefaultsAreDemoSized`: build `service.NewClaude` with no `MaxAttempts` and a fake CLI whose test always fails. `GenerationError.Attempts == 2` and the CLI ran twice. If `newClaudeEnv` sets `MaxAttempts` itself, construct the `Claude` directly.
- [ ] **Step 2: Run** them. Expected: FAIL (text missing, attempts 3).
- [ ] **Step 3: Implement.** Add to `rules`: standard library only; exactly one `main.go` and one `main_test.go`; about 100 lines; at most 2 or 3 endpoints; no database, auth or background work; if the request asks for more, build the simplest version. Set `defaultMaxAttempts = 2`, `defaultGenerateTimeout = 5 * time.Minute`, and `generateTimeout = 25 * time.Minute` (my call: two 5-minute generates plus two 5-minute checks, with margin).
- [ ] **Step 4: Run** `go test ./service`. Fix existing tests that assumed 3 attempts by setting `MaxAttempts` explicitly. Expected: PASS.
- [ ] **Step 5: Commit** `git add service/claude.go service/project_workflow.go service/claude_test.go && git commit -m "feat(claude): keep generated apps tiny, demo-sized limits"`

### Task 3: `GENERATOR` switch in `main`

**Files:**
- Create: `generator_conn.go`, `generator_conn_test.go` (package `main`, same style as `cipher_conn.go`)
- Modify: `main.go` (the `var gen service.CodeGenerator = ...` block)

**Interfaces:**
- Produces: `func generatorKind(getenv func(string) string, templateMode bool) (string, error)`, returning `"claude"` or `"demo"`. `templateMode` means deploy or demo mode (where the user's GCP is not used).

- [ ] **Step 1: Write failing tests** `TestGeneratorKind_*` using `env(...)` from `temporal_conn_test.go`:
  - unset and `templateMode` true returns `"demo"`; unset and false returns `"claude"` (today's behaviour).
  - `GENERATOR=claude` with `CLAUDE_CODE_OAUTH_TOKEN` set returns `"claude"` in template mode; with `ANTHROPIC_API_KEY` instead also returns `"claude"`.
  - `GENERATOR=claude`, template mode, neither credential: error.
  - `GENERATOR=claude`, not template mode, no credential: `"claude"` (users bring their own keys).
  - `GENERATOR=clude`: error naming the bad value.
- [ ] **Step 2: Run** `go test . -run TestGeneratorKind -v`. Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `generatorKind`, then in `main.go` call it, build `service.NewClaude(service.ClaudeConfig{APIKey: os.Getenv("ANTHROPIC_API_KEY"), OAuthToken: os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")})` for `"claude"` and the existing `DemoGenerator` for `"demo"`. `log.Fatalf` on error.
- [ ] **Step 4: Run** `go build ./... && go vet ./... && go test ./...`. Expected: all PASS.
- [ ] **Step 5: Commit** `git add generator_conn.go generator_conn_test.go main.go && git commit -m "feat: GENERATOR=claude selects real generation in deploy mode"`

### Task 4: Image with the CLI and Go

**Files:**
- Modify: `Dockerfile` (runtime stage)

- [ ] **Step 1:** In the runtime stage, as root and before `USER app`, install Node (apt `nodejs npm`, or the NodeSource package if the CLI needs a newer Node; check `claude` requirements), `npm install -g @anthropic-ai/claude-code`, copy the Go toolchain with `COPY --from=builder /usr/local/go /usr/local/go`, and add `/usr/local/go/bin` to `PATH`.
- [ ] **Step 2: Verify** `docker build -t anz-training:gen . && docker run --rm --entrypoint sh anz-training:gen -c 'claude --version && go version && git --version'`. Expected: three version lines, exit 0.
- [ ] **Step 3: Verify the sandbox can run checks** `docker run --rm --entrypoint sh anz-training:gen -c 'cd $(mktemp -d) && printf "module m\n\ngo 1.20\n" > go.mod && printf "package main\nfunc main(){}\n" > main.go && GOTOOLCHAIN=local go vet ./... && echo ok'`. Expected: `ok`.
- [ ] **Step 4: Commit** `git add Dockerfile && git commit -m "build: add node, claude CLI and go toolchain to the runtime image"`

### Task 5: Deploy wiring

**Files:**
- Modify: `scripts/render-service.py`, `.github/workflows/ci-cd.yml`
- Create: `scripts/test_render_service.py` (unittest; load the script with `importlib` since its name has a hyphen)

**Interfaces:**
- Consumes: env `GENERATOR` (a GitHub repository variable). Produces, only when it equals `claude`: container env `GENERATOR=claude`, a `secretKeyRef` for `CLAUDE_CODE_OAUTH_TOKEN` (`key: latest`), and limits `cpu: "2"`, `memory: 4Gi`.

- [ ] **Step 1: Write failing tests** in `scripts/test_render_service.py`, each running `main(path)` on a copy of `service.yml` with the required env set:
  - `GENERATOR` unset: no env entry named `GENERATOR` or `CLAUDE_CODE_OAUTH_TOKEN`, limits unchanged.
  - `GENERATOR=claude`: both entries present, the token one is a `secretKeyRef`, limits are `2` and `4Gi`.
  - `GENERATOR=claude` then rerun with it unset: entries gone (no stale values).
- [ ] **Step 2: Run** `python3 -m unittest scripts/test_render_service.py -v`. Expected: FAIL.
- [ ] **Step 3: Implement** in `render-service.py`: strip the managed names first, then add them only when `GENERATOR == "claude"` (mirror how `KMS_KEY_NAME` is handled). In `ci-cd.yml` add `GENERATOR: ${{ vars.GENERATOR }}` to the "Prepare and Validate service.yml" env.
- [ ] **Step 4: Run** the unittest again. Expected: PASS.
- [ ] **Step 5: Commit** `git add scripts/render-service.py scripts/test_render_service.py .github/workflows/ci-cd.yml && git commit -m "ci: wire GENERATOR=claude, the OAuth token secret and a bigger service"`

### Task 6: Docs

**Files:**
- Modify: `docs/deploy-setup.md`

- [ ] **Step 1:** Add a section "Real Claude generation" covering: create the Secret Manager secret `CLAUDE_CODE_OAUTH_TOKEN` (value from `claude setup-token`) and grant the runtime service account `Secret Manager Secret Accessor`; set the GitHub repository **variable** `GENERATOR=claude`; the subscription limits and terms caveat; the demo prompt below; the fallback (retry the project); link to the spec.
- [ ] **Step 2: Demo prompt, verbatim:**
  > A tiny Go web service using only the standard library. GET / returns a greeting that uses the name from the ?name= query parameter (default "world"), for example "Hello, world!". GET /health returns the text "ok" with status 200. Include a test for both endpoints.
- [ ] **Step 3: Manual end-to-end check** (needs the secret and variable set): push, wait for the deploy, create a project with the demo prompt, approve the PR, confirm `live_url` serves `/` and `/health`.
- [ ] **Step 4: Commit** `git add docs/deploy-setup.md && git commit -m "docs: real Claude generation setup and demo prompt"`
