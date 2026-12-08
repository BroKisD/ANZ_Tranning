# ANZ Training Project: Learning Guide

A plain-language walkthrough of what this project does and how it is built. It is written so you can learn it and then report on it to your manager.

How to read it: **Start with the cheat sheet right below**: it is organised by the questions your manager is likely to ask ("show me the unit test", "why this Docker image", "how do I see the Temporal logs") and tells you which file to open and which command to run. After that, section 0 gives you the big picture and a 2-minute talk track. Sections 1–5 cover your five topics (tests, Temporal, Docker, security, API), section 6 is the database, section 7 is the Makefile, section 8 is a glossary of terms to use in meetings, and section 9 lists likely manager questions with answers. **Section 10 is the engineering-design deep dive** (concurrency, idempotency per activity, WIF expiry, why redeploy is its own workflow), with worked examples (10.5) and file and line references for "show me the code" questions. Section 4.3 lists real security gaps, and section 1.3 explains the weak spots in testing. Know both before someone else points them out.

> Numbers in this file (coverage %, test counts) were measured on 2026-11-30 on branch `feat/temporal-cloud`, in an environment **without Docker**. See section 1.3 for what that means.

---

## Cheat sheet: "show me" questions from your manager

Your manager will probably ask you to **open the code and show it**. This part is organised by the question, with the exact file to open (line numbers are from branch `feat/temporal-cloud`, 2026-11-30; they will drift if files change) and the command to run. Details and explanations are in sections 1 to 7.

### Q1. "Where are the unit tests, and which library did you use?"

**Answer:** Tests sit next to the code as `*_test.go` files (35 files, 159 test functions). I use **only Go's standard library**: `testing` for tests and `net/http/httptest` to test HTTP handlers. There is no assertion library such as testify and no mock generator; I wrote small hand-made **fakes** instead. For database integration tests I use **testcontainers-go** (starts a real MySQL in Docker).

| Library | Used for | Evidence |
|---|---|---|
| `testing` (stdlib) | writing and running tests, `t.Run` subtests | imported by 33 of the 35 test files |
| `net/http/httptest` (stdlib) | calling handlers without a real network | `handler/*_test.go`, `helper/middlerware_test.go`, `service/github_test.go` |
| hand-written fakes | replace MySQL, GitHub, Temporal | `internal/testutil/memstore.go`, `service/fakes_test.go`, `fakeWorkflowClient` in `service/temporal_runner_test.go` |
| `testcontainers-go` v0.45.0 + `modules/mysql` | integration tests with a real MySQL (needs Docker) | `go.mod` lines 10-11; files with `//go:build integration` |
| testify | **not used.** It appears in `go.mod` only as `// indirect` (line 78) because testcontainers pulls it in | |

If he asks "why no testify?": the standard library is enough, fewer dependencies, and it is the Go community default. It would be a reasonable addition for shorter assertions.

**Files to open, in this order (simple to advanced):**

1. `crypto/aes_test.go:14` `TestCrypto_RoundTrip`: the simplest, encrypt then decrypt. Also `:37` wrong key / tampered data.
2. `helper/middlerware_test.go:11` `TestAPIKeyMiddleware`: a fake request through the API-key check.
3. `handler/project_test.go:113` `TestProjects_Create`: `httptest` + a fake runner and in-memory store. Also `:133` validation, `:220` approve.
4. `service/temporal_runner_test.go:69` `TestRunner_Start_StartsWorkflowWithProjectIDAsWorkflowID`: a fake Temporal client records what was asked.
5. `temporal_conn_test.go:30` and `:57`: Temporal Cloud settings, and "the error never contains the API key".

**Run it live:**
```bash
go test ./crypto/ -v               # one package, verbose, instant
go test ./handler/ -run TestProjects_Create -v    # a single test by name
make test                          # everything, with coverage per package
```

### Q2. "How do I see the test coverage?"

```bash
make test                                   # last column per package: "coverage: 75.1% of statements"
go test -coverprofile=coverage.out ./...    # write a coverage file
go tool cover -func=coverage.out | tail -1  # one number for the whole project (64.8% when I measured)
go tool cover -func=coverage.out            # per function
go tool cover -html=coverage.out            # opens a browser: green = executed, red = never executed
```
Say: **"Coverage is the percentage of statements the tests execute. Mine is 64.8% overall without the Docker-based database tests; handler 80%, service 75%, helper 96%, crypto 91%."** Then volunteer the weak spots (section 1.3): `main.go` wiring, the Temporal workflow function itself, and the database layer which needs Docker.

### Q3. "Show me the Dockerfile. Why this image? Is there a lighter one?"

**Open:** `Dockerfile` (31 lines) and `docker-compose.yml` (69 lines).

**Answer in three sentences:** "It is a two-stage build. Stage 1 uses `golang:1.26` (matches `go 1.26.0` in `go.mod`) only to compile a static binary. Stage 2 is `debian:12-slim` because the app **runs the `git` command at runtime** to clone and push generated code (`service/github.go:468`, `service/demo_generator.go:73`), so the final image needs git and CA certificates."

**Lighter options and the honest trade-off:** see section 3.4. Short version: **Alpine** is a realistic lighter swap (about 5 times smaller base, `apk add git ca-certificates`). **distroless / scratch** are even smaller but have no git, so they only work if git is removed from the app first.

### Q4. "How did you implement Temporal, and where do I see the logs?"

**Open these five places, in this order:**

| # | File | What to point at |
|---|---|---|
| 1 | `main.go:177` and `:189` | `client.Dial(...)` connects to Temporal; `service.StartWorkers(...)` starts the worker **inside the app** |
| 2 | `temporal_conn.go:19` | `temporalClientOptions`: reads `TEMPORAL_ADDRESS`, `TEMPORAL_NAMESPACE`, `TEMPORAL_API_KEY` (local vs Temporal Cloud) |
| 3 | `service/temporal_worker.go:20` | `StartWorkers`: two workers, queues `anz-projects` and `anz-generate` (generation capped at 2 at a time) |
| 4 | `service/project_workflow.go:116` | `ProjectWorkflow`: the workflow, step by step. `:206` `awaitApproval` (signal or 24 h timer). `:232` `waitForDeploy`. `:38`, `:50`, `:59` the retry rules |
| 5 | `service/activities.go` | the activities: the steps that really call GitHub, MySQL, deploy |
| 6 | `service/temporal_runner.go:36` | `execute` starts a workflow with **workflow ID = project ID**; `:59` `Approve` sends the signal |

**Answer:** "Each project is one Temporal workflow. The workflow is the plan (create repo, generate, wait for human approval, merge, wait for deploy result). Activities are the real work. Temporal stores every step, so if the app restarts the run continues, and I get retries, timeouts and a visible history without writing that myself."

**Where to see the logs, three places:**

| Where | Command / URL | What you see |
|---|---|---|
| Temporal Web UI | http://localhost:8233, search **Workflow ID = project ID**, open the **History** tab | every step, retries, signals, timers, errors |
| App logs | `make logs` or `docker compose logs -f app` | what the Go code printed |
| Temporal CLI | `docker compose exec temporal temporal workflow list --address localhost:7233` | the same data in the terminal |

Do the demo: `make up` -> create a project via the API (section 5) -> open the UI -> show the workflow waiting at the approval timer -> call approve -> show the signal in History.

### Q5. "Show me the Makefile."

**Open:** `Makefile` (93 lines). Run `make help`. Say: "It is a menu of shortcuts so every developer uses the same commands." Then run `make test` and `make vet`. The four groups to name: **build/run, quality (fmt, vet), tests (test, test-race, integration), Docker and migrations**. Full list in section 7. Be ready to say that CI calls `go` directly and does not use the Makefile.

### Q6. "How do you handle concurrency?"

**Answer:** "Four layers, each stops a different race. (1) **Temporal**: workflow ID = project ID, so a second run for the same project is refused (`temporal_runner.go:36`). (2) **Workflow code** is single-threaded and signals are queued, so there are no locks in it. (3) **MySQL compare-and-set**: `UpdateProjectIf(id, fromStatus, fields)` (`repository/store.go:118`) is one `UPDATE ... WHERE id=? AND status=?`, and only one writer can win. (4) **Worker limits**: generation is capped at 2 at a time (`temporal_worker.go:33`)." Details and the gaps: section 10.1.

### Q7. "Is the workflow idempotent? Even each activity and each small step?"

**Answer:** "Temporal runs activities **at-least-once**, so I made every activity safe to repeat. Most do *check, then act* or *set an absolute value*: CreateRepo looks up the repo on a 422, the merge treats 'already merged' as success, the PR is reused, git push is forced. One step is deliberately **not retried** (the claim), and one is not strictly idempotent (triggering a deploy, saved by a GitHub concurrency group). It is safe to repeat, not exactly-once." Step-by-step table: section 10.2.

### Q8. "Can the WIF (Workload Identity) setup expire before the deploy if it is done at the beginning?"

**Answer:** "No. The WIF pool, provider and IAM binding are **configuration with no expiry**. What is short-lived is the **token**, and it is created **at deploy time**, inside the deploy job, by `google-github-actions/auth` (`templates/deploy.yml.tmpl`). So a 24 h approval wait, or a redeploy months later, is fine. It breaks only if someone **changes** the setup (deletes the binding or provider, renames the repo, changes the allowed owners). The credential that really can expire is the user's **GitHub token**." Section 10.3.

### Q9. "Why is redeploy a separate workflow? Should it not be part of the main one?"

