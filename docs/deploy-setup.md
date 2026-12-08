# Deploying generated apps to Cloud Run

In **deploy mode** every project becomes a GitHub repo, a pull request and, after approval and merge, a real
Cloud Run service in this GCP project, built and deployed by GitHub Actions in the new repo.

The "generated" app is a **clone of this repo** (`DEMO_TEMPLATE_REPO`). Deployed without database settings
the app starts in *standalone mode* (a small status page on `/`, `/healthz`), so it passes Cloud Run's health
check. The clone comes from GitHub, so **push your changes to `main` of that repo first** and keep it public
(the clone does not authenticate).

## The easy way: run the whole demo from one test

```bash
LIVE_DEPLOY=1 GITHUB_TOKEN=ghp_... go test ./test -run TestLive_Deploy -v -timeout 20m
```

It prints every step: request saved, repo created, code cloned and mock-tested, PR opened, approval, merge,
each GitHub Actions step (mock build, docker build + push, mock tests, Cloud Run deploy), and finally
`GET <live url> -> 200`. Defaults: this repo as the code, project `project-9991dcfb-85ec-4182-b68`, registry
`anz-repo`, and the existing `github-provider` / `anz-trainning` identity. Override with `GCP_*`,
`DEMO_TEMPLATE_REPO`, `LIVE_OWNER`.

The GitHub token needs the **`repo` and `workflow`** scopes (`workflow` is needed to commit the deploy
workflow into the new repo). A classic `repo` token already covers writing the repo's Actions variables
and secret; a fine-grained token needs **Variables: read/write** and **Secrets: read/write** as well.

The deploy workflow holds no settings: `GCP_PROJECT_ID`, `GCP_REGION`, `GCP_ARTIFACT_REPO`,
`GCP_WIF_PROVIDER`, `GCP_SERVICE_ACCOUNT` and `WEBHOOK_URL` are written to each new repo as Actions
variables, and the per-project webhook secret as the encrypted Actions secret `WEBHOOK_SECRET`.

## One-time: let the existing identity trust the new repos

The workflow logs in to Google with `GCP_WIF_PROVIDER` as `GCP_SERVICE_ACCOUNT`. Your provider and account
were set up for one repo; new repos are rejected at the "Google login" step until both trust your GitHub account.
Look at what is there first (the commands below replace settings, so keep what your CI already relies on):

```bash
P=project-9991dcfb-85ec-4182-b68
gcloud iam workload-identity-pools providers describe github-provider --project=$P --location=global \
  --workload-identity-pool=github-pool --format="yaml(attributeMapping,attributeCondition)"
gcloud iam service-accounts get-iam-policy anz-trainning@$P.iam.gserviceaccount.com
```

Then allow every repo of your account (this sets the mapping and condition; add any mapping the describe showed):

```bash
gcloud iam workload-identity-pools providers update-oidc github-provider --project=$P --location=global \
  --workload-identity-pool=github-pool \
  --attribute-mapping="google.subject=assertion.sub,attribute.repository=assertion.repository,attribute.repository_owner=assertion.repository_owner" \
  --attribute-condition="assertion.repository_owner=='BroKisD'"

gcloud iam service-accounts add-iam-policy-binding anz-trainning@$P.iam.gserviceaccount.com \
  --role=roles/iam.workloadIdentityUser \
  --member="principalSet://iam.googleapis.com/projects/386127327935/locations/global/workloadIdentityPools/github-pool/attribute.repository_owner/BroKisD"
```

The account `anz-trainning@...` already needs Artifact Registry write on `anz-repo` and Cloud Run deploy rights
(your `ci-cd.yml` uses it for exactly that). Apps run as the project's default compute account.

## The platform on Cloud Run

`service.yml` is the platform's own Cloud Run spec (the existing `ci-cd.yml` deploys it on push to `main`).
Create the secret it reads: `openssl rand -hex 32 | gcloud secrets create WEBHOOK_SECRET --data-file=-` and let the
platform's service account read it.

| Env var | Meaning |
|---|---|
| `DEMO_TEMPLATE_REPO` + `GCP_PROJECT_ID` | together they switch on **deploy mode** |
| `GCP_WIF_PROVIDER`, `GCP_SERVICE_ACCOUNT`, `GCP_ARTIFACT_REPO`, `GCP_REGION` | the fixed deploy identity ("static" mode; region defaults to `asia-southeast1`) |
| `WEBHOOK_URL` | `https://<service>-<project number>.<region>.run.app/api/webhooks/github` (the URL is deterministic) |
| `WEBHOOK_SECRET` | root secret; each repo gets a key derived from it, valid for that repo only |
| `DEPLOY_TIMEOUT` | default `15m`: a deploy silent for this long is marked failed |

