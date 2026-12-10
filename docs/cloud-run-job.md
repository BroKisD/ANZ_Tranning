# Code generation in a Cloud Run Job

With `GENERATOR=cloudrun-job`, the `GenerateAndOpenPR` activity no longer runs the Claude CLI on the main
worker. It starts an execution of a Cloud Run Job (its own generator image, run as `anz-training generate-job`),
passing the project id, the prompt and, for bring-your-own-key users, their Anthropic key as env overrides.
The job generates and tests the project, then uploads a tarball plus `result.json` to a GCS bucket. The
activity polls the execution, downloads and safely extracts the tarball, and continues with the push and PR
on the trusted worker as before. Untrusted generated code (and `go test` / `npm install` on it) therefore
runs only in the job, under a service account that can do nothing except create objects in one bucket: no
database, no secrets, no VPC access, no Cloud Run or IAM rights. The job and bucket live in the platform's
GCP project and the platform pays for them. The bucket deletes objects after 1 day as a backstop; the
activity's `Cleanup` deletes them earlier.

## 1. Environment for `serve`

| Variable | Required | Meaning |
|---|---|---|
| `GENERATOR=cloudrun-job` | yes | selects this mode (works in deploy/demo mode too) |
| `GENERATE_JOB_NAME` | yes | full name: `projects/<p>/locations/<r>/jobs/<j>` |
| `GENERATE_BUCKET` | yes | bucket name only, no `gs://` |
| `GENERATE_JOB_TIMEOUT` | no | Go duration, default `22m`; `serve` refuses to start unless it is > 0 and < 24m |

### Deploying through the CI/CD workflow

`.github/workflows/ci-cd.yml` replaces the whole Cloud Run service from `service.yml` on every push to `main`
(`gcloud run services replace`), so variables set by hand with `gcloud run services update` are lost on the next
push. Set them as GitHub repository **variables** instead (Settings > Secrets and variables > Actions > Variables):

| Variable | Value |
|---|---|
| `GENERATOR` | `cloudrun-job` |
| `GENERATE_JOB_NAME` | `projects/<p>/locations/<r>/jobs/<j>` |
| `GENERATE_BUCKET` | the bucket name |
| `GENERATE_JOB_TIMEOUT` | optional, e.g. `22m` |

In production the workflow always runs in this mode. It: builds the `server` and `generator` images, pushes both
(`anz-training` and `anz-training-generator`, tagged with the commit), runs `gcloud run jobs update` so the job
runs the same version as the server, and `worker.yml` gets `GENERATOR`, `GENERATE_JOB_NAME` and `GENERATE_BUCKET` (CI refuses to deploy if the job name or bucket is missing). Create the job once by hand (section 2); CI only
updates its image afterwards. The workflow's deployer account (`WIF_SERVICE_ACCOUNT`) needs permission to update
the job (for example `roles/run.developer`) and `roles/iam.serviceAccountUser` on the job's service account;
check `scripts/grant-platform-roles.sh` and add them there if they are missing. Not tested end to end here.

Time budget: with the Claude defaults the worst case inside the job is about 20 minutes (generate 5m, check
5m, fix 5m, check 5m), plus cold start, `npm install` and the upload. That is why the job timeout defaults to
22m. The activity limit is 25m and also has to cover polling, download and unpack after the job ends, which
is why the job timeout must stay below 24m.

`serve` needs no Anthropic credential in this mode; the platform credential lives in the job (below). The
`anz-generate` worker concurrency is 10 instead of 2, because the activity only polls.

## 2. Create the resources

Set once:

```sh
PROJECT=<platform-project>
REGION=<region>
BUCKET=<globally-unique-bucket-name>
JOB=anz-generate-job
JOB_SA=anz-generate-job@${PROJECT}.iam.gserviceaccount.com
REGISTRY=${REGION}-docker.pkg.dev/${PROJECT}/<repo>      # e.g. asia-southeast1-docker.pkg.dev/<project>/anz-repo
TAG=latest
IMAGE=${REGISTRY}/anz-training-generator:${TAG}          # the JOB image (the server image is ${REGISTRY}/anz-training:${TAG})
```

Two images, built from two targets of the one `Dockerfile` (the binary and the `generate-job` subcommand are
the same, so the two sides cannot drift; what differs is what is installed):

| Image | Target | Contains | Used by |
|---|---|---|---|
| `anz-training` | `server` | the binary, git, ca-certificates | `serve` when `GENERATOR=cloudrun-job` (no Node, Go or Claude CLI needed) |
| `anz-training-generator` | `generator` | `server` + Node 22, Go, the `claude` CLI | the Cloud Run Job |

A plain `docker build .` still builds the last stage, `generator` (the full image), so `docker compose` and
`GENERATOR=claude` (in-process generation) are unchanged. Build and push both with Cloud Build:

```sh
gcloud builds submit --project=${PROJECT} --config=cloudbuild.yaml \
  --substitutions=_REGISTRY=${REGISTRY},_TAG=${TAG} .
```