**Answer:** "By the time a redeploy is possible, the main workflow has **already finished** (status `success`, or `failed` after the merge). A manual redeploy can come days later, so the main workflow cannot just keep waiting, and it would also need a loop and `continue-as-new`. I use a second short workflow with the **same workflow ID**, so the webhook, the 'one run at a time' rule and the UI search all keep working, and they **share the same deploy-wait code** (`waitForDeploy`). It is a trade-off, and the alternative is a valid one." Section 10.4.

### Questions you should not be surprised by

- **"What is your coverage number?"** 64.8% overall, with the reasons above.
- **"Is the Temporal workflow tested?"** Not by automated tests. The activities and the runner are; the workflow itself is checked by an 8-step manual checklist (`docs/temporal.md`). Next step: Temporal's `testsuite` package.
- **"Where are the secrets?"** `.env` locally (git-ignored, not in the image), Secret Manager in production. See section 4, including the gaps.

---

## 0. Big picture

### What the product does

It is an **AI App Builder platform**. A user sends a text prompt ("build me a todo app"). The platform then:

1. Creates a **GitHub repository** for the user.
2. Generates the code (using **Claude**, or in demo mode by cloning a template repo) and opens a **Pull Request**.
3. **Waits for a human to approve** the PR.
4. **Merges** it, which triggers **GitHub Actions** in the generated repo to build and deploy the app to **Google Cloud Run**.
5. Reports the result (live URL or error) back to the platform.

This is a long process: minutes to an hour, with a human wait of up to 24 hours. That length is the reason Temporal exists in the project (section 2).

### Tech stack

| Layer | Technology | Why |
|---|---|---|
| Language | Go 1.26 | Single static binary, simple deploys |
| HTTP | Go standard library `net/http` (`ServeMux`) | No framework |
| Database | MySQL 8 via GORM, migrations via goose | Stores users, integrations, projects |
| Orchestration | Temporal (Go SDK) | Durable long-running workflows |
| Cloud | Google Cloud Run, Secret Manager, Artifact Registry, Cloud SQL | Hosting and secrets |
| CI/CD | GitHub Actions | Test, build image, deploy |
| Containers | Docker, Docker Compose | Local and production packaging |

### Code layout

```
main.go             entry point: commands "serve" and "migrate"
standalone.go       fallback tiny web page when no database is configured
temporal_conn.go    builds the Temporal connection from environment variables
handler/            HTTP layer: read request, validate, write response
service/            business logic + Temporal workflow/activities + GitHub/GCP/Claude clients
repository/         database access (the "Store")
model/              data structures (User, Project, UserIntegration) and error values
crypto/             AES-256-GCM encryption of stored credentials
helper/             API-key middleware, webhook secret derivation, validation, IDs
database/           DB connection + goose migrations (SQL files)
templates/          files written into generated repos (deploy workflow, service.yml)
internal/testutil/  in-memory fakes and DB helpers shared by tests
scripts/            render-service.py (CI), grant-platform-roles.sh, e2e script
docs/               Temporal guides, design specs, deploy setup
```

The layers call downward only: `handler -> service -> repository -> database`. A handler never touches SQL, and the repository never knows about HTTP. This is called **layered architecture** (or "separation of concerns").

### Two-minute talk track for your manager

> "The project is a Go backend that turns a prompt into a GitHub repo, a reviewed pull request and a deployed Cloud Run app. Because that takes a long time and includes a human approval, I run each project as a **Temporal workflow** so it survives restarts and has built-in retries and timeouts. The code is covered by about **160 unit and integration tests, ~65% statement coverage** overall (higher in handler/service/crypto/helper); CI runs vet, unit tests and integration tests on every PR. It ships as a **multi-stage Docker image** running as a non-root user, and is deployed to Cloud Run from GitHub Actions using **Workload Identity** (no long-lived cloud keys). User credentials are stored **AES-256-GCM encrypted**, and real secrets in production come from **Secret Manager**. There are 10 HTTP endpoints, all protected by an API key except the deploy webhook, which uses a per-project HMAC secret."

---

## 1. Unit tests and test coverage

### 1.1 What a "Go-convention" test is

Go has testing built in. You do not install a framework.

- A test file ends in `_test.go` and sits **next to the code it tests** (`crypto/aes.go` and `crypto/aes_test.go`).
- A test is a function named `TestSomething(t *testing.T)`.
- You fail a test with `t.Errorf(...)` (keep going) or `t.Fatalf(...)` (stop now).
- Run everything with `go test ./...`.
- **Subtests** use `t.Run("name", func(t *testing.T){...})`. This project uses them sparingly (8 places).

### 1.2 How tests are organized here

| Fact | Value |
|---|---|
| Test files | 35 (`*_test.go`) |
| Test functions | 159 |
| Test code vs production code | ~5,260 lines vs ~4,617 lines (more test code than real code) |
| Packages with tests | all 10 that have code |

Patterns you will see, with the terms to use:

1. **External test packages** (`package handler_test`, not `package handler`). Tests can only use the public API, exactly like a real caller. When a test needs a private function, `service/export_test.go` re-exports it (`var FailureMessage = failureMessage`). This is a standard Go trick.
2. **Interfaces + fakes (test doubles).** Handlers do not depend on the real database. They depend on small interfaces such as `ProjectStore` and `ProjectRunner`. Tests pass **fakes** instead:
   - `internal/testutil/memstore.go` is an in-memory store (a map instead of MySQL).
   - `service/fakes_test.go` has `fakeHost` (pretends to be GitHub) and similar.
   - `service/temporal_runner_test.go` has `fakeWorkflowClient`, which records "what would I have asked Temporal to do" without a Temporal server.
   - Compile-time checks like `var _ handler.ProjectStore = (*repository.Store)(nil)` guarantee that the real store still satisfies the interface the fake stands in for.
3. **`httptest`.** HTTP handlers are tested with Go's `net/http/httptest`: build a fake request, call the handler, inspect the status code and body. No real network.
4. **Build tags for integration tests.** Two files start with `//go:build integration`. They run only with `go test -tags=integration ./...` and use **testcontainers** to start a real MySQL in Docker. Plain `go test ./...` skips them.
5. **A live test** (`service/deploy_live_test.go`) exists for real GCP/GitHub calls and is opt-in (not part of normal runs).

### 1.3 Test coverage

**Coverage** = the percentage of code **statements** that were executed while the tests ran. It is measured by Go itself: `go test -cover ./...`.

Measured result (without Docker, so integration tests did not run):

| Package | Coverage | Comment |
|---|---|---|
| `helper` | 96.0% | middleware, secret derivation, validation |
| `crypto` | 90.6% | encryption |
| `handler` | 80.2% | all HTTP handlers |
| `service` | 75.1% | business logic, workflow activities, GitHub/GCP clients |
| `database` | 32.3% | rest needs a real MySQL |
| `internal/testutil` | 31.1% | test helpers, not product code |
| `main` (root) | 9.6% | `main()` wiring, hard to unit test |
| `repository` | 1.8% | **almost all of it is exercised only by the integration tests** |
| `model`, `templates` | no statements / n/a | data definitions |
| **Total** | **64.8%** | |

**Important caveat to say out loud:** `repository` and part of `database` look nearly untested here only because their tests need Docker (real MySQL) and Docker was not available when I measured. In CI (`ci-cd.yml`) the integration step does run them. The honest way to present it: *"unit coverage is 64.8%; the database layer is covered by Docker-based integration tests, which I should re-measure on a machine with Docker."*

#### Commands

```bash
make test                # go test -v -cover ./...        (unit tests + coverage %)
make test-race           # go test -race ./...            (detects data races between goroutines)
make integration         # go test -v -tags=integration ./...   (needs Docker)
make test-all            # both
make vet                 # go vet ./...                   (static analysis)

# See WHICH lines are not covered, in a browser:
go test -coverprofile=coverage.out ./...
go tool cover -html=coverage.out
go tool cover -func=coverage.out | sort -k3 -n | head    # least-covered functions first
```

Note: `coverage.out` and `bin/` are listed in `.dockerignore` but **not** in `.gitignore`, so delete `coverage.out` before committing (or add it to `.gitignore`).

#### What coverage does and does not tell you

- 80% coverage does **not** mean 80% bug-free. It only says 80% of lines ran. A test with no assertions still raises coverage.
- It is a good signal for finding **untested code**, not for proving **quality**.
- This project aims for meaningful assertions on behavior (status codes, state transitions, error mapping), not a number target. See `docs/superpowers/specs/2026-11-26-unit-test-coverage-design.md` for the original reasoning.

#### The big exception: the Temporal workflow has no automated test

`docs/temporal.md` states it directly: *"The workflow itself has no automated tests (ordering, timers and signals are checked by running it)."* The **activities** (the steps) are unit tested, and the **runner** (the code that starts and signals workflows) is unit tested with a fake client. But the workflow function itself (`ProjectWorkflow`: order of steps, the 24h timer, signals) is verified by a manual checklist of 8 items in `docs/temporal.md`. Temporal provides a test environment for this (`go.temporal.io/sdk/testsuite`), and it is **not used yet**. That is the single best improvement to propose.

### 1.4 CI: what runs automatically

`.github/workflows/ci-cd.yml`, on every push to `main` and every pull request:

1. `go vet ./...` (static checks)
2. `go test -v ./...` (unit tests)
3. `go test -v -tags=integration ./...` (integration tests, MySQL in Docker)
4. `docker build` (does the image still build?)
5. Only on `main`: push image, render `service.yml`, deploy to Cloud Run.

So a PR cannot show green unless tests pass and the image builds.

---

## 2. Temporal implementation

### 2.1 The problem Temporal solves

Without Temporal, a long job is a goroutine in your server. If the server restarts or crashes, the job is lost. You must hand-write retries, timers, "waiting for approval" state and recovery. The git history shows the project used to work like this ("the old in-process semaphore", "the old DeployWatchdog").