Without `GCP_PROJECT_ID` the platform stays in demo mode (clone, mock tests, merge, no deploy); `REPO_ONLY=true`
stops after the repo is created.

**Why `service.yml` pins one instance with CPU always on:** each project runs in a background goroutine and the
approval wait lives in memory, so default Cloud Run settings (CPU only during requests, several instances)
would freeze runs and lose approvals. It costs one idle instance.

## Platform settings are derived in CI

Nothing is set by hand on the Cloud Run service and no extra secrets are needed. On every push to `main`,
`ci-cd.yml` runs `scripts/render-service.py`, which adds the deploy-mode settings to `service.yml` (on the runner
only) before `gcloud run services replace`. The values come from what the workflow already uses:

| Setting | Source |
|---|---|
| `GCP_PROJECT_ID` | the `GCP_PROJECT_ID` secret |
| `GCP_REGION`, `GCP_ARTIFACT_REPO` | `asia-southeast1` and `anz-repo`, set in the workflow (change them there) |
| `GCP_WIF_PROVIDER`, `GCP_SERVICE_ACCOUNT` | the existing `WIF_PROVIDER` and `WIF_SERVICE_ACCOUNT` secrets |
| `DEMO_TEMPLATE_REPO` | this repo's own URL |

It also pins one always-on instance (min = max = 1, CPU not throttled). The step fails with the list of missing
values if one is empty.

`ENCRYPTION_MASTER_KEY` is read from **Secret Manager**, like `API_KEY` and the DB secrets: create a secret named
`ENCRYPTION_MASTER_KEY` (64 hex characters, `openssl rand -hex 32`; console works) and let the runtime service account
read it (`Secret Manager Secret Accessor`). Keep the value: changing it makes stored GitHub tokens unreadable.

### Encrypting stored tokens with Cloud KMS (envelope encryption)

Set `KMS_KEY_NAME` to a Cloud KMS key and the service stops using one shared key. Each stored credential gets its own
random data key (DEK); KMS wraps the DEK with a key that never leaves KMS (the KEK). The stored value looks like
`v2.<kms key>.<wrapped DEK>.<ciphertext>`. The user ID and provider are bound into it, so a value copied into another
row fails to decrypt.

```
gcloud services enable cloudkms.googleapis.com
gcloud kms keyrings create anz-keys --location=<region>
gcloud kms keys create pat-kek --keyring=anz-keys --location=<region> --purpose=encryption \
  --rotation-period=90d --next-rotation-time=$(date -u -d '+90 days' +%Y-%m-%dT%H:%M:%SZ)
gcloud kms keys add-iam-policy-binding pat-kek --keyring=anz-keys --location=<region> \
  --member=serviceAccount:<runtime-sa> --role=roles/cloudkms.cryptoKeyEncrypterDecrypter
```

Then set `KMS_KEY_NAME` to the key's full resource name:
`projects/<project id>/locations/<region>/keyRings/anz-keys/cryptoKeys/pat-kek`
(`gcloud kms keys describe pat-kek --keyring=anz-keys --location=<region> --format='value(name)'` prints it; the
`/cryptoKeyVersions/N` suffix must **not** be included).

- **CI/CD:** add it as a GitHub *repository variable* (Settings -> Secrets and variables -> Actions -> **Variables**).
  It is a resource name, not a secret. `ci-cd.yml` passes it to `scripts/render-service.py`, which puts it on the
  Cloud Run service. Leave the variable unset and the deploy keeps using `ENCRYPTION_MASTER_KEY` as before.
- **Local:** put `KMS_KEY_NAME` in `.env` (needs `gcloud auth application-default login` with access to the key).
- **IAM:** the role goes to the Cloud Run **runtime** service account, not the WIF deployer account.

- **Existing tokens keep working.** Values without the `v2.` prefix are still read with `ENCRYPTION_MASTER_KEY`, so keep
  that secret while old rows exist. New and updated credentials are written as `v2`. Without `KMS_KEY_NAME` nothing changes.
- **Rotation.** KMS adds key versions on schedule; old values still unwrap. Each value records which key wrapped it, so
  moving to a different key later means re-wrapping the stored DEKs, not re-encrypting the tokens.
- **Never destroy a key version that wraps stored values:** they become unreadable.

`DEMO_TEMPLATE_REPO` is the repo itself (`github.context.repository`). The step fails with the list of missing
secrets if one is absent. It also pins one always-on instance (min = max = 1, CPU not throttled).

