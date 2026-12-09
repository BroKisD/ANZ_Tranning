import importlib.util
import os
import shutil
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import yaml

ROOT = Path(__file__).resolve().parent.parent
spec = importlib.util.spec_from_file_location("render_service", ROOT / "scripts" / "render-service.py")
render = importlib.util.module_from_spec(spec)
spec.loader.exec_module(render)

BASE_ENV = {
    "GCP_PROJECT_ID": "p", "GCP_REGION": "r", "GCP_ARTIFACT_REPO": "a", "GCP_WIF_PROVIDER": "w",
    "GCP_SERVICE_ACCOUNT": "s", "DEMO_TEMPLATE_REPO": "d", "TEMPORAL_ADDRESS": "t", "TEMPORAL_NAMESPACE": "n",
}


def run(extra=None, path=None):
    """Render a copy of service.yml (or `path`) and return (path, container)."""
    if path is None:
        path = os.path.join(tempfile.mkdtemp(), "service.yml")
        shutil.copy(ROOT / "service.yml", path)
    with mock.patch.dict(os.environ, {**BASE_ENV, **(extra or {})}, clear=True):
        render.main(path)
    doc = yaml.safe_load(open(path))
    return path, doc["spec"]["template"]["spec"]["containers"][0]


def env_by_name(c):
    return {e["name"]: e for e in c["env"]}


class RenderServiceGenerator(unittest.TestCase):
    def test_unset_changes_nothing(self):
        _, c = run()
        env = env_by_name(c)
        self.assertNotIn("GENERATOR", env)
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", env)
        original = yaml.safe_load(open(ROOT / "service.yml"))["spec"]["template"]["spec"]["containers"][0]
        self.assertEqual(c["resources"], original["resources"])

    def test_claude_adds_secret_ref_and_resources(self):
        _, c = run({"GENERATOR": "claude"})
        env = env_by_name(c)
        self.assertEqual(env["GENERATOR"]["value"], "claude")
        self.assertEqual(env["CLAUDE_CODE_OAUTH_TOKEN"]["valueFrom"]["secretKeyRef"],
                         {"name": "CLAUDE_CODE_OAUTH_TOKEN", "key": "latest"})
        self.assertEqual(c["resources"]["limits"], {"cpu": "2", "memory": "4Gi"})

    def test_removing_the_variable_removes_the_entries(self):
        path, _ = run({"GENERATOR": "claude"})
        _, c = run(path=path)
        env = env_by_name(c)
        self.assertNotIn("GENERATOR", env)
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", env)

    def test_unknown_value_is_rejected_not_silently_ignored(self):
        for bad in ("Claude", "claud", "true"):
            with self.assertRaises(SystemExit, msg=bad):
                run({"GENERATOR": bad})

    def test_demo_is_accepted_and_adds_nothing(self):
        _, c = run({"GENERATOR": "demo"})
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", env_by_name(c))


JOB = {"GENERATOR": "cloudrun-job",
       "GENERATE_JOB_NAME": "projects/p/locations/r/jobs/j", "GENERATE_BUCKET": "b"}


class RenderServiceCloudRunJob(unittest.TestCase):
    def test_adds_generator_job_and_bucket_without_claude_secret_or_bigger_service(self):
        _, c = run(JOB)
        env = env_by_name(c)
        self.assertEqual(env["GENERATOR"]["value"], "cloudrun-job")
        self.assertEqual(env["GENERATE_JOB_NAME"]["value"], "projects/p/locations/r/jobs/j")
        self.assertEqual(env["GENERATE_BUCKET"]["value"], "b")
        self.assertNotIn("CLAUDE_CODE_OAUTH_TOKEN", env)
        original = yaml.safe_load(open(ROOT / "service.yml"))["spec"]["template"]["spec"]["containers"][0]
        self.assertEqual(c["resources"], original["resources"])  # the server does not run Claude here

    def test_timeout_is_passed_only_when_set(self):
        _, c = run(JOB)
        self.assertNotIn("GENERATE_JOB_TIMEOUT", env_by_name(c))
        _, c = run({**JOB, "GENERATE_JOB_TIMEOUT": "21m"})
        self.assertEqual(env_by_name(c)["GENERATE_JOB_TIMEOUT"]["value"], "21m")

    def test_job_and_bucket_are_required(self):
        for missing in ("GENERATE_JOB_NAME", "GENERATE_BUCKET"):
            extra = {k: v for k, v in JOB.items() if k != missing}
            with self.assertRaises(SystemExit, msg=missing):
                run(extra)

    def test_switching_back_removes_every_entry(self):
        path, _ = run({**JOB, "GENERATE_JOB_TIMEOUT": "21m"})
        _, c = run(path=path)
        env = env_by_name(c)
        for name in ("GENERATOR", "GENERATE_JOB_NAME", "GENERATE_BUCKET", "GENERATE_JOB_TIMEOUT"):
            self.assertNotIn(name, env)


if __name__ == "__main__":
    unittest.main()
