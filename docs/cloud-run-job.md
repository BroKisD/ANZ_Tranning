# Code generation in a Cloud Run Job

With `GENERATOR=cloudrun-job`, the `GenerateAndOpenPR` activity no longer runs the Claude CLI on the main
worker. It starts an execution of a Cloud Run Job (the same app image, run as `anz-training generate-job`),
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
IMAGE=<the existing app image, e.g. REGION-docker.pkg.dev/${PROJECT}/<repo>/anz-training:<tag>>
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

```sh
gcloud run jobs create ${JOB} --project=${PROJECT} --region=${REGION} \
  --image=${IMAGE} \
  --args=generate-job \
  --tasks=1 --max-retries=0 --task-timeout=20m \
  --service-account=${JOB_SA} \
  --cpu=2 --memory=4Gi \
  --set-env-vars=CLAUDE_CODE_OAUTH_TOKEN=<platform-token>
```

Notes on the job:

- `--cpu=2 --memory=4Gi` is a starting point for `go test` and `npm install`; raise it if builds are OOM-killed.
- The platform credential (`ANTHROPIC_API_KEY` or `CLAUDE_CODE_OAUTH_TOKEN`) is only needed for
  template/platform-key mode, where users do not bring their own key. Prefer a Secret Manager reference
  (`--set-secrets=ANTHROPIC_API_KEY=<secret>:latest`) over a plain env var; if you do, the job's service
  account then needs `roles/secretmanager.secretAccessor` on that one secret only.
- Do not add `--vpc-connector`, `--network` or `--set-cloudsql-instances`. The job must have no route to the
  database.
- Keep `--task-timeout` equal to or below `GENERATE_JOB_TIMEOUT` plus slack, and well under 25 minutes.
- I have not verified every flag against the current `gcloud run jobs create` reference (in particular
  `--task-timeout` accepting `20m`); check `gcloud run jobs create --help`.

## 3. Permissions for the main app identity

The identity `serve` runs as (not the job's account) needs:

| Need | Permission |
|---|---|
| Run the job with env overrides | `run.jobs.run`, and `run.jobs.runWithOverrides` if it exists |
| Poll an execution | `run.executions.get` |
| Cancel an execution | `run.executions.cancel` |
| Read the tarball and `result.json` | `storage.objects.get` on the bucket |
| Delete them in `Cleanup` | `storage.objects.delete` on the bucket |

I am not certain whether `roles/run.invoker` covers running a job with overrides. If it does not, use a
small custom role for the Cloud Run part and grant the storage part at bucket level
(`roles/storage.objectViewer` plus a delete permission, or a second custom role):

```sh
gcloud iam roles create anzGenerateJobRunner --project=${PROJECT} \
  --title="anz generate job runner" \
  --permissions=run.jobs.run,run.jobs.runWithOverrides,run.executions.get,run.executions.cancel
gcloud iam roles create anzGenerateBucketReader --project=${PROJECT} \
  --title="anz generate bucket reader" \
  --permissions=storage.objects.get,storage.objects.delete
```

Verify the exact permission names before use with `gcloud iam roles describe roles/run.invoker`,
`gcloud iam roles describe roles/run.developer` and the IAM permissions reference; a name that does not
exist makes `roles create` fail, which is the cue to drop it. Grant the Cloud Run role on the job (or the
project, if per-job binding is not available to you) and the bucket role on the bucket, to the main app's
service account. If you have a custom role for the job, `roles/run.jobsExecutorWithOverrides` may exist as a
predefined alternative; check before relying on it.

## 4. Security notes

- A bring-your-own Anthropic key is passed as an env override on the execution. Anyone with Cloud Run
  viewer access to the project can read it in the execution's details. Limit that audience.
- The job's account has no DB or secret access (beyond the one platform secret, if you used
  `--set-secrets`), and cannot list or read the bucket, so generated code cannot read other projects'
  output.
- Generated code can still reach the internet from the job; it can exfiltrate whatever is in its own env,
  including the BYOK key for that run and the platform credential.
- Later hardening:
  - Pass the key via a per-job Secret Manager version instead of an env override.
  - Egress filtering: route the job's traffic through VPC egress with Cloud NAT and firewall rules that
    allow only the package registries and the Anthropic hosts. This is the one place a VPC attachment is
    appropriate, and it must not include a route to the database.

## 5. Verify end to end

1. Start `serve` with the variables from section 1 and create one project.
2. In the Cloud Run console (or `gcloud run jobs executions list --job=${JOB} --region=${REGION}`) an
   execution appears and succeeds.
3. The PR is opened on the project's repository.
4. After the workflow finishes, the project's prefix in the bucket is empty
   (`gcloud storage ls gs://${BUCKET}/<project-id>/`).
5. As the job's service account the bucket cannot be listed or read; for example with
   `--impersonate-service-account=${JOB_SA}`, `gcloud storage ls gs://${BUCKET}` is denied.
6. In the Temporal UI no API key appears in any workflow or activity payload (checklist item 6 in
   [temporal.md](temporal.md)).