## Real Claude generation (instead of the template)

By default deploy and demo mode clone `DEMO_TEMPLATE_REPO`. With `GENERATOR=claude` the platform runs the real
`claude` CLI to write the app, runs `go vet` and `go test` on it (up to 2 attempts), then opens the PR as usual.
Design: `docs/superpowers/specs/2026-12-08-real-claude-generation-design.md`.

1. Create the token: run `claude setup-token` on a machine logged in to the Claude subscription you want to use.
2. Store it in **Secret Manager** as a secret named `CLAUDE_CODE_OAUTH_TOKEN`, and let the runtime service account
   read it (`Secret Manager Secret Accessor`).
3. Add the GitHub repository **variable** `GENERATOR` with the value `claude` (Settings -> Secrets and variables ->
   Actions -> Variables). Push to `main`. `render-service.py` then adds `GENERATOR`, the secret reference and a
   bigger service (2 CPU, 4Gi, because generated files live in memory-backed `/tmp`). With the variable unset
   nothing changes and the secret is not needed.
4. Locally: put `GENERATOR=claude` and `CLAUDE_CODE_OAUTH_TOKEN=...` in `.env`; `docker compose` passes both to the app (the image has the CLI and Go). Running the binary directly needs `claude` and Go on `PATH` and the variables exported.

Things to know:
- The token belongs to a subscription, so runs count against that plan's usage limits. Check Anthropic's terms for
  automated use of a subscription token; this is meant for a personal demo.
- Generated apps are kept tiny on purpose (standard library only, one `main.go` and one `main_test.go`, about
  100 lines). A run is capped at 5 minutes per generation, 2 attempts, 25 minutes for the whole step.
- The generated tests run inside the platform container, which has the runtime service account. Only for trusted users.
- If the token is wrong or expired the project fails with the end of the CLI's output (token redacted). Test it a day before a demo.
- `go vet` / `go test` run without the credentials, and a run whose generated files contain the token is refused instead of pushed.

**Demo prompt** (hello with a health check; safest to generate and test):

> A tiny Go web service using only the standard library. GET / returns a greeting that uses the name from the ?name= query parameter (default "world"), for example "Hello, world!". GET /health returns the text "ok" with status 200. Include a test for both endpoints.

If a live run fails, retry the project with the same prompt.

## No webhook: the platform follows the run on GitHub

If GitHub cannot call the platform (or you just don't want the webhook), leave **both** `WEBHOOK_URL` and
`WEBHOOK_SECRET` unset in deploy mode. The platform then polls the repo's deploy run through the GitHub API (every
5 s) and moves `current_step` through `building -> testing -> deploying`, then `success` with `live_url` (read from
a `live_url` notice the workflow prints) or `failed` with the stage that failed. New repos get no webhook variable
or secret. The platform only needs outbound access to `api.github.com`; the token needs the `repo` scope (which
covers reading Actions runs). `ENCRYPTION_MASTER_KEY` is still required: it encrypts the stored GitHub tokens.
Setting only one of the two webhook values is an error.

## Use it (API)

`POST /api/projects` -> `GET /api/projects/{id}` until `waiting_for_approval` -> `POST /api/projects/{id}/approve`.
After the merge the status stays `deploying` while `current_step` moves `merged -> building -> testing -> deploying`,
then `success` with `live_url`. `POST /api/projects/{id}/deploy` re-deploys a finished project.
`TestLive_Platform` drives a deployed platform this way (`PLATFORM_URL`, `API_KEY`, `GITHUB_TOKEN`).

## Alternative: let the platform create the GCP setup

Leave `GCP_WIF_PROVIDER` / `GCP_SERVICE_ACCOUNT` unset and set `GCP_ALLOWED_GITHUB_OWNERS` instead. The platform then
creates its own registry, deployer account, a role-less runtime account, a Workload Identity pool and one trust binding
per repo. It needs the roles from `scripts/grant-platform-roles.sh`; `TestLive_GCPProvision` runs just that part.

## Known limits

- **Isolation:** every app gets its own repo and its own Cloud Run service, but all share the deployer account. In
  static mode that is `anz-trainning@...`, which also deploys the platform: a workflow in any trusted repo can replace
  any service in the project, including the platform. Fine while the only trusted account is yours; for anything shared,
  deploy the apps into a separate GCP project. In static mode apps also run as the default compute account.
- Deleting a project does not delete its repo, service or IAM binding.
- Two deploys of one repo never run at once (`concurrency` cancels the older run).
- A deploy silent for `DEPLOY_TIMEOUT` is marked failed; if its run then really succeeds, the success still wins.