Bucket with a 1-day lifecycle rule:

```sh
cat > lifecycle.json <<'EOF'
{"rule": [{"action": {"type": "Delete"}, "condition": {"age": 1}}]}
EOF
gcloud storage buckets create gs://${BUCKET} --project=${PROJECT} --location=${REGION} \
  --uniform-bucket-level-access
gcloud storage buckets update gs://${BUCKET} --lifecycle-file=lifecycle.json
```

The job's service account, allowed only to create objects in that bucket (a bucket-level binding, not
project level):

```sh
gcloud iam service-accounts create anz-generate-job --project=${PROJECT} \
  --display-name="anz generate job"
gcloud storage buckets add-iam-policy-binding gs://${BUCKET} \
  --member="serviceAccount:${JOB_SA}" --role=roles/storage.objectCreator
```

The Cloud Run Job. `--max-retries=0` is required: the job's account is `objectCreator`-only and cannot
overwrite an object, so a retried Cloud Run task would get a 403 writing the same object names. Temporal's
activity retry already starts a fresh execution with a fresh output prefix.

Store the platform token in Secret Manager and reference it with `--set-secrets` (primary form):

```sh
gcloud secrets create anz-claude-oauth-token --project=${PROJECT} --data-file=- <<< "<platform-token>"
gcloud secrets add-iam-policy-binding anz-claude-oauth-token --project=${PROJECT} \
  --member="serviceAccount:${JOB_SA}" --role=roles/secretmanager.secretAccessor

gcloud run jobs create ${JOB} --project=${PROJECT} --region=${REGION} \
  --image=${IMAGE} \
  --args=generate-job \
  --tasks=1 --max-retries=0 --task-timeout=22m \
  --service-account=${JOB_SA} \
  --cpu=2 --memory=4Gi \
  --set-secrets=CLAUDE_CODE_OAUTH_TOKEN=anz-claude-oauth-token:latest
```