**Temporal** is a **durable execution** engine. You write the process as ordinary Go code (a **workflow**). Temporal records every step in a database (the **event history**), so if the worker dies, another worker **replays** the history and continues exactly where it stopped.

### 2.2 Vocabulary

| Term | Meaning in this project |
|---|---|
| **Workflow** | The orchestration function. `ProjectWorkflow` and `RedeployWorkflow` in `service/project_workflow.go`. Must be **deterministic**: no `time.Now`, no I/O, no random. |
| **Activity** | A single step that does real work or I/O: call GitHub, write MySQL, deploy. Methods on `Activities` in `service/activities.go`. Can fail and be retried. |
| **Worker** | A process that polls Temporal for work and runs workflows/activities. Here the **app itself hosts the worker** (`service.StartWorkers` in `main.go`). |
| **Task queue** | A named queue workers listen to. Two: `anz-projects` and `anz-generate`. |
| **Signal** | A message sent into a running workflow from outside. `approve`, `deploy-progress`, `deploy-result`. |
| **Namespace** | An isolated area inside a Temporal server. Local: `default`. |
| **Workflow ID** | Unique name of a run. **Here it equals the project ID**, which also prevents two runs for one project. |
| **Event history** | The recorded list of everything that happened in a run. This is what you see in the UI. |
| **Retry policy** | Rules for retrying a failed activity (attempts, backoff). |
| **Heartbeat** | An activity telling Temporal "I'm still alive" during long work. |
| **Human-in-the-loop (HITL)** | The workflow pauses until a person acts (the approval gate). |

### 2.3 The flow of one project

```
POST /api/projects
   |  stores project row (status = pending), starts workflow with ID = project ID, returns 202
   v
ProjectWorkflow
  1. ClaimProject            compare-and-set in MySQL: pending -> generating (so only one run owns it)
  2. PrepareAndCreateRepo    create the GitHub repo (and GCP setup in deploy mode)
  3. GenerateAndOpenPR       on queue "anz-generate": generate code, run tests, push, open PR
  4. UpdateProject           status = waiting_for_approval, store pr_url
  5. awaitApproval           PAUSE: wait for signal "approve" OR 24h timer  <-- human-in-the-loop
  6. MergePR                 merge to main; GitHub Actions in that repo now builds + deploys
  7. waitForDeploy           wait for signals "deploy-progress"/"deploy-result" from the webhook
                             (inactivity timer: DEPLOY_TIMEOUT; each progress signal resets it)
  any failure -> markFailed  records error_message in MySQL
```

`RedeployWorkflow` is the short version: claim, trigger deploy, wait for the result.

### 2.4 Design decisions worth knowing (and saying)

- **Two task queues.** `anz-generate` has concurrency capped at 2 (`MaxConcurrentActivityExecutionSize`) because code generation is heavy and costs money; light GitHub/MySQL steps run on `anz-projects` freely.
- **Different retry policies per kind of step** (`project_workflow.go`):
  - *light* activities: 3 attempts, exponential backoff 2s -> 30s;
  - *claim* activities: **1 attempt only**, because a retry after a lost response would see the state already changed and wrongly say "owned by another run";
  - *generate*: 60 min timeout, 2 attempts, heartbeat each minute;
  - *watch deploy*: 3 attempts, safe to repeat.
- **No secrets in workflow history.** Activity inputs carry only IDs and flags. Each activity loads and decrypts credentials itself, inside the worker. Manual checklist item 6 confirms the GitHub token never appears in the Temporal UI.
- **MySQL is still the read model.** `GET /api/projects/{id}` reads MySQL, not Temporal. The workflow updates MySQL as it goes. Temporal is the engine, MySQL is what the API shows.
- **Idempotent activities.** Re-running "create repo" or "merge PR" after a crash does not fail with "already exists" (fixed in commit `1dd0bc8`).
- **Graceful shutdown.** On SIGTERM the server stops accepting requests and the worker drains for up to 30 s. Runs that were interrupted resume on the next start.
- **Failure messages are cleaned** (`failureMessage`): Temporal's wrapper text is stripped, timeouts get friendly messages.

### 2.5 Running Temporal and seeing logs and the UI

Locally (self-hosted dev server inside Docker Compose):

```bash
make up                          # starts mysql, temporal, app
```

| What | Where |
|---|---|
| **Temporal Web UI** | http://localhost:8233 (namespace `default`) |
| Temporal gRPC (what the app connects to) | `localhost:7233` (inside compose: `temporal:7233`) |
| The app API | http://localhost:9090 (compose maps 9090 -> 8080) |

There are **three places to look** and they show different things. Knowing which to open is the key skill:

**A. Temporal Web UI (what happened in the workflow)**
1. Open http://localhost:8233 -> **Workflows**.
2. Search by **Workflow ID = your project ID** (the `id` returned by `POST /api/projects`).
3. Open the run. The **History** tab is the event list (WorkflowExecutionStarted, ActivityTaskScheduled, ActivityTaskCompleted, SignalReceived, TimerStarted...). Toggle **Compact / Timeline / Full JSON** views.
4. A failed activity shows the error, attempt number and stack trace. A waiting run shows a pending timer or pending activity.
5. The **Pending Activities** section shows retries in progress.
6. **Workers** / task queue view: click the task queue (`anz-projects`) to confirm a worker is polling. No worker = workflows stuck "Running" with nothing happening.

**B. Application logs (what the Go code printed, including errors inside activities)**

```bash
make logs                          # = docker compose logs -f   (all services)
docker compose logs -f app         # only the app
docker compose logs -f temporal    # only the Temporal server
```

Match the two views by the **project ID**; log lines such as `record failure`, `webhook signal ... for <id>` include it.

**C. Temporal CLI (same data as the UI, from the terminal)**

The compose image already contains the `temporal` CLI:

```bash
docker compose exec temporal temporal workflow list --address localhost:7233
docker compose exec temporal temporal workflow show --workflow-id <project-id> --address localhost:7233
docker compose exec temporal temporal workflow describe --workflow-id <project-id> --address localhost:7233
# send the approval signal by hand (same as the API's approve):
docker compose exec temporal temporal workflow signal --workflow-id <project-id> --name approve --address localhost:7233
```

Use `temporal workflow --help` to confirm flags for your CLI version.

**Debugging recipe: "my project is stuck"**
1. `GET /api/projects/{id}` -> note `status` and `current_step`.
2. UI -> that workflow ID. Is it **Running**, **Failed** or **Completed**?
3. If Running with a **pending timer**: it is waiting (approval 24h, or deploy inactivity). If `waiting_for_approval`, call approve.
4. If Running with a **pending activity and attempt > 1**: it is retrying; read the last failure in the UI and the matching line in `docker compose logs app`.
5. If nothing is pending and nothing progresses: check that the worker is polling the task queue.

### 2.6 Temporal Cloud (production on Cloud Run)

Cloud Run cannot run the Temporal dev server, so production connects to **Temporal Cloud**. The change is configuration only (`temporal_conn.go`, `docs/temporal-cloud.md`):

| Variable | Local | Cloud |
|---|---|---|
| `TEMPORAL_ADDRESS` | unset or `temporal:7233` | `<region>.<cloud>.api.temporal.io:7233` |
| `TEMPORAL_NAMESPACE` | unset (`default`) | `<namespace>.<account id>` |
| `TEMPORAL_API_KEY` | unset (plain gRPC) | set -> **turns on TLS 1.2+ and API-key auth** |

- Setting only the API key is refused at startup with a message saying what is missing. The key is never put in an error message (and it has a unit test, `temporal_conn_test.go`).
- The Cloud UI is **Temporal Cloud's website**, not localhost:8233. Same screens, your namespace.
- `scripts/render-service.py` forces **minScale = 1** and CPU always allocated, because the worker lives in the app and must keep polling between requests. Your current uncommitted `service.yml` edit (`minScale: "0"` -> `"1"`) matches this. Note that CI overwrites it anyway.
- `docs/temporal-cloud.md` says plainly: *"Not verified: this was written without access to a Temporal Cloud account or GCP."* Do not claim it has been proven in production.

---

## 3. Dockerfile and Docker Compose

### 3.1 Dockerfile (two stages)

```dockerfile
# BUILD stage: golang:1.26, has the compiler (big image)
FROM golang:1.26 AS builder
COPY go.mod go.sum ./ ; RUN go mod download     # 1) deps first -> cached layer
COPY . . ; RUN CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /app .

# RUNTIME stage: debian:12-slim, small
FROM debian:12-slim
RUN apt-get install git ca-certificates ... && useradd --system --uid 10001 app
COPY --from=builder /app /app
USER app
EXPOSE 8080
ENTRYPOINT ["/app"]
CMD ["serve"]
```

Terms and reasons:
- **Multi-stage build**: compile in a heavy image, ship only the binary in a light one. Smaller and fewer tools for an attacker.
- **Layer caching**: copying `go.mod`/`go.sum` and downloading dependencies *before* copying the source means dependencies are re-downloaded only when they change.
- **`CGO_ENABLED=0`**: fully static binary with no C library dependency.
- **`-ldflags="-s -w"`**: strips debug info, smaller binary.
- **`git` in the runtime image**: the app really runs `git clone` and `git push` to produce generated repos. `ca-certificates` is needed for HTTPS to GitHub and Google.
- **Non-root user** (`uid 10001`): if the app is compromised, it has no root rights in the container.
- **`ENTRYPOINT` + `CMD`**: the binary is fixed, the default argument `serve` can be overridden (`docker run image migrate status`).
- `.dockerignore` keeps `.git`, `.env`, `*.md`, compose files and test binaries out of the build context, so **`.env` never gets copied into the image**.

