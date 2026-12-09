# Cloud Run Job Generation Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Run code generation and its tests in a throwaway Cloud Run Job execution that holds no platform secret, selected with `GENERATOR=cloudrun-job`.

**Architecture:** A new `CloudRunJobGenerator` implements the existing `CodeGenerator` port. It starts a job execution, polls it, downloads the result tarball from GCS and returns a local workspace dir, so `GenerateAndOpenPR`, the workflow and `PushAndOpenPR` do not change. The job image runs a new `generate-job` subcommand that wraps the existing `Claude.GenerateAndTest` and uploads a tarball plus `result.json`.

**Tech Stack:** Go, the official `cloud.google.com/go/run/apiv2` and `cloud.google.com/go/storage` libraries (the repo already uses `cloud.google.com/go/kms` and `secretmanager` the same way), Application Default Credentials.

**Spec:** `docs/superpowers/specs/2026-12-09-cloud-run-job-generation-design.md`

## Global Constraints

- `GENERATOR=cloudrun-job` is the new value; `claude` and `demo` behave exactly as before.
- Config env vars: `GENERATE_JOB_NAME` (full resource name `projects/<p>/locations/<r>/jobs/<j>`), `GENERATE_BUCKET`, `GENERATE_JOB_TIMEOUT` (default 22m; the activity's own limit is `generateTimeout` = 25m).
- The job's runtime service account holds only `roles/storage.objectCreator` on the output bucket. No DB, secrets, `run.*`, `iam.*`, VPC connector.
- No credential may enter Temporal workflow history (activity inputs stay `GenerateInput{ProjectID, NoGCP}`; the key travels only in the job start request).
- The default `go test ./...` must not call GCP; Cloud Run and GCS are behind interfaces and tested with `httptest` servers or fakes.
- Bucket objects expire after 1 day (lifecycle rule, documented in the setup doc).
- Use the official Google client libraries, not hand-written REST. Wrap them behind small interfaces so everything else is tested with fakes.
- Output objects are deleted by name (`workspace.tar.gz`, `result.json`); the 1-day lifecycle rule is the backstop. No prefix listing.
- Concurrency of the generate worker is a constant (10) when `GENERATOR=cloudrun-job`; no new env var for it.

## Review Focus

- A tarball entry like `../x`, an absolute path, or a symlink/hardlink must be rejected and nothing may be written outside the target dir (Task 1).
- A tarball that expands past the size cap must fail, not fill the disk (Task 1).
- A job that failed without writing `result.json` (OOM, timeout) must give an error naming the execution, not a panic or empty message (Task 3).
- An activity retry must never read the previous attempt's artifact: every `GenerateAndTest` call uses a fresh output prefix (Task 3).
- If the context is cancelled while polling, the execution is cancelled using a context that is not cancelled (Task 3).

---

### Task 1: Tarball pack and safe unpack

**Files:**
- Create: `service/artifact.go`, `service/artifact_test.go`

**Interfaces:**
- Produces:
  - `func PackDir(dir string, w io.Writer) error` — tar.gz of regular files and dirs under `dir`, relative paths, symlinks skipped.
  - `func UnpackTo(r io.Reader, dir string, maxBytes int64) error` — extracts a tar.gz into the existing `dir`.
  - `const maxArtifactBytes = 64 << 20`
  - `var ErrUnsafeArtifact = errors.New("unsafe entry in generated archive")`

- [ ] **Step 1: Write failing tests:** `TestPackUnpack_RoundTrip` (files + nested dir, modes 0o644/0o755 kept), `TestUnpack_RejectsTraversal` (entries `../evil`, `/abs`, `a/../../evil` → `errors.Is(err, ErrUnsafeArtifact)`, no file written outside `dir`), `TestUnpack_RejectsLinks` (symlink and hardlink entries → `ErrUnsafeArtifact`), `TestUnpack_SizeCap` (expands past `maxBytes` → error containing "too large"), `TestPack_SkipsSymlinks`.
- [ ] **Step 2:** Run `go test ./service -run 'Pack|Unpack'` — expected FAIL (undefined).
- [ ] **Step 3: Implement** both. Reject any entry whose path is not `filepath.IsLocal`, any type other than dir/regular file; count bytes across all entries.
- [ ] **Step 4:** Run the same command — expected PASS.
- [ ] **Step 5:** Commit `feat: safe tar.gz pack/unpack for generated workspaces`.

---

### Task 2: Google adapters (Cloud Run Jobs and GCS)

**Files:**
- Modify: `go.mod`, `go.sum` (`go get cloud.google.com/go/run cloud.google.com/go/storage`)
- Create: `service/gcp_job.go`, `service/gcp_job_test.go`, `service/gcs.go`, `service/gcs_test.go`

**Interfaces:**
- Produces:
  - `type JobState int` with `JobRunning, JobSucceeded, JobFailed, JobCancelled`.
  - `type JobRunner interface { Run(ctx context.Context, env map[string]string, timeout time.Duration) (execution string, err error); State(ctx context.Context, execution string) (JobState, error); Cancel(ctx context.Context, execution string) error }`
  - `func NewCloudRunJobs(ctx context.Context, jobName string) (*CloudRunJobs, error)` — wraps `run/apiv2` `JobsClient.RunJob` (with `RunJobRequest_Overrides`: container env, timeout, task count 1; the execution name comes from the operation metadata) and `ExecutionsClient.GetExecution` / `CancelExecution`.
  - `func executionState(e *runpb.Execution) JobState` — pure mapping from the execution's completion condition and counts; unexported, unit-tested.
  - `type ObjectStore interface { Put(ctx context.Context, bucket, object string, r io.Reader) error; Get(ctx context.Context, bucket, object string) (io.ReadCloser, error); Delete(ctx context.Context, bucket, object string) error }`
  - `var ErrObjectNotFound = errors.New("object not found")` (returned by `Get` and ignored by callers of `Delete`)
  - `func NewGCS(ctx context.Context) (*GCS, error)` wrapping `storage.Client`.
  - `func ParseGCSURI(uri string) (bucket, object string, err error)` — accepts `gs://bucket/path` with a non-empty object, rejects anything else.

- [ ] **Step 1: Write failing tests:** `TestExecutionState` (table: running, succeeded, failed, cancelled, using `runpb.Execution` values), `TestParseGCSURI` (valid, `http://x`, `gs://bucket`, empty), compile-time assertions `var _ JobRunner = (*CloudRunJobs)(nil)` and `var _ ObjectStore = (*GCS)(nil)`. Do not test the Google libraries themselves.
- [ ] **Step 2:** Run `go test ./service -run 'ExecutionState|ParseGCSURI'` — expected FAIL.
- [ ] **Step 3: Implement.** Read the current package docs for `run/apiv2` (`RunJob`, the returned operation's `Metadata()`, `GetExecution`, `CancelExecution`) and `storage` (`Writer`, `NewReader`, `ErrObjectNotExist`) and use them as documented; map `storage.ErrObjectNotExist` to `ErrObjectNotFound`.
- [ ] **Step 4:** Run the same command, then `go build ./...` — expected PASS.
- [ ] **Step 5:** Commit `feat: Cloud Run Jobs and GCS adapters`.

---

### Task 3: `CloudRunJobGenerator`

**Files:**
- Create: `service/cloudrun_job_generator.go`, `service/cloudrun_job_generator_test.go`

**Interfaces:**
- Consumes: `JobRunner`, `ObjectStore`, `ErrObjectNotFound` (Task 2), `UnpackTo`, `maxArtifactBytes` (Task 1), `GenerateRequest`, `GenerationError`, `projectIDRe`, `maxPromptLen`, `ErrInvalidProjectID`, `ErrInvalidPrompt` (existing, `service/claude.go`), `helper.NewID`.
- Produces:
  - `type JobGeneratorConfig struct { Bucket, WorkspaceRoot string; JobTimeout, PollEvery time.Duration }` (defaults: `/tmp/workspaces`, 22m, 5s).
  - `func NewCloudRunJobGenerator(jobs JobRunner, store ObjectStore, cfg JobGeneratorConfig) *CloudRunJobGenerator` implementing `CodeGenerator`.
  - `type JobResult struct { OK bool \`json:"ok"\`; Attempts int \`json:"attempts"\`; Output string \`json:"output"\` }` — the contract with the job (Task 4).
  - Object layout: `<projectID>/<attemptID>/workspace.tar.gz` and `<projectID>/<attemptID>/result.json`; job env names `PROJECT_ID`, `PROMPT`, `OUTPUT_URI` (`gs://<bucket>/<projectID>/<attemptID>`), and `BYOK_ANTHROPIC_API_KEY` only when `req.AnthropicAPIKey != ""`.

- [ ] **Step 1: Write failing tests** with fake `JobRunner` and in-memory `ObjectStore`: `TestGenerate_Success` (fake job "runs" by putting a tarball + `result.json{ok:true}`; returned dir contains the files; env passed has the four expected names and the key), `TestGenerate_NoKeyOmitsBYOKEnv`, `TestGenerate_InvalidInputStartsNoJob` (bad project id, empty prompt → `ErrInvalidProjectID` / `ErrInvalidPrompt`, fake `Run` never called), `TestGenerate_JobFailedWithResult` (state failed + `result.json{ok:false,attempts:3,output:"x"}` → `*GenerationError{Attempts:3,Output:"x"}`), `TestGenerate_JobFailedNoResult` (error text contains the execution name), `TestGenerate_FreshPrefixPerCall` (two calls use different `OUTPUT_URI`), `TestGenerate_CancelsExecutionOnContextCancel` (cancel ctx while state is running → fake `Cancel` called with a context whose `Err()` is nil), `TestCleanup_RemovesWorkspaceAndBucketObjects`.
- [ ] **Step 2:** Run `go test ./service -run 'TestGenerate_|TestCleanup_'` — expected FAIL.
- [ ] **Step 3: Implement** `GenerateAndTest` (validate → fresh `helper.NewID()` attempt id → `Run` → poll `State` every `PollEvery` until non-running or ctx done → read `result.json` → on success download and `UnpackTo` into `<WorkspaceRoot>/<projectID>` after removing any old one → return dir; remove the dir on any error after creation) and `Cleanup(projectID string) error` (local dir + `Delete` of `workspace.tar.gz` and `result.json` for the project's current attempt prefixes it created, ignoring `ErrObjectNotFound`, with its own 30s context).
- [ ] **Step 4:** Run again — expected PASS; also `go test -race ./service -run 'TestGenerate_'`.
- [ ] **Step 5:** Commit `feat: CloudRunJobGenerator`.

---

### Task 4: The `generate-job` entrypoint

**Files:**
- Create: `service/generate_job.go`, `service/generate_job_test.go`
- Modify: `main.go` (`main()`, before the DB connect at ~line 28)

**Interfaces:**
- Consumes: `Claude`, `ClaudeConfig`, `GenerateRequest`, `GenerationError`, `PackDir`, `ObjectStore`, `ParseGCSURI`, `JobResult` (Tasks 1-3).
- Produces: `func RunGenerateJob(ctx context.Context, getenv func(string) string, gen CodeGenerator, store ObjectStore) error` — reads `PROJECT_ID`, `PROMPT`, `OUTPUT_URI`, `BYOK_ANTHROPIC_API_KEY`; calls `gen.GenerateAndTest`; uploads `workspace.tar.gz` on success; always uploads `result.json`; returns the generation error so the process exits non-zero on failure. In `main.go`: `if os.Args[1] == "generate-job" { runGenerateJob(); return }` placed before `noDatabaseConfigured()` and any DB access; `runGenerateJob` builds `service.NewClaude(ClaudeConfig{APIKey: os.Getenv("ANTHROPIC_API_KEY"), OAuthToken: os.Getenv("CLAUDE_CODE_OAUTH_TOKEN")})` and `service.NewGCS(ctx)`.

- [ ] **Step 1: Write failing tests** with a fake `CodeGenerator` and in-memory store: `TestRunGenerateJob_UploadsTarballAndResult`, `TestRunGenerateJob_FailureUploadsResultAndReturnsError` (`*GenerationError` → result `{ok:false, attempts, output}`, no tarball, non-nil error), `TestRunGenerateJob_MissingEnv` (no `OUTPUT_URI` / bad scheme → error, nothing uploaded), `TestRunGenerateJob_PassesBYOKKeyAsRequestKey`.
- [ ] **Step 2:** Run `go test ./service -run RunGenerateJob` — expected FAIL.
- [ ] **Step 3: Implement** `RunGenerateJob` and the `main.go` hook; the job always uses `Claude`'s own workspace root.
- [ ] **Step 4:** Run again — expected PASS; `go build ./...`.
- [ ] **Step 5:** Commit `feat: generate-job subcommand for the Cloud Run Job`.

---

### Task 5: Wiring, config and setup doc

**Files:**
- Modify: `generator_conn.go` (`generatorKind`), `generator_conn_test.go`, `main.go` (generator selection ~line 163, `StartWorkers(tc, acts, 0)` ~line 196), `docs/temporal.md` (one line about the activity now polling a job)
- Create: `docs/cloud-run-job.md`

**Interfaces:**
- Consumes: `NewCloudRunJobs`, `NewGCS`, `NewCloudRunJobGenerator`, `JobGeneratorConfig` (Tasks 2-3).
- Produces: `generatorKind` returns `"cloudrun-job"` for `GENERATOR=cloudrun-job`, and errors with a message naming the missing variable when `GENERATE_JOB_NAME` or `GENERATE_BUCKET` is unset; invalid-value message now lists `claude, demo or cloudrun-job`.

- [ ] **Step 1: Write failing tests** in `generator_conn_test.go`: `TestGeneratorKind_CloudRunJob` (valid → "cloudrun-job", also valid with `templateMode=true`), `TestGeneratorKind_CloudRunJobNeedsJobAndBucket` (each missing var named in the error), existing cases still pass.
- [ ] **Step 2:** Run `go test . -run GeneratorKind` — expected FAIL.
- [ ] **Step 3: Implement** `generatorKind`, then in `serve()` add the `cloudrun-job` branch: `service.NewCloudRunJobGenerator(jobs, store, service.JobGeneratorConfig{Bucket: ..., JobTimeout: parse GENERATE_JOB_TIMEOUT})` with `jobs` from `service.NewCloudRunJobs(ctx, os.Getenv("GENERATE_JOB_NAME"))` and `store` from `service.NewGCS(ctx)`, and call `StartWorkers(tc, acts, n)` with `n = 10` for `cloudrun-job` and 0 (existing default) otherwise.
- [ ] **Step 4:** Write `docs/cloud-run-job.md`: gcloud commands to create the bucket (with a 1-day lifecycle rule), the job service account, the grant `roles/storage.objectCreator` on that bucket only, the job from the existing image with `--args=generate-job`, `--max-retries=0`, task timeout, env/secret for the platform credential (`ANTHROPIC_API_KEY` / `CLAUDE_CODE_OAUTH_TOKEN`), and the main app identity's rights (run the job with overrides, get/cancel executions, read + delete bucket objects; verify whether `roles/run.invoker` covers override-runs, else a small custom role). State that the Anthropic key is passed as an env override and visible to Cloud Run viewers, and list the later hardening (per-job secret, egress filtering).
- [ ] **Step 5:** Run `go build ./... && go vet ./... && go test ./...` — expected all PASS with no network. Confirm `grep -rn "ANTHROPIC\|BYOK" service/temporal_types.go` shows no credential field in any workflow input.
- [ ] **Step 6:** Commit `feat: GENERATOR=cloudrun-job wiring and setup doc`.

---

### Task 6: Live check (manual, needs a GCP project)

**Files:** none

- [ ] **Step 1:** Follow `docs/cloud-run-job.md` to create the bucket, service accounts and job in a test project.
- [ ] **Step 2:** Run `serve` with `GENERATOR=cloudrun-job`, create a project, and confirm: the execution appears in Cloud Run, the PR is opened, the bucket prefix is deleted afterwards, and the job's service account cannot list or read the bucket (`gcloud storage ls` as that account is denied).
- [ ] **Step 3:** Confirm in the Temporal UI that no API key appears in any workflow or activity payload (checklist item 6 in `docs/temporal.md`).
- [ ] **Step 3b:** Run the extended live checks listed at the end of section 5 of `docs/cloud-run-job.md` (audit log contents for RunJob, cancelled-execution mapping, SIGTERM failure result, cancelled Put leaves no object, override roles vs `roles/run.invoker`, `op.Metadata().Name`, objectCreator-only resumable upload and overwrite denial, `.git` tarball rejected, no route to the DB).
- [ ] **Step 4:** Report the results; do not tick checklist items that were not observed.
