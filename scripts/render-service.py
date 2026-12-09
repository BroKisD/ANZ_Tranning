#!/usr/bin/env python3
"""Adds the platform's deploy-mode settings to service.yml before CI deploys it.

The values come from GitHub Actions secrets (passed in as environment variables), so
nothing is committed and nothing has to be set by hand on the Cloud Run service:

  required: GCP_PROJECT_ID GCP_REGION GCP_ARTIFACT_REPO GCP_WIF_PROVIDER GCP_SERVICE_ACCOUNT DEMO_TEMPLATE_REPO
            TEMPORAL_ADDRESS TEMPORAL_NAMESPACE   (Temporal Cloud endpoint and namespace)

Optional: GENERATOR=claude (real Claude generation). It adds GENERATOR, a reference to the Secret Manager secret
CLAUDE_CODE_OAUTH_TOKEN, and a bigger service (2 CPU, 4Gi: generated files live in memory-backed /tmp). Without it
none of that is added, so a deploy that does not use it never needs the secret.

Optional: KMS_KEY_NAME (a Cloud KMS key; stored credentials are then envelope-encrypted). Passed through only when set,
so a deploy without it behaves as before.

Optional: GENERATOR=cloudrun-job (generation runs in a Cloud Run Job, see docs/cloud-run-job.md). It adds GENERATOR,
GENERATE_JOB_NAME (full job resource name) and GENERATE_BUCKET, which are then required, and GENERATE_JOB_TIMEOUT when set.
The server runs no Claude in this mode, so it gets no Claude secret and no bigger service.

ENCRYPTION_MASTER_KEY and TEMPORAL_API_KEY are read from the Secret Manager secrets of the same name
(like the other secrets in service.yml); they are referenced, never copied.

It also pins one always-on instance with CPU always allocated: the Temporal worker runs in this
process and must keep polling for work between requests.
Usage: render-service.py service.yml   (edits the file in place)
"""
import os
import sys

import yaml

REQUIRED = ["GCP_PROJECT_ID", "GCP_REGION", "GCP_ARTIFACT_REPO", "GCP_WIF_PROVIDER", "GCP_SERVICE_ACCOUNT", "DEMO_TEMPLATE_REPO",
            "TEMPORAL_ADDRESS", "TEMPORAL_NAMESPACE"]
OPTIONAL = ["KMS_KEY_NAME"]  # added only when non-empty
SECRET_REFS = ["ENCRYPTION_MASTER_KEY", "TEMPORAL_API_KEY"]  # Secret Manager secrets, latest version
CLAUDE_SECRET = "CLAUDE_CODE_OAUTH_TOKEN"  # a Secret Manager secret, referenced only when GENERATOR=claude
CLAUDE_LIMITS = {"cpu": "2", "memory": "4Gi"}
JOB_REQUIRED = ["GENERATE_JOB_NAME", "GENERATE_BUCKET"]  # required when GENERATOR=cloudrun-job
JOB_OPTIONAL = ["GENERATE_JOB_TIMEOUT"]  # added only when non-empty


def main(path):
    missing = [k for k in REQUIRED if not os.environ.get(k, "").strip()]
    if missing:
        sys.exit("missing GitHub Actions secret(s): " + ", ".join(missing))

    with open(path) as f:
        doc = yaml.safe_load(f)
    tmpl = doc["spec"]["template"]
    container = tmpl["spec"]["containers"][0]

    optional = [k for k in OPTIONAL if os.environ.get(k, "").strip()]
    names = REQUIRED + optional + SECRET_REFS
    # drop every managed name, optional ones included, so a removed KMS_KEY_NAME does not linger
    generator = os.environ.get("GENERATOR", "").strip()
    if generator not in ("", "claude", "demo", "cloudrun-job"):
        # a typo would otherwise be dropped silently and the deploy would quietly keep the template clone
        sys.exit("GENERATOR must be 'claude', 'demo' or 'cloudrun-job' (or unset), got %r" % generator)
    claude = generator == "claude"
    job = generator == "cloudrun-job"
    if job:
        missing = [k for k in JOB_REQUIRED if not os.environ.get(k, "").strip()]
        if missing:
            sys.exit("GENERATOR=cloudrun-job needs: " + ", ".join(missing))
    managed = REQUIRED + OPTIONAL + SECRET_REFS + ["GENERATOR", CLAUDE_SECRET] + JOB_REQUIRED + JOB_OPTIONAL
    env = [e for e in container.get("env", []) if e.get("name") not in managed]
    env += [{"name": k, "value": os.environ[k].strip()} for k in REQUIRED + optional]
    env += [{"name": k, "valueFrom": {"secretKeyRef": {"name": k, "key": "latest"}}} for k in SECRET_REFS]
    if claude:
        env.append({"name": "GENERATOR", "value": "claude"})
        env.append({"name": CLAUDE_SECRET, "valueFrom": {"secretKeyRef": {"name": CLAUDE_SECRET, "key": "latest"}}})
        container.setdefault("resources", {}).setdefault("limits", {}).update(CLAUDE_LIMITS)
        names = names + ["GENERATOR", CLAUDE_SECRET]
    if job:
        env.append({"name": "GENERATOR", "value": "cloudrun-job"})
        job_names = JOB_REQUIRED + [k for k in JOB_OPTIONAL if os.environ.get(k, "").strip()]
        env += [{"name": k, "value": os.environ[k].strip()} for k in job_names]
        names = names + ["GENERATOR"] + job_names
    container["env"] = env

    ann = tmpl.setdefault("metadata", {}).setdefault("annotations", {})
    ann["autoscaling.knative.dev/minScale"] = "1"
    ann["autoscaling.knative.dev/maxScale"] = "1"
    ann["run.googleapis.com/cpu-throttling"] = "false"

    with open(path, "w") as f:
        yaml.safe_dump(doc, f, sort_keys=False)
    print("service.yml: added %s" % ", ".join(names))  # names only, never values


if __name__ == "__main__":
    if len(sys.argv) != 2:
        sys.exit(__doc__)
    main(sys.argv[1])