A plain `--set-env-vars=CLAUDE_CODE_OAUTH_TOKEN=<platform-token>` also works but is weaker (the token is
visible in the job's configuration to anyone who can view the job); use it only for throwaway testing.
Use `ANTHROPIC_API_KEY` instead of `CLAUDE_CODE_OAUTH_TOKEN` if you have an API key.

Notes on the job:

- `--cpu=2 --memory=4Gi` is a starting point for `go test` and `npm install`; raise it if builds are OOM-killed.
- The platform credential is only needed for template/platform-key mode, where users do not bring their own
  key. The secret binding above gives the job's service account `secretAccessor` on that one secret only.
- Do not add `--vpc-connector`, `--network` or `--set-cloudsql-instances`. The job must have no route to the
  database.
- `--task-timeout` is only the job's default: every execution started by `serve` overrides the task timeout
  with `GENERATE_JOB_TIMEOUT` (`JobTimeout`, default 22m). Keep the two consistent anyway, and well under 25
  minutes.

## 3. Permissions for the main app identity

The identity `serve` runs as (not the job's account) needs:

| Need | Permission |
|---|---|
| Run the job with env overrides | `run.jobs.runWithOverrides` (and `run.jobs.run`) |
| Poll an execution | `run.executions.get` |
| Cancel an execution | `run.executions.cancel` |
| Read the tarball and `result.json` | `storage.objects.get` on the bucket |
| Delete them in `Cleanup` | `storage.objects.delete` on the bucket |

Verified against the Google Cloud IAM documentation:

- `roles/run.invoker` contains `run.jobs.run` but NOT `run.jobs.runWithOverrides`, so it is insufficient:
  starting an execution with env, task count and timeout overrides is denied.
- `roles/run.jobsExecutorWithOverrides` exists and contains `run.jobs.run`, `run.jobs.runWithOverrides` and
  `run.executions.cancel`, but NOT `run.executions.get`. Combine it with `roles/run.viewer`, or use the
  custom role below.
- `run.jobs.runWithOverrides`, `run.executions.get` and `run.executions.cancel` are valid permission names.

Still verify the exact names in your environment with `gcloud iam roles describe
roles/run.jobsExecutorWithOverrides`, `gcloud iam roles describe roles/run.viewer` and
`gcloud iam roles describe roles/run.invoker`.

Custom role for the Cloud Run part (alternative to the executor + viewer pair):

```sh
gcloud iam roles create anzGenerateJobRunner --project=${PROJECT} \
  --title="anz generate job runner" \
  --permissions=run.jobs.run,run.jobs.runWithOverrides,run.executions.get,run.executions.cancel
```

Grant it to the main app's service account on the job:

```sh
APP_SA=<main app service account email>
gcloud run jobs add-iam-policy-binding ${JOB} --region=${REGION} --project=${PROJECT} \
  --member="serviceAccount:${APP_SA}" --role="projects/${PROJECT}/roles/anzGenerateJobRunner"
# or, with predefined roles:
#   --role=roles/run.jobsExecutorWithOverrides   and a second binding with   --role=roles/run.viewer
```

`run.executions.get` acts on the execution resource; if a binding on the job does not cover it, grant that
role (or `roles/run.viewer`) at project level instead. Observe this in the live check.

Bucket access, to the same identity:

```sh
gcloud storage buckets add-iam-policy-binding gs://${BUCKET} \
  --member="serviceAccount:${APP_SA}" --role=roles/storage.objectViewer
```

plus the delete permission. Tradeoff: either a small custom role containing only
`storage.objects.get,storage.objects.delete` (least privilege, one more role to maintain; use it instead of
`objectViewer`), or `roles/storage.objectAdmin` (simple, but also grants create/overwrite and ACL
management on that bucket).

```sh
gcloud iam roles create anzGenerateBucketReader --project=${PROJECT} \
  --title="anz generate bucket reader" \
  --permissions=storage.objects.get,storage.objects.delete
gcloud storage buckets add-iam-policy-binding gs://${BUCKET} \
  --member="serviceAccount:${APP_SA}" --role="projects/${PROJECT}/roles/anzGenerateBucketReader"
```

## 4. Security notes

- A bring-your-own Anthropic key is passed as an env override on the execution. Anyone with Cloud Run
  viewer access to the project can read it in the execution's details. Limit that audience.
- The `RunJob` request, including the BYOK key in the env override, is very likely recorded in Cloud Audit
  Logs (Admin Activity logs are always on, readable by `roles/logging.viewer`, and often exported). To be
  confirmed in the live check (section 5, item 1). This raises the priority of the "per-run Secret Manager
  version for the key" hardening below.
- The job's account has no DB or secret access (beyond the one platform secret), and cannot list or read the
  bucket, so generated code cannot read other projects' output.
- Generated code can still reach the internet from the job; it can exfiltrate whatever is in its own env,
  including the BYOK key for that run and the platform credential.
- Objects from an older attempt are left to the 1-day lifecycle rule if `Cleanup` fails or the worker
  restarts (the attempts map is in memory).
- An activity aborted by a worker crash or heartbeat timeout leaves the execution running up to the job
  timeout, in parallel with the retry.
- The job's account has `objectCreator` on the whole bucket, so generated code could fill the bucket (cost
  only: it cannot read, overwrite or delete; IAM Conditions on the prefix is a later hardening).
- Generated code in the job can write its own tarball and `result.json` under its prefix (the job's token
  is reachable). That is why the trusted side treats the tarball as hostile: any `.git` entry is rejected,
  the unpack is strict (no links, no traversal, size cap), and `PushAndOpenPR` removes any `.git` and
  disables hooks before running git.
- Later hardening:
  - Pass the key via a per-job Secret Manager version instead of an env override (higher priority, see
    the audit log note above).
  - Egress filtering: route the job's traffic through VPC egress with Cloud NAT and firewall rules that
    allow only the package registries and the Anthropic hosts. This is the one place a VPC attachment is
    appropriate, and it must not include a route to the database.

## 5. Verify end to end

Basic flow:

1. Start `serve` with the variables from section 1 and create one project.
2. In the Cloud Run console (or `gcloud run jobs executions list --job=${JOB} --region=${REGION}`) an
   execution appears and succeeds.
3. The PR is opened on the project's repository.
4. After the workflow finishes, the project's prefix in the bucket is empty
   (`gcloud storage ls gs://${BUCKET}/<project-id>/`).
5. In the Temporal UI no API key appears in any workflow or activity payload (checklist item 6 in
   [temporal.md](temporal.md)).
6. As the job's service account the bucket cannot be listed or read. The tester needs
   `roles/iam.serviceAccountTokenCreator` on the job's service account to impersonate it:
   `gcloud storage ls gs://${BUCKET} --impersonate-service-account=${JOB_SA}` is denied, and so is reading
   a known object: `gcloud storage cat gs://${BUCKET}/<project-id>/result.json
   --impersonate-service-account=${JOB_SA}`.

Extended live checks (do not tick what was not observed):

1. With and without a BYOK key, check whether the `RunJob` audit log entry contains the override env.
2. A self-cancelled and a console-cancelled execution reach a terminal Completed condition, and the
   CancelledCount mapping in `service/gcp_job.go` (`executionState`) holds.
3. On task timeout the container receives SIGTERM, and the failure `result.json` is written.
4. A `Put` whose writer context is cancelled leaves no object, checked with an objectCreator-only identity.
5. The `RunJob` overrides (env, TaskCount 1, Timeout) work with exactly the documented role or custom role,
   and fail with `roles/run.invoker` alone.
6. `op.Metadata().Name` is filled in immediately after `RunJob` returns.
7. objectCreator-only resumable uploads work from the job, and a second write to the same object name is
   denied.
8. A tarball containing `.git/` is rejected.
9. The job has no route to the DB (a connection attempt to the DB's private IP from the job fails).