### 3.2 docker-compose.yml (3 services)

| Service | Image | Ports (host -> container) | Notes |
|---|---|---|---|
| `db` | `mysql:8.0` | 6868 -> 3306 | Named volume `mysql_data` keeps data; healthcheck uses `mysqladmin ping` |
| `temporal` | `temporalio/temporal:1.10.1` | 7233 (gRPC), 8233 (Web UI) | Runs `server start-dev` with SQLite file on volume `temporal_data` |
| `app` | built from `./Dockerfile` | 9090 -> 8080 | Gets config from environment, `TEMPORAL_ADDRESS: temporal:7233` |

Key concepts:
- **`depends_on` with `condition: service_healthy`**: `app` starts only after MySQL and Temporal pass their healthchecks, which avoids "connection refused" at boot.
- **Service name = hostname**: inside the compose network the app reaches MySQL at host `db` and Temporal at `temporal`.
- **Volumes** persist data across `docker compose down` (use `down -v` to wipe).
- **`${VAR}` / `${VAR:-}`**: values come from your `.env` file; `:-` means "empty if not set".
- **Port mapping** is `HOST:CONTAINER`. The container always listens on 8080; you hit it on 9090.

Caveats to be honest about:
- The Temporal service runs as `user: "0:0"` (root) with a comment "training setup only". Do not describe it as production-ready.
- `start-dev` is a single-process development server with a file database; it is not highly available.
- `ANTHROPIC_API_KEY` and `WEBHOOK_*` pass through compose as plain env vars. Fine for local, not for production (production uses Secret Manager, see section 4).

### 3.3 Commands

```bash
make docker-build     # docker build -t anz-training .
make up               # docker compose up --build   (foreground)
make down             # stop
make logs             # follow logs
```

### 3.4 Why this image, and are there lighter ones?

**Builder: `golang:1.26`.** The Go version must match `go 1.26.0` in `go.mod`. This stage is thrown away, so its large size (it contains the whole Go toolchain) never reaches production. A `golang:1.26-alpine` builder would also work and download faster, but it makes no difference to the final image.

**Runtime: `debian:12-slim`.** Chosen because the running app needs things a bare image does not have:

- the **`git` program**: the app shells out to it (`service/github.go:468`, `service/demo_generator.go:73`) to clone the template and push generated code;
- **CA certificates**: for HTTPS to GitHub, Google and Temporal Cloud;
- a normal Linux with a shell and package manager, which makes debugging inside the container easy (`docker exec -it ... sh`).

The Go binary itself is fully static (`CGO_ENABLED=0`), so it does **not** need glibc. That is why lighter images are possible.

| Runtime image | Approx. base size* | Has git? | Verdict for this project |
|---|---|---|---|
| `debian:12-slim` (current) | ~75 MB | via `apt-get` | Works, familiar, biggest of these |
| `alpine` | ~7 MB | `apk add git ca-certificates` | **Best realistic upgrade.** Static binary runs fine. Small risk: musl instead of glibc matters only for CGO programs and for some `git` edge cases; test a full demo run |
| `gcr.io/distroless/static` | ~2 MB | no, no shell, no package manager | Only if `git` is removed from the app (for example with the `go-git` library or the GitHub API). Smallest attack surface, hardest to debug |
| `scratch` | 0 MB | no | Same as distroless but you must copy CA certificates yourself. Not practical here |

\*Rough public figures, not measured by me. Measure the real result with `docker build -t anz-training .` then `docker images anz-training`, and compare before and after a change.

What lighter buys you: faster pull and cold start on Cloud Run, lower storage cost, fewer packages to patch (smaller attack surface). It does not change how the app behaves.

**Other honest remarks about the current Dockerfile:**
- `debian:12-slim` and `golang:1.26` are **floating tags** (they change over time). Pinning by digest (`@sha256:...`) gives reproducible builds.
- There is no `HEALTHCHECK` (Cloud Run does its own checks, so it is not needed there).
- The runtime image contains only `git` and CA certificates. The default mode of the app (real Claude generation) runs the **`claude` CLI** (`service/claude.go:46`, binary name `claude`), which is **not installed** in this image. So this image is for the demo and deploy modes that clone a template, which is what Cloud Run uses. Do not claim the container does real AI generation without checking this first.

### 3.5 Cloud Run deployment (`service.yml`)

`service.yml` is a Knative-style Cloud Run service definition. Points to know:
- `minScale: 1`, `maxScale: 1`: exactly one always-on instance (needed for the in-app Temporal worker).
- `cloudsql-instances`: Cloud Run connects to **Cloud SQL** through a Unix socket (`DB_SOCKET_DIR`), not an IP.
- `containerConcurrency: 80`, 1 CPU, 512 Mi, 300 s request timeout.
- Secrets are referenced with `secretKeyRef` (Secret Manager). Values are not in the file.

---

## 4. Security (secrets and keys)

### 4.1 Inventory: every secret, what it is for, where it lives

| Secret | Purpose | Local | Production |
|---|---|---|---|
| `API_KEY` | Protects the API (header `x-api-key`) | `.env` | Secret Manager |
| `DB_PASSWORD` (+ user/name) | MySQL login | `.env` | Secret Manager |
| `ENCRYPTION_MASTER_KEY` | Master key (32 bytes) for encrypting users' stored credentials | `.env` | Secret Manager (added by `render-service.py`) |
| `WEBHOOK_SECRET` | Root secret for deploy-webhook authentication | env | env (only if webhook mode) |
| `ANTHROPIC_API_KEY` | Claude API | env | n/a in demo/deploy mode (template clone) |
| `TEMPORAL_API_KEY` | Temporal Cloud login | unset | Secret Manager |
| `GITHUB_TOKEN` | Used in `.env` for live tests only | `.env` | not used; each user's own token is stored encrypted |
| Users' GitHub token (PAT) | Create repos/PRs on the user's behalf | n/a | **AES-256-GCM encrypted in MySQL** |

### 4.2 Mechanisms (what is actually implemented)

1. **API key on every `/api/*` route, plus `/users`** (`helper/middlerware.go`). Missing or wrong `x-api-key` returns 401.
   - Gap: it uses `!=` for comparison, which is not constant-time (the webhook does use constant-time; see 3 below). Low risk but a fair review comment.
2. **Encryption at rest** (`crypto/aes.go`): **AES-256-GCM**.
   - Key: 32 bytes, accepted as 64 hex chars or base64.
   - Each encryption uses a **fresh random nonce** (stored with the ciphertext). Result is `base64(nonce || ciphertext || tag)`.
   - GCM is **authenticated encryption**: tampered data or a wrong key fails to decrypt (`ErrInvalidCiphertext`) instead of returning garbage.
   - Stored in `user_integrations.encrypted_credentials`; the Go field is tagged `json:"-"` so it can never leak through an API response. `User.PasswordHash` is also `json:"-"`.
3. **Per-project webhook secret** (`helper/webhook.go`): `HMAC-SHA256(rootSecret, "deploy-webhook:" + projectID)`.
   - The derived secret is what gets written into a project's (user-readable) GitHub workflow file. It can authenticate **only that project**. The root secret never leaves the server.
   - The webhook handler authenticates **before** touching the database, compares in **constant time** (`crypto/subtle`, hashing both sides first so length does not leak), and rejects bad `live_url` values (must be valid https).
4. **Secret Manager** for production values (`service.yml` uses `secretKeyRef`; `render-service.py` adds `ENCRYPTION_MASTER_KEY` and `TEMPORAL_API_KEY` as references, never copying values, and prints only names).
5. **Workload Identity Federation (WIF)** for CI/CD: GitHub Actions authenticates to Google Cloud with short-lived tokens through OIDC (`id-token: write` in the workflow). **No service-account JSON key file exists anywhere.** This is the modern best practice; say it.
6. **No secrets in Temporal history**: activity inputs hold IDs only (section 2.4).
7. **Request hardening**: `http.MaxBytesReader` caps bodies (64 KB), name and prompt length limits, `ReadHeaderTimeout: 10s` on the server (protects against slow-header attacks), 500 errors return a generic `"internal error"` while details go only to the server log.
8. **Container**: non-root user, `.dockerignore` excludes `.env`.
9. **Isolation between users**: `GET /api/projects/{id}` returns **404** (not 403) for another user's project, so it does not reveal that the ID exists.
10. **TLS** to Temporal Cloud (min TLS 1.2) when an API key is set.

### 4.3 Real gaps you should know about (say them first, before someone finds them)

- **Identity is a header.** The API trusts `X-User-ID`. The code comment says *"Only safe behind the API-key middleware until real user auth exists."* There is one shared `API_KEY` for all callers; anyone holding it can act as any user. Real per-user authentication (JWT/OAuth/sessions) is not built. `users.password_hash` exists in the schema but there is no login endpoint.
- **`.env` was committed once.** Commit `76de247` ("Initial commit") added a `.env` with 5 DB settings; `5c1dcb8` removed it. It is gone from the current tree and is now git-ignored, but **it is still readable in git history of a public-looking GitHub repo** (`origin` = GitHub). If those values were ever real, **rotate the DB password**. (I only looked at key names, not values.)
- **Your local `.env` has a real-looking `GITHUB_TOKEN`, `API_KEY` and `ENCRYPTION_MASTER_KEY`.** It is ignored by git and excluded from Docker images, which is correct. Just never paste it into chats or tickets, and never commit it.
- **Losing or rotating `ENCRYPTION_MASTER_KEY` makes all stored credentials undecryptable.** There is no key versioning or rotation mechanism. Back it up in Secret Manager.
- **`service.yml` is committed with the real project ID, Cloud SQL instance name and service account email.** Those are identifiers, not secrets, but they are not meant to be public. Mention it if the repo is public.
- **No rate limiting** on any endpoint.
- **MySQL is published on host port 6868 with the same password for root and the app user** in compose. Local-only convenience.

