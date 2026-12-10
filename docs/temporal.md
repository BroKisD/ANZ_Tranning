# Running projects on Temporal

Every project run is a Temporal workflow. The app (`serve`) hosts the worker, and
Temporal itself runs as a container next to it.

## Start it

```bash
make up                      # db + temporal + app
# Web UI: http://localhost:8233   (namespace "default")
# gRPC:   localhost:7233          (app uses TEMPORAL_ADDRESS, default localhost:7233)
```

Running the app outside Docker: `docker compose up -d db temporal`, then run
`serve` with `TEMPORAL_ADDRESS=localhost:7233` (the default).

## What runs where

| Piece | Where | Does |
|---|---|---|
| `ProjectWorkflow` | queue `anz-projects` | claim, create repo, generate + PR, wait for approval, merge, wait for the deploy result |
| `RedeployWorkflow` | queue `anz-projects` | claim a redeploy, trigger it, wait for the deploy result |
| Activities (`service/activities.go`) | `anz-projects` | all GitHub / MySQL / deployer calls; credentials are read inside the activity, never passed through the workflow |
| `GenerateAndOpenPR` | queue `anz-generate` | generate, test, push, open the PR; worker concurrency = 2 parallel jobs |

With `GENERATOR=cloudrun-job` the `GenerateAndOpenPR` activity only starts and polls a Cloud Run Job, so the `anz-generate` concurrency cap is 10, not 2; see [cloud-run-job.md](cloud-run-job.md).

Workflow ID = project ID, which is a slug of the project name the user entered plus a UUID (e.g. `my-todo-app-<uuid>`), so a project's workflow is found with `WorkflowId STARTS_WITH 'my-todo-app'`. Projects created earlier keep their `project-<uuid>` or plain UUID ids. Signals: `approve` (the approve endpoint), `deploy-progress`
and `deploy-result` (the webhook, after it has written MySQL). MySQL stays the read model
for `GET /api/projects/{id}`.

Timers: approval waits 24h; the deploy wait is an inactivity timer (`DEPLOY_TIMEOUT`) that
every `deploy-progress` signal restarts. In polling mode (no webhook) one polling activity
follows the run through the GitHub API instead.

## Manual checklist

The workflow itself has no automated tests (ordering, timers and signals are checked by
running it). Run these against the compose stack and watch each run in the Web UI.
Tick an item only after you saw it.

- [ ] 1. **Happy path (demo mode).** The workflow runs all activities in order; the project ends `success`.
- [ ] 2. **Approval gate.** `POST /api/projects/{id}/approve` makes the waiting workflow continue; a second approve is harmless.
- [ ] 3. **Approval timeout.** Run with a very short approval timeout: the project ends `failed` with `approval timed out`, and approve then returns `no pending run for this project`.
- [ ] 4. **Deploy wait (deploy mode).** Send webhook `building`, then `success`: the workflow history shows the signals and completes; the project is `success`.
- [ ] 5. **Deploy inactivity.** Send no webhook: after `DEPLOY_TIMEOUT` the project is `failed` with a `no update from GitHub Actions` message; a late `success` webhook still recovers it.
- [ ] 6. **Restart mid-run.** Stop the app while a project waits for approval, restart it, approve: the run continues. In the Web UI, search the workflow history for the GitHub token: it must not appear anywhere.
- [ ] 7. **Redeploy.** `POST /api/projects/{id}/deploy` on a successful project starts `RedeployWorkflow` with the same workflow ID.
- [ ] 8. **Repeat safety.** Retry an activity that already created the repo/PR/merge (e.g. reset the worker mid-activity): no "already exists" failure.

## Known limits

- Projects that were mid-run before this was deployed have no workflow (the old goroutine
  run was lost on restart too): approve returns `no pending run`.
- The dev server stores history in a file on the `temporal_data` volume; it is for training,
  not production.

## Changing the workflow safely (versioning)

A run can wait up to 24h for approval, and a deploy replaces the worker (the worker
lives inside the server process) while runs are open. The new worker **replays** each
open run's recorded history against the **new** code. If the new code issues different
commands (a step added, removed or reordered, a timer changed), replay fails with
`TMPRL1100 ... nondeterministic workflow definition code` and the run is stuck.

**Rules**
- Changing an *activity's body* is safe. Changing the *sequence* in `ProjectWorkflow` /
  `RedeployWorkflow` (activities, timers, signal waits, their order) is not.
- Wrap such a change in `workflow.GetVersion(ctx, "<change-id>", workflow.DefaultVersion, 1)`
  and keep the old branch until no open run uses it (check the Temporal UI).
- `go test ./service -run TestReplay` replays histories recorded from earlier code
  (`service/testdata/histories`, including runs paused at approval and at the deploy
  wait). An unversioned sequence change fails it. Run it before merging.
- After a versioned change ships, re-record the baselines so the new path is covered:
  `RECORD_HISTORIES=1 TEMPORAL_ADDRESS=localhost:7233 go test ./service -run TestRecordHistories`
  (needs a Temporal server, for example `docker compose up temporal`).

**Not covered yet:** CI runs the replay test, but nothing stops a deploy while runs are
open. Worker Versioning (pin old runs to the old build) is the next step if the
workflow changes often.

## Running the API and the worker as two services

One image, three ways to start it (`main.go`, `serve(role)`):

| Command | Runs | Used for |
|---|---|---|
| `serve` (default) | HTTP API **and** Temporal worker | local runs, `docker compose` |
| `api` | HTTP API only (starts and signals workflows) | Cloud Run service `anz-training-service`, can scale to zero |
| `worker` | Temporal worker only, plus `GET /healthz` | Cloud Run service `anz-training-worker`, always on |

Why two services: a worker receives no HTTP requests, it polls Temporal. Cloud Run would
throttle it or scale it to zero, so the worker needs `minScale: 1` and CPU always
allocated. The API is request-driven, so it keeps scale-to-zero. They also deploy and scale
independently, and a separate worker is the first step toward Temporal Worker Versioning.

How CI deploys them (`.github/workflows/ci-cd.yml`):
1. Two committed files, one per service: `service.yml` (API, `args: ["api"]`, scale to zero) and
   `worker.yml` (worker, `args: ["worker"]`, `minScale 1`, CPU always allocated). Both use the same
   image. CI fills their `${...}` placeholders from GitHub secrets with `envsubst`, fails early if one is
   missing, and runs `gcloud run services replace --dry-run` on both before deploying.
2. The API deploys first (it runs the database migrations), then the worker. Workflows
   started by the new API wait in the task queue until the new worker is up.

Things to know:
- The `worker` role skips migrations and does not need `API_KEY`. The `api` role needs no
  generator settings (`GENERATOR`, `GENERATE_*`, Claude secret).
- The two files repeat the same env on purpose (simple and visible). When you add a secret or
  variable, add it to **both** files.
- Production always generates with `GENERATOR=cloudrun-job`: `worker.yml` sets it, CI builds the slim
  `server` image for both services and the `generator` image for the job. The repository variables
  `GENERATE_JOB_NAME` and `GENERATE_BUCKET` are required (CI fails without them). `KMS_KEY_NAME` (repository variable, a Cloud KMS key name) is also required and goes to both services.
- The generate concurrency cap (`maxGenerate`) now applies **per worker instance**. The worker
  is pinned to one instance, so the cap is the real limit until you raise `maxScale`.
- First rollout: the existing service becomes API-only on the first deploy, so for a short
  moment no worker is running until `anz-training-worker` exists. Open runs resume when it starts.
- CI does not delete `anz-training-worker` in the "service.yml is missing" teardown step.
