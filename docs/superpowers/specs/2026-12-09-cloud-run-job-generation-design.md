# Code generation in a Cloud Run Job (isolated sandbox)

Status: approved in conversation 2026-12-09 ("Start implementation").

## Intent and why

Generation runs `claude -p --dangerously-skip-permissions`, then `go vet` / `go test` / `npm install`
on AI-written code, inside the `serve` container as the same OS user (`service/claude.go`).
The env is scrubbed, but the code can still read `/proc/<serve pid>/environ` (DB password, master key)
and open a connection to MySQL. Generation is also CPU/RAM heavy and shares the box with the API.

Goal: run generation in a throwaway Cloud Run Job execution that has no access to any platform
secret or database, and scale it independently of the API.

## Goals / non-goals / anti-goals

Goals
- Generated and tested code only ever runs in a fresh, disposable container.
- The job holds no DB, GitHub, master-key or GCP-deploy credential.
- Generation capacity scales with Cloud Run, not with the `serve` container.

Non-goals
- Per-hostname egress filtering (later hardening: VPC egress + Cloud NAT/firewall).
- Per-job Secret Manager version for the Anthropic key (later hardening).
- Changing the workflow, activities, retry policies or the PR push.
- Removing the in-process generator (kept for local / compose use).

Anti-goals
- Credentials in Temporal workflow history (docs/temporal.md checklist item 6 must still pass).
- The job being able to read or delete other projects' artifacts.

## Approaches considered

A. Separate long-lived Temporal worker container: smallest change, but jobs of different users share a
   container and the AI code can still hurt neighbours.
B. New HTTP service: would re-implement job tracking, polling and retries that Temporal already gives.
C. **Cloud Run Job per generation (chosen by the user)**: fresh container per job, strongest isolation,
   scales with Cloud Run. Can be combined with A's queue split later.

## Design

`CodeGenerator` (`service/ports.go`) already separates "produce a workspace dir" from "push the PR".
Add `CloudRunJobGenerator` implementing it. `GenerateAndOpenPR`, the workflow and `PushAndOpenPR`
are unchanged; the activity stays on the trusted main worker.

Flow of `GenerateAndTest(ctx, req)`:
1. Start an execution of the configured job with overrides: `PROJECT_ID`, `PROMPT`, `ANTHROPIC_API_KEY`
   (BYOK, only when the request has one), `OUTPUT_URI` (`gs://<bucket>/<project-id>/<execution-or-attempt>.tar.gz`).
2. Poll the execution until it succeeds or fails (the activity already heartbeats via `keepAlive`).
   On ctx cancellation, cancel the execution.
3. On success download the tarball to `<WorkspaceRoot>/<project-id>`, extract it safely (no path
   traversal, no symlinks escaping the dir, size cap) and return the dir.
4. On job failure return a `*GenerationError` with the job's reported output tail (job writes a
   small `result.json` next to the tarball: ok, attempts, output).
5. `Cleanup` removes the local workspace and the bucket objects for the project.

The job image runs a new subcommand, `anz-training generate-job`, which reads the env above and calls
the existing `Claude.GenerateAndTest` (same prompt, fix loop, checks, secret redaction), then tars the
workspace and uploads it to `OUTPUT_URI`. The image is the existing runtime image (claude CLI, Go,
Node, git). The platform's own credential (`CLAUDE_CODE_OAUTH_TOKEN` / `ANTHROPIC_API_KEY`) for
template mode is set as job env, not passed per run.

Selection: `GENERATOR=cloudrun-job` (new value in `generator_conn.go`); `claude` and `demo` unchanged.
Config: `GENERATE_JOB_NAME` (full resource name), `GENERATE_BUCKET`, `GENERATE_JOB_TIMEOUT`.

### Permissions

Job runtime service account: `roles/storage.objectCreator` on the output bucket only. No DB, no
secrets, no `run.*`, no `iam.*`, no VPC connector.

Main app identity: start the job with overrides, get/cancel executions, read + delete bucket objects.
Exact predefined roles (notably whether `run.invoker` covers override-runs) to be checked against the
docs; use a small custom role if needed.

### Calls made by me (not discussed with the user)

- Anthropic key is passed as an env override (visible to Cloud Run viewers); stronger option is later.
- Job and bucket live in the platform's GCP project; the platform pays.
- Artifact is a `.tar.gz` in GCS, plus `result.json`; bucket gets a lifecycle rule deleting objects after 1 day.
- Execution identity for retries: one execution per activity attempt, named from the project id and
  attempt, so a retried activity never reads a previous attempt's tarball.
- The Cloud Run Admin and Storage calls use the official Google client libraries (`cloud.google.com/go/run/apiv2`, `cloud.google.com/go/storage`) behind small interfaces so they can be mocked in tests.
- Bucket objects are deleted by name; the 1-day lifecycle rule is the backstop. The generate worker concurrency is a constant (10) in this mode.

## Left to the builder

Package layout, the tar extraction limits, the terraform/gcloud
snippet in docs for creating the job, bucket and service accounts, and unit tests with mocks
(no live GCP in the default test run).