---

## 5. HTTP API reference

Base URL locally: `http://localhost:9090` (compose) or `http://localhost:8080` (`make run`).

**Auth:** all routes except `/api/webhooks/github` require header `x-api-key: <API_KEY>`. Routes that act on behalf of a user also require `X-User-ID: <user id>`. Missing either gives **401**.

| # | Method | Path | Auth | Purpose | Success | Common errors |
|---|---|---|---|---|---|---|
| 1 | POST | `/users` | API key | Create a user `{email, name}` | 201 + user | 400 bad JSON, 409 email taken, 422 validation |
| 2 | GET | `/users?email=` | API key | Find a user by email | 200 | 400 no email, 404 |
| 3 | POST | `/api/integrations/github` | API key + `X-User-ID` | Save the user's GitHub PAT (validated against GitHub, then stored encrypted) | 200 + `{provider, configured, owner}` | 422 token missing/rejected by GitHub, owner required |
| 4 | POST | `/api/integrations` | API key + `X-User-ID` | Save a GCP integration (`project_id, region, wif_provider, service_account`, optional BYOK Anthropic key) | 200 + `{provider, configured, byok}` | 422 required fields / BYOK disabled, 502 secret store failed |
| 5 | GET | `/api/integrations` | API key + `X-User-ID` | List the user's integrations (never returns the credentials) | 200 | 401 |
| 6 | POST | `/api/projects` | API key + `X-User-ID` | Create a project `{name, prompt}` and start its workflow | **202 Accepted** | 422 name (max 100) / prompt (max 10000) / integration not configured, 400 bad JSON |
| 7 | GET | `/api/projects/{id}` | API key + `X-User-ID` | Project status: `status`, `current_step`, `repo_url`, `pr_url`, `live_url`, `error_message` | 200 | 404 (also for another user's project) |
| 8 | POST | `/api/projects/{id}/approve` | API key + `X-User-ID` | Release the approval gate (sends the `approve` signal) | 202 | 404, 409 not waiting / run no longer active |
| 9 | POST | `/api/projects/{id}/deploy` | API key + `X-User-ID` | Manual redeploy of an already-merged project | 202 | 404, 409 cannot deploy in current state / already running |
| 10 | POST | `/api/webhooks/github` | **`X-Webhook-Secret`** (per-project HMAC), no API key | Called by the generated repo's GitHub Actions with `{project_id, step}` progress or `{project_id, status: success/failed, live_url / error_message}` | 2xx (success path not checked in detail) | 400 bad payload / non-https live_url, 401 bad secret |

Routes 8, 9 and 10 only exist in some modes: webhook (10) is registered only when a webhook is configured (not in repo-only or demo mode, and not in "polling" deploy mode).

**Other commands (not HTTP):**
```bash
go run . serve                # start the API + Temporal worker
go run . migrate up|status|down-to <version>     # same as make migrate-up etc.
```
With no database configured, `serve` starts "standalone" mode: `GET /` (HTML page) and `GET /healthz` returning `ok`. This is what a generated app shows when it is a clone of this repo.

### Example session

```bash
export H='-H x-api-key:YOUR_KEY'

# 1. user
curl -s $H -X POST localhost:9090/users -d '{"email":"a@b.com","name":"A"}'
# 2. GitHub token for that user
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/integrations/github \
     -d '{"token":"ghp_xxx"}'
# 3. project (returns 202 + id)
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/projects \
     -d '{"name":"todo","prompt":"a simple todo app"}'
# 4. poll status
curl -s $H -H 'X-User-ID: <user-id>' localhost:9090/api/projects/<project-id>
# 5. approve when status = waiting_for_approval
curl -s $H -H 'X-User-ID: <user-id>' -X POST localhost:9090/api/projects/<project-id>/approve
```
`scripts/test-server.sh` (`make e2e`) runs this kind of flow against a deployed server.

### Status values

`pending -> generating -> waiting_for_approval -> deploying -> success | failed`
and `current_step`: `initializing, repo_created, tests_passed, merging, merged, building, testing, deploying`.

### Run modes (decided by env vars in `main.go`)

| Mode | Trigger | Behavior |
|---|---|---|
| repo-only | `REPO_ONLY=true` | Stops after the GitHub repo is created |
| demo | `DEMO_TEMPLATE_REPO` set | Clones a template instead of calling Claude, mocked tests, PR + merge, no deployment |
| deploy | `DEMO_TEMPLATE_REPO` + `GCP_PROJECT_ID` | Demo flow plus a real Cloud Run deployment |
| default | none | Real Claude generation + the user's own GCP integration |

---

## 6. Database

Three tables created by goose migrations in `database/migrations/` (versioned SQL with `Up` and `Down`):

- `users` (id, name, unique email, password_hash)
- `user_integrations` (user_id -> users, provider `github|gcp`, `encrypted_credentials`; unique per user+provider; `ON DELETE CASCADE`)
- `projects` (owner_id -> users, prompt, status, current_step, repo/PR/live URLs, error_message; index on owner+status)

`serve` runs `MigrateUp` automatically at start. **Compare-and-set** updates (`UpdateProjectIf(id, fromStatus, fields)`) are used so two actors (the workflow and the webhook) cannot overwrite each other's results. This is the concurrency control of the project.

---

## 7. Makefile

### 7.1 What a Makefile is (and why this project has one)

`make` is a classic build tool. A **Makefile** is a file of named shortcuts (**targets**), each with the shell commands to run. In this project it is not used to compile in the C sense. It is a **command menu**: instead of remembering `go test -v -tags=integration ./...`, you type `make integration`.

Benefits to name: one standard entry point for every developer, fewer typos, self-documenting (`make help`), and the same commands for everyone.

Run `make help` to list everything. (The help text is typed by hand in the file, so if someone adds a target and forgets to update it, it goes stale. That is a fair small review comment.)

### 7.2 Syntax you need to recognise

| In the file | Meaning |
|---|---|
| `GO := go` | A variable. Used as `$(GO)`. Lets you swap the Go binary (`make test GO=go1.26`). |
| `VERSION ?=` | `?=` means "set only if not already given". You pass it on the command line: `make migrate-down VERSION=1793900001000`. |
| `.PHONY: build test ...` | Tells make these names are **commands, not files**. Without it, a file called `test` would make `make test` say "up to date" and do nothing. |
| `@echo ...` | A leading `@` hides the command itself and prints only its output. |
| `$$(...)` / `$${GOOS:-linux}` | `$$` is an escaped `$`, so the shell (not make) sees it. `${GOOS:-linux}` = "use `GOOS` if set, else `linux`". |
| `\` at line end | Continues the command on the next line. |
| Lines must start with a **tab**, not spaces | Classic Makefile gotcha. |

### 7.3 Every target, grouped

**Build and housekeeping**

| Target | Runs | Notes |
|---|---|---|
| `make build` | `CGO_ENABLED=0 go build -ldflags="-s -w" -o bin/anz-training .` | Same static-binary flags as the Dockerfile. `GOOS` defaults to `linux`, override for your laptop (`GOOS=darwin make build`). |
| `make clean` | deletes the built binary, then the empty `bin/` folder | The folder removal ends in `|| true` so it does not fail if the folder is not empty. |
| `make deps` | `go mod download` then `go mod tidy` | Downloads dependencies and removes unused ones from `go.mod`/`go.sum`. |
| `make run` | `go run . serve` | Starts the API **and the Temporal worker** locally. Needs a database and Temporal reachable and a `.env`. |

**Code quality**

| Target | Runs | Notes |
|---|---|---|
| `make fmt` | `gofmt -w` on every `.go` file | **Rewrites** files to the standard Go style. |
| `make fmt-check` | `gofmt -l`, fails if any file is unformatted | Read-only check, meant for CI-style gating. |
| `make vet` | `go vet ./...` | Static analysis for suspicious code. |

**Tests** (details in section 1)

| Target | Runs | Notes |
|---|---|---|
| `make test` | `go test -v -cover ./...` | Unit tests + coverage %. |
| `make test-race` | `go test -race ./...` | Race detector (slower, finds concurrency bugs). |
| `make integration` | `go test -v -tags=integration ./...` | **Needs Docker** (testcontainers starts MySQL). |
| `make test-all` | `test` then `integration` | A target can depend on other targets; they run first, in order. |

**Database migrations** (goose, via the app binary)

| Target | Runs |
|---|---|
| `make migrate-up` | `go run . migrate up` |
| `make migrate-status` | `go run . migrate status` |
| `make migrate-down VERSION=<n>` | `go run . migrate down-to <n>`. Refuses to run without `VERSION` (prints the usage and exits with an error). This guard stops an accidental rollback of everything. |

**Docker**

| Target | Runs |
|---|---|
| `make docker-build` | `docker build -t anz-training .` |
| `make up` | `docker compose up --build` (MySQL + Temporal + app, foreground) |
| `make down` | `docker compose down` (keeps volumes) |
| `make logs` | `docker compose logs -f` |

**End to end**

| Target | Runs | Notes |
|---|---|---|
| `make e2e` | `./scripts/test-server.sh` | Drives a **deployed** server: creates a user, connects a GitHub token, creates and approves a project, follows the deploy, fetches the live URL. Needs `curl` and `jq`; reads `PLATFORM_URL`, `API_KEY`, `GITHUB_TOKEN` from the git-ignored `scripts/test-server.env`. It creates real repos and deploys, so it is not a unit test. |

### 7.4 Typical workflows to be able to describe

```bash
# first-time local setup, everything in Docker
# (there is no .env.example in this repo: create .env with DB_*, API_KEY, ENCRYPTION_MASTER_KEY)
make up                # then open http://localhost:8233 for Temporal, API on :9090

# develop without Docker for the app, but with DB + Temporal containers
docker compose up -d db temporal
make migrate-up && make run

# before opening a PR
make fmt && make vet && make test

# before merging something that touches the database
make test-all          # needs Docker
```

### 7.5 Things to say honestly if asked

- **CI does not use the Makefile.** `.github/workflows/ci-cd.yml` calls `go vet` and `go test` directly. The Makefile is for developers; the two lists of commands could drift apart.
- **`make fmt-check` and `make test-race` are not run in CI.** Only `go vet`, unit tests and integration tests are.
- `make test` uses `-v` (verbose), so output is long. Use `go test -cover ./...` for the summary table.
- A missing `.env` shows up as a database connection error, not a Makefile error, because the app does the `.env` loading itself.
- There is no `make lint` (no `golangci-lint`) and no `make coverage` target. A `coverage` target running `go test -coverprofile=coverage.out ./... && go tool cover -html=coverage.out` would be a quick, useful addition.

---

## 8. Glossary: terms to use with your manager

| Say this | Meaning |
|---|---|
| **Durable execution** | A process that survives crashes because progress is persisted (Temporal). |
| **Orchestration** vs **choreography** | One coordinator controls the steps (our workflow) vs services react to each other's events. We use orchestration. |
| **Idempotent** | Doing it twice has the same effect as once. Needed because retries happen. |
| **Deterministic workflow** | Workflow code that replays identically; no clock/random/I/O inside it. |
| **Replay** | Temporal rebuilding workflow state by re-running code against recorded history. |
| **At-least-once** execution | An activity may run more than once, so it must be idempotent. |
| **Compare-and-set (optimistic concurrency)** | Update only if the current state is what I expect. Prevents races. |
| **Human-in-the-loop (HITL)** | A workflow gate requiring a person's decision. |
| **Backoff / exponential backoff** | Waiting longer between each retry (2s, 4s, 8s...). |
| **Heartbeat** | Long task reporting it is still alive. |
| **Test double / fake / mock** | A stand-in dependency used in tests. |
| **Table-driven tests** | One test body, many input cases. (Idiomatic Go; this repo uses it only lightly.) |
| **Unit vs integration test** | Unit: one piece in isolation, fast. Integration: real components together (real MySQL). |
| **Statement coverage** | % of code statements executed by tests. |
| **Race detector** | `go test -race`, finds unsafe concurrent memory access. |
| **Static analysis** | Checking code without running it (`go vet`). |
| **Multi-stage build** | Docker technique to ship a small final image. |
| **Least privilege** | Give every account only the permissions it needs (non-root user, role-less runtime service account). |
| **Secrets management** | Keeping secrets out of code and images (Secret Manager). |
| **Encryption at rest** | Data encrypted while stored (AES-256-GCM in MySQL). |
| **Authenticated encryption (AEAD)** | Encryption that also detects tampering (GCM). |
| **HMAC** | Keyed hash proving a message comes from someone who knows the secret (webhook). |
| **Constant-time comparison** | Compare secrets without leaking info through timing. |
| **Workload Identity Federation (WIF)** | Keyless auth from GitHub to Google Cloud using short-lived OIDC tokens. |
| **BYOK (bring your own key)** | The user supplies their own Anthropic key (stored in Secret Manager). |
| **Layered architecture** | handler -> service -> repository separation. |
| **Dependency injection** | Passing dependencies (via interfaces) in constructors, which is what makes fakes possible. |
| **Read model / source of truth** | MySQL is what the API reads; Temporal is the execution engine. |
| **202 Accepted** | "Received, processing in the background", the right answer for long jobs. |
| **CI/CD** | Automated test/build (CI) and deploy (CD) on each change. |
| **Makefile / target / phony target** | A file of named command shortcuts; a target is one shortcut; `.PHONY` marks it as a command rather than a file. |
| **Observability** | Seeing what the system is doing: logs + Temporal history. (No metrics/tracing yet.) |

---

## 9. Questions your manager may ask (and short answers)

**Why Temporal instead of a queue or goroutines?**
Runs last up to an hour and include a 24 h human approval. Temporal gives restart survival, retries, timers and a visible history without writing that plumbing. The previous version lost runs on restart.

**What happens if the server restarts mid-project?**
The worker drains for up to 30 s; whatever is unfinished is resumed from history by the next worker. (Checklist item 6 tests this manually.)

**Is the test suite good enough?**
Good for handlers, services, crypto and helpers (75–96%), 64.8% overall. Weak spots: `main` wiring, the Temporal workflow function itself (manual checklist only), and DB code that needs Docker. Next step: Temporal's `testsuite` for the workflow.

**Are secrets safe?**
Stored credentials are AES-256-GCM encrypted; production secrets are in Secret Manager; CI uses keyless WIF; Temporal history holds no secrets. Known gaps: one shared API key with a header user ID, no key rotation, `.env` in early git history.

**Is it production-ready?**
Not fully. Temporal Cloud path and Cloud Run deployment are written and unit tested for config but were not verified against real accounts (the docs say so). No real user auth, no rate limiting, no metrics.

**How do I see why a project failed?**
`GET /api/projects/{id}` -> `error_message`; Temporal UI -> workflow ID = project ID -> History; `docker compose logs app`.

**How do you handle concurrency?** Workflow ID = project ID (one open run), MySQL compare-and-set on `status` (one winner), the webhook is the only writer of the final result, and generation is capped at 2. Gaps: some writes are unconditional, and project creation has no idempotency key. Section 10.1.

**Is it idempotent?** Activities are at-least-once, so each is check-then-act or writes absolute values; the claim is deliberately not retried; deploy-trigger is saved by a GitHub concurrency group. Not exactly-once, no rollback. Section 10.2.

**Can WIF expire before the deploy?** No: the pool/provider/binding have no expiry and tokens are issued at deploy time. It breaks if the repo is renamed or the setup is changed. The GitHub PAT is the credential that can expire. Section 10.3.

**Why is redeploy a separate workflow?** The main workflow has already ended by then; redeploy reuses the same workflow ID and the same wait code. An entity workflow is the alternative. Section 10.4.

**What would you do next?** (pick two or three)
1. Add workflow tests with `go.temporal.io/sdk/testsuite`.
2. Real authentication replacing `X-User-ID`; constant-time API-key comparison.
3. Rotate DB credentials found in git history; add key rotation/versioning for `ENCRYPTION_MASTER_KEY`.
4. Add a coverage gate and a coverage report to CI.
5. Metrics and tracing (Temporal SDK supports Prometheus/OpenTelemetry).
6. Add `workflow.GetVersion` and an idempotency key on `POST /api/projects`; make `UpdateProject`/`MarkFailed` conditional (section 10).

---

## 10. Engineering design deep dive (concurrency, idempotency, WIF, redeploy)

Line numbers are from branch `main` at 2026-12-02. Open the file at the line when your manager asks to see it.

### 10.1 Concurrency: what can race, and what stops it

The question to ask for each case is "which two things could happen at the same time?"

| # | Race | What stops it | Where |
|---|---|---|---|
| 1 | The user (or a retrying client) starts the **same project twice** | Workflow ID = project ID. Temporal allows one *open* run per ID and answers "already started", which the code turns into `ErrAlreadyRunning` (the flag `WorkflowExecutionErrorWhenAlreadyStarted` is needed, otherwise the SDK hides it) | `service/temporal_runner.go:36` |
| 2 | Two runs **claim** the same project | Compare-and-set `pending -> generating`; `false` means "someone else owns it" and the workflow ends quietly | `service/activities.go:110`, `service/project_workflow.go:126` |
| 3 | The **workflow and the webhook** both write the result | The webhook is the only writer of the final status, with CAS from `deploying`. The workflow only *waits* for a signal and never writes success. A late or duplicate webhook is detected (`cur.Status == p.Status` returns `duplicate: true`) | `handler/webhook.go:127` and following |
| 4 | The deploy watchdog (timer) fires **just as** the real result arrives | `FailDeploy` is a CAS from `deploying`, so a result already stored is never overwritten. And the opposite: if the timer won but the deploy then really succeeded, the webhook recovers it (the "truth wins" branch) | `activities.go:274`, `handler/webhook.go` (`WatchdogFailurePrefix`) |
| 5 | Webhook arrives **before** the project is `deploying` | The workflow sets `status = deploying` **before** calling `MergePR`, so when the deploy starts the state is already right | `project_workflow.go:157` then `:163` |
| 6 | Webhook **signal arrives before** the workflow reads it | Temporal stores signals in the history and delivers them when the channel is read, so nothing is lost | `waitForDeploy`, `project_workflow.go:232` |
| 7 | Two manual **redeploy** requests | The handler pre-check is read-only; the real guard is the CAS in `ClaimRedeploy` plus the one-open-run-per-ID rule | `activities.go:236`, `temporal_runner.go:82` |
| 8 | Too many **generations** at once (heavy, costly) | A separate task queue `anz-generate` with `MaxConcurrentActivityExecutionSize = 2`. Replaced the old in-process semaphore | `service/temporal_worker.go:33` |
| 9 | Two **deploys** of the same generated repo | In the generated repo's workflow: `concurrency: group: deploy, cancel-in-progress: true` (newer cancels older) | `templates/deploy.yml.tmpl` |
| 10 | Two **IAM updates** to the same GCP policy | `addBinding` is read-modify-write with retry (`tryAddBinding`, `retryableIAM`), and the "ready" flag is protected by a mutex | `service/gcp.go:243`, `:266` |

**How the CAS works (be able to say this):** `UpdateProjectIf` runs `UPDATE projects SET ... WHERE id = ? AND status = ?` and returns `RowsAffected == 1`. The database does it atomically, so exactly one concurrent caller sees `true`. It is **optimistic concurrency**: no lock is held, the loser just gets `false` and decides what to do. The status column is the "version". Note the comment in the code: *fields must change the status*, because MySQL counts changed rows, not matched rows. Callers that only change `current_step` (progress events, merge step) ignore the boolean on purpose.

**Inside a workflow there is no concurrency to manage.** Workflow code runs on one thread and deterministically; `selector` is how it waits for "approve signal OR timer" without goroutines or locks (`awaitApproval`, `project_workflow.go:206`). Different projects run in parallel because they are different workflows, and they share nothing except the database row of their own project.

**Honest gaps (say these first):**
- `UpdateProject` and `MarkFailed` are **unconditional writes** (last writer wins). It is safe today because during those phases the workflow is the only writer of that project, but it is a convention, not something the database enforces.
- There are no transactions, row locks or version column. CAS on `status` is the only control. Each write is a single statement, so none is needed yet.
- `POST /api/projects` has **no idempotency key**: a client retry creates a second project. Also the handler inserts the row *then* starts the workflow (`handler/project.go:105`). If the process dies between the two, the row stays `pending` forever with no workflow. A failed start is handled (status set to `failed`), a crash in between is not.
- `service.yml` pins one instance. With more instances the design still holds (Temporal spreads the tasks and the DB uses CAS), but that is not load-tested.

### 10.2 Idempotency: workflow, activities, and the steps inside them

**Two different ideas, do not mix them up:**
- **Deterministic** (a rule for the *workflow*): replaying the same history gives the same decisions. That is why the workflow has no `time.Now`, no I/O, no random. It is what lets Temporal rebuild state after a crash.
- **Idempotent** (a rule for *activities*): running a step twice has the same effect as once. Needed because Temporal guarantees **at-least-once** for activities (a worker can finish the work and die before reporting it, and the step then runs again).

**At the workflow level**, a run cannot start twice (section 10.1 #1, #2). The workflow's own failure path is also safe: `markFailed` runs in a *disconnected context* so a cancelled run still records its failure (`project_workflow.go:106`).

**Activity by activity** (this is the table to know):

| Activity (`activities.go`) | If it runs twice | How | Retry policy |
|---|---|---|---|
| `ClaimProject` `:110` | would be **wrong** | CAS `pending -> generating`. A retry after a lost reply would see the state already moved and wrongly say "owned by another run" | **1 attempt only** (`claimCtx`, `project_workflow.go:50`); a failure is recorded as `failed` |
| `PrepareAndCreateRepo` `:119` | safe | *Check-then-create* at every step: GCP pool/provider/service accounts are looked up before creating (`gcp.go:368`); IAM binding returns "already bound" (`gcp.go:281`); `CreateRepo` on a 422 looks the repo up and continues with it (`github.go:303`; the name contains the project ID, so a hit is ours); Actions variables are POST, and on 409/422 PATCH (`github.go:347`); the committed files use the existing file's `sha` (`putFile`, `github.go:395`). The final DB write sets absolute values | light: 3 attempts, backoff 2 s to 30 s |
| `GenerateAndOpenPR` `:147` | safe, but costs money | Starts from a clean workspace (`Cleanup` first, `demo_generator.go:56`); `git push --force` to a fixed feature branch (`github.go:554`); opening the PR on a 422 finds and reuses the open one (`github.go:579`); `defer Cleanup` always | **2 attempts** (one covers a worker restart), 60 min timeout, heartbeat |
| `UpdateProject` `:185` | safe | Writes absolute values (`status = X`), never "increment" | light |
| `MergePR` `:191` | safe | A 405/409 from GitHub is followed by "is it merged?"; if yes it counts as success (`github.go:615`). The `merged` step is written with CAS | light |
| `WatchDeploy` `:216` (polling mode) | safe | Its writes are CAS from `deploying`, so a restarted watch resumes | 3 attempts, heartbeat |
| `ClaimRedeploy` `:236` | wrong on retry | CAS, same reason as the claim | 1 attempt |
| `TriggerDeploy` `:256` | **not strictly idempotent** | `workflow_dispatch` on GitHub has no dedupe: a retry after a lost reply could start a second deploy run. This is made harmless by the generated repo's `concurrency` group with `cancel-in-progress` (newer run wins), so the end state is one deploy | light |
| `FailDeploy` `:274` | safe | CAS from `deploying` | light |
| `MarkFailed` `:282` | safe | Sets absolute values | light |

**The small steps inside one activity are not atomic**, and the design does not pretend they are. `PrepareAndCreateRepo` does about ten calls to GCP and GitHub; if the process dies after step 6, Temporal runs the whole activity again and steps 1 to 6 find their work already done (the check-then-act pattern above) and continue. That is called **convergent**: repeating moves you toward the same final state. There is no rollback, no saga and no compensation (a half-created repo is left, then reused on retry; if the project ends `failed` the repo stays).

**Other safeguards:**
- Non-retryable errors: a configuration problem (missing integration, bad key) is wrapped with `NewNonRetryableApplicationError` (`activities.go:61`), so Temporal does not waste three attempts.
- Activity inputs hold only IDs and flags, so a retry reloads the *current* state from MySQL and never uses a stale copy.
- The webhook is idempotent too: repeated "progress" events are ignored (`StepRank`: events only move forward), and a duplicate "result" returns `duplicate: true` (`handler/webhook.go`).

**Honest gaps:**
- `MergePR` computes `mergeAt = time.Now() - skew` *inside* the activity. On a retry it is later than the real merge. In **polling mode** `WatchDeploy` uses it as "find the run created after this time", so a very late retry could miss the run. The webhook mode does not use it. It is a small edge case, not covered by a test.
- `TriggerDeploy` double-dispatch (above) relies on a GitHub feature, not on our code.
- No `workflow.GetVersion`: changing the workflow code while runs are open (for example a run waiting 24 h for approval) can cause a **non-determinism error** on replay. For a training project it is acceptable; for production you need versioning. This is also another reason for the workflow test suite (section 1.3).
- Idempotency of the whole chain is verified by unit tests with fakes for the individual activities and GitHub calls (for example the 422 cases), not by an end-to-end "kill the worker mid-run" automated test; that is checklist item 6 in `docs/temporal.md` (manual).

### 10.3 Can WIF expire if it is set up at the beginning?

**No, because three different things are being mixed up:**

| Thing | Lifetime | Created when | Can it "expire"? |
|---|---|---|---|
| WIF **pool, provider, deployer service account, IAM binding** (`gcp.go:368`, `BindRepo`) | Permanent configuration, **no expiry date** | Once, in `PrepareAndCreateRepo` (before generation) | No. It changes only if a person or a script changes it |
| GitHub's **OIDC token** for the job | Minutes | At the start of each deploy job (`id-token: write`) | Yes, but it is new for every run |
| Google **access token** the job gets in exchange | About 1 hour by default | At the start of each deploy job, by `google-github-actions/auth` | Yes, but again new for every run, and the deploy takes minutes |

So the long gap (generation, then up to 24 h of approval) does not matter: nothing issued at the beginning is used at the end. The same is why a **redeploy weeks later** works with no re-setup.

**What can break it (this is the real risk list):**
1. The **binding is repo-specific** (`attribute.repository/<owner>/<repo>`, `gcp.go:446`). If the repo is **renamed or transferred**, the binding no longer matches and auth fails.
2. `GCP_ALLOWED_GITHUB_OWNERS` changes: `EnsureBase` patches the provider's `attributeCondition` (`gcp.go:401`), so an owner removed from the list stops working on the next base setup.
3. Someone deletes the provider, pool, service account or the IAM role. Deleted pools/providers are only soft-deleted for a period, but the deploy fails in the meantime.
4. IAM changes take a short time to propagate. That is why `addBinding` retries. The first deploy happens long after, so it is not a problem in practice.
5. **Static mode only**: `GCP_WIF_PROVIDER` / `GCP_SERVICE_ACCOUNT` are copied into each repo's Actions variables at creation (`configureActions`, `github.go:334`). If the platform changes the provider later, **old repos keep the old values** until updated.

**The credential that really can expire is the user's GitHub token (PAT).** It is stored encrypted and used by `MergePR`, which runs *after* the approval wait. A fine-grained token that expires during the wait makes the merge fail with a 401 (the project becomes `failed` with the error message). Mitigation today: each activity loads the token fresh, so if the user updates the token in `/api/integrations/github` during the wait and then the activity retries, it uses the new one. It is not automatic.

**Failure mode:** a broken WIF shows up as a **failed deploy job** in the generated repo; the webhook then reports `failed` with "Deployment failed at the setup stage" (`deploy.yml.tmpl`, failure branch), because auth is the first step before build. There is no pre-flight check of the WIF before merging.

### 10.4 Why is redeploy a separate workflow?

**Facts from the code:**
- `ProjectWorkflow` ends (Completed or Failed) when the deploy result is known (`project_workflow.go:170-173`). A redeploy is only allowed from `success`, or from `failed` *after* the merge (`StepRank >= merged`, `activities.go:244`). So **at that moment the main workflow no longer exists as a running workflow.**
- `RedeployWorkflow` (`project_workflow.go:179`) is short: claim, trigger, wait. It starts with the **same workflow ID** = project ID (`temporal_runner.go:98`), which is legal because the earlier run is closed (the design spec says this: "same workflow ID, started after the previous run finished, so ID reuse is allowed").
- It **reuses the same pieces**: `waitForDeploy`, `watchCtx`, the claim/markFailed pattern, and the same webhook. The webhook calls `SignalWorkflow(projectID)` and does not care which workflow type is running.

**Why not keep it inside the main workflow?** To fold it in, the main workflow would have to stay **open forever after success**, waiting for a possible redeploy signal. Problems:
1. **Unbounded lifetime and history.** Temporal histories have size limits; a workflow that loops for months needs `continue-as-new`. More complexity for a rare action.
2. **It must also cover `failed` projects.** After a failed deploy the main workflow has already ended; a redeploy of a failed project must work anyway, so you would need a second start path regardless.
3. **Different goals.** The main workflow answers "build this app". Redeploy answers "run the existing deploy again". Separate workflows are easier to read, test and show in the UI (each run has its own short history).
4. **A running project would hold a worker slot's state** (timers, signals) for every project ever created.

**What it costs:**
- Two code paths to keep in sync (the claim, `markFailed`, polling vs signal branch are written twice). The shared part is only `waitForDeploy`.
- In the UI, searching by the project ID shows **several runs under one ID** (the first run, then each redeploy). That is expected: open the latest run.
- It relies on Temporal's default *workflow ID reuse policy* (allow reuse once the earlier run is closed). The code does not set it explicitly, so it should be stated in a comment or set to `ALLOW_DUPLICATE` on purpose.

**The alternative (say you considered it):** a long-lived **"entity workflow"** per project: one workflow ID for the whole life of the project that accepts signals (`approve`, `redeploy`) in a loop, with `continue-as-new`. That is the cleaner model if redeploy, rollback, delete and similar actions are added later, and the history in the UI would be in one place. For one extra action the second workflow is simpler. If the manager wants "everything in one place", this is the next step, and it also ties in with adding `workflow.GetVersion`.

### 10.5 Worked examples from this project (use these when you explain)

These are concrete stories using the real names in the code. Each one ends with a test you can run to prove it (`go test ./service/ -run <name> -v`).

**Example A: two requests claim the same project (concurrency, CAS)**

```
project p1, status = pending
request 1: ClaimProject -> UPDATE ... WHERE id='p1' AND status='pending'  -> 1 row changed -> true  (status = generating)
request 2: ClaimProject -> UPDATE ... WHERE id='p1' AND status='pending'  -> 0 rows changed -> false (workflow ends quietly)
```
Only the database decides who wins; no lock in Go. Proof: `TestActivities_ClaimProject_OnlyOnce` (`service/activities_test.go:55`): the first claim returns `true`, the second returns `false`.

**Example B: the user double-clicks "Create" or "Approve"**
- Create twice with the same project ID is impossible from the API (each POST makes a new ID), but a second `Start` for the *same* ID gets `WorkflowExecutionAlreadyStarted`, which the runner maps to `ErrAlreadyRunning` (HTTP 409 on redeploy). Proof: `TestRunner_Start_AlreadyStartedMapsToErrAlreadyRunning` (`service/temporal_runner_test.go:88`).
- Approve twice: the second call sends one more signal that the workflow ignores, so it is harmless. Proof: `TestRunner_Approve_Twice_IsHarmless` (`:126`). If the run already ended (for example the 24 h timer fired), the runner returns `ErrNoPendingRun` and the API answers 409 "this run is no longer active; create the project again".

**Example C: the worker dies in the middle of `PrepareAndCreateRepo` (activity retry)**

```
attempt 1: EnsureBase ok -> BindRepo ok -> CreateRepo ok (repo my-app-1234abcd exists)
           -> configureActions: 3 of 5 variables written -> worker crashes
attempt 2 (Temporal retries the whole activity):
           EnsureBase: everything exists, 0 changes       (gcp.go:368, "exists before create")
           BindRepo:   binding already there -> "already bound"  (gcp.go:281)
           CreateRepo: GitHub says 422 "name exists" -> GET the repo -> continue (github.go:303)
           variables:  POST says 409/422 -> PATCH to update      (github.go:347)
           files:      PUT 422 -> GET the file's sha -> PUT again with sha (github.go:395)
           -> same final state as if nothing had crashed
```
Proof: `TestGitHub_CreateRepo_RepeatAfterPartialSuccess` (`service/github_test.go:773`) sets "repo, variables and files already exist" and checks that variables are PATCHed and the file is re-PUT with its sha; `TestGCP_EnsureBase_Idempotent` (`service/gcp_test.go:288`) runs setup twice and asserts the second run made **zero** changes. The guard against over-forgiving: `TestGitHub_CreateRepo_OtherCreateErrorStillFails` (`:794`): a 422 that is *not* "name exists" (for example quota) still fails.

**Example D: the deploy is slow, the watchdog fires, then the deploy really succeeds (race between timer and webhook)**

```
t=0     merge done, status = deploying, workflow waits (timer = DEPLOY_TIMEOUT, say 15 min)
t=15m   no webhook for 15 min -> FailDeploy: CAS deploying -> failed,
        error_message = "<WatchdogFailurePrefix> for 15m0s"          (activities.go:274)
t=17m   the deploy finishes, GitHub Actions calls the webhook: status=success
        webhook sees status=failed AND message starts with the watchdog prefix
        -> "the truth wins": CAS failed -> success, clears the error   (handler/webhook.go)
```
And the opposite case: if the project failed for a **real** reason ("Deployment failed at the build stage"), a later `success` webhook is refused with 409. Proof: `TestWebhook_SuccessRecoversWatchdogFailure` (`handler/webhook_test.go:249`) and `TestWebhook_SuccessDoesNotOverrideRealFailure` (`:260`). And the safety of the timer itself: `TestActivities_FailDeploy_DoesNotOverwriteTerminalStatus` (`service/activities_test.go:310`): `FailDeploy` on a project that is already `success` changes nothing.

**Example E: the same webhook is delivered twice (GitHub retries, `curl --retry 3` in the workflow)**
Second delivery: the CAS from `deploying` changes 0 rows, the handler loads the project, sees `cur.Status == p.Status`, and answers `200 {"duplicate": true}`; it also re-sends the signal (harmless, and it covers a lost first signal). Proof: `TestWebhook_DuplicateDelivery_StillOKAndSignalIsHarmless` (`handler/webhook_test.go:332`). Progress events that arrive late or out of order are ignored by `StepRank`: `TestWebhook_ProgressNeverBackwards` (`:194`).

**Example F: WIF timeline for one project (why nothing "expires")**

```
Mon 10:00  POST /api/projects            -> PrepareAndCreateRepo: pool/provider/SA exist; binding for acme/my-app-1234abcd created
Mon 10:20  PR opened, status = waiting_for_approval
Tue 09:00  user approves (23 h later)    -> MergePR -> GitHub Actions starts the deploy job
Tue 09:01  job asks GitHub for a NEW OIDC token -> google-github-actions/auth exchanges it -> gets a NEW Google token (~1 h)
Tue 09:04  deploy finished
Next month POST /api/projects/{id}/deploy -> RedeployWorkflow -> job gets another NEW token; the binding from Monday is still valid
```
What breaks it: on Tuesday 08:59 someone renames the repo to `acme/my-app` -> the binding for `acme/my-app-1234abcd` no longer matches -> the job fails at the auth step -> the webhook reports `failed` ("Deployment failed at the setup stage"). What also breaks: the user's GitHub token expired on Monday 18:00 -> `MergePR` fails at Tuesday 09:00 with a 401 and the project becomes `failed` before the deploy even starts.

**Example G: why redeploy is not in the main workflow (timeline of runs under one ID)**

```
Workflow ID = project p1
 run 1  ProjectWorkflow    Mon 10:00 -> Tue 09:04   Completed  (status = success)      <- ended here
 run 2  RedeployWorkflow   Next month 14:00 -> 14:03 Completed  (claim, trigger, wait)
 run 3  RedeployWorkflow   (a failed redeploy later)  Failed or Completed
```
If redeploy were inside run 1, run 1 would have to stay open for a month waiting, and a project that **failed** after the merge (run 1 already Failed) would still need a way to restart. Try it: after a project finishes, `docker compose exec temporal temporal workflow list --address localhost:7233` shows each run with the same Workflow ID. Proof for the guards: `TestRunner_Redeploy_Refusals` (`service/temporal_runner_test.go:139`) and `TestActivities_ClaimRedeploy_Refusals` (`service/activities_test.go:270`); the start itself: `TestRunner_Redeploy_StartsRedeployWorkflow_AlreadyStartedIsErrAlreadyRunning` (`:168`).

**Try it yourself in the demo (5 minutes, shows concurrency + idempotency live):**
```bash
make up
# create a project (section 5), then, while it is waiting_for_approval:
curl -s $H -H 'X-User-ID: <id>' -X POST localhost:9090/api/projects/<pid>/approve   # 202
curl -s $H -H 'X-User-ID: <id>' -X POST localhost:9090/api/projects/<pid>/approve   # usually 409 once the workflow moved to deploying (status guard); if you are very fast it is 202 and the extra signal is ignored
# open http://localhost:8233 -> workflow ID = <pid> -> History: one SignalReceived "approve", one timer cancelled
# kill the app in the middle of generation:  docker compose kill app && docker compose up -d app
# the History shows ActivityTaskTimedOut / retried attempt 2, and the project still reaches waiting_for_approval
```

---

## 11. Further reading in this repo

- `docs/temporal.md`: run guide + the 8-item manual workflow checklist
- `docs/temporal-cloud.md`: Temporal Cloud setup and rollout order
- `docs/deploy-setup.md`: GCP / Cloud Run setup
- `docs/superpowers/specs/*.md`: design documents (why things were built this way)
- `docs/superpowers/plans/*.md`: implementation plans
- `Makefile`: `make help` lists every command
