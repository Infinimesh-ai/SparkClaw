#!/usr/bin/env python3

from __future__ import annotations

import json
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile
import textwrap
import unittest


ROOT = Path(__file__).resolve().parents[1]
SCRIPT = ROOT / "scripts" / "deploy_remote.sh"
PROFILE = ROOT / "docker" / "env" / "sparkclaw.remote.env"
PRODUCT_PROFILE = ROOT / "docker" / "env" / "sparkclaw.product.env"


FAKE_DOCKER = r"""#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys

with Path(os.environ["REMOTE_DEPLOY_DOCKER_LOG"]).open("a", encoding="utf-8") as stream:
    stream.write(json.dumps(sys.argv[1:]) + "\n")
if sys.argv[1:] == ["compose", "version"]:
    print("Docker Compose version v2.40.0")
raise SystemExit(0)
"""

FAKE_CURL = r"""#!/usr/bin/env python3
print('{"ok":true,"auth_required":false,"model_mode":"external","state_backend":"postgres","credential_vault":{"ready":true,"state":"ready"}}')
"""

FAKE_BROWSER_SETUP = r"""#!/usr/bin/env bash
set -euo pipefail
printf '%s\n' "$*" >>"$REMOTE_DEPLOY_BROWSER_LOG"
"""

FAKE_SYSTEMCTL = r"""#!/usr/bin/env python3
import os

print(os.environ["SPARKCLAW_TEST_BROWSER_PID"])
"""


class DeployRemoteTest(unittest.TestCase):
    def run_script(
        self,
        private_text: str,
        *args: str,
        input_text: str | None = None,
    ) -> tuple[subprocess.CompletedProcess[str], list[list[str]], str, list[str]]:
        with tempfile.TemporaryDirectory() as directory:
            temp_path = Path(directory)
            repository = temp_path / "repository"
            for part in ("scripts", "docker", "configs"):
                shutil.copytree(ROOT / part, repository / part, ignore=shutil.ignore_patterns("__pycache__"))
            shutil.copytree(ROOT / "apps/desktop/src", repository / "apps/desktop/src")
            for part in ("workspaces", "memory", "traces", "artifacts", "logs", "eval"):
                folder = repository / "data" / part
                folder.mkdir(parents=True)
                (folder / ".gitkeep").touch()
            private_env = temp_path / ".env.remote"
            if "--check" in args:
                webchat_port = "18790"
                for line in private_text.splitlines():
                    if line.startswith("SPARKCLAW_WEBCHAT_PORT="):
                        webchat_port = line.split("=", 1)[1]
                runtime_dir = repository / "data" / "runtime"
                runtime_dir.mkdir(mode=0o700)
                (runtime_dir / "local-workbench.json").write_text(json.dumps({
                    "schema_version": 1, "origin": f"http://127.0.0.1:{webchat_port}", "deployment_id": "deployment-test",
                }), encoding="utf-8")
                (runtime_dir / "desktop-client.json").write_text(json.dumps({
                    "schema_version": 1, "deployment_id": "deployment-test", "client_id": "client-desktop-test",
                    "owner_id": "owner", "client_name": "SparkClaw Desktop Test", "token": "x" * 48,
                }), encoding="utf-8")
                (runtime_dir / "local-management.json").write_text(json.dumps({
                    "schema_version": 1, "deployment_id": "deployment-test", "client_id": "local_management_test",
                    "owner_id": "owner", "client_name": "Local management test", "token": "m" * 48,
                }), encoding="utf-8")
                for runtime_file in runtime_dir.iterdir():
                    runtime_file.chmod(0o600)
                (runtime_dir / "management").mkdir(mode=0o700)
                private_text = (
                    "SPARKCLAW_DEPLOYMENT_ID=deployment-test\n"
                    "SPARKCLAW_DESKTOP_CLIENT_FILE=/run/sparkclaw/runtime/desktop-client.json\n"
                    f"SPARKCLAW_LOCAL_WORKBENCH_RUNTIME_DIR={runtime_dir}\n"
                    + private_text
                )
            private_env.write_text(private_text, encoding="utf-8")
            docker = temp_path / "docker"
            curl = temp_path / "curl"
            browser_setup = temp_path / "setup-browser.sh"
            systemctl = temp_path / "systemctl"
            docker.write_text(textwrap.dedent(FAKE_DOCKER), encoding="utf-8")
            curl.write_text(textwrap.dedent(FAKE_CURL), encoding="utf-8")
            browser_setup.write_text(textwrap.dedent(FAKE_BROWSER_SETUP), encoding="utf-8")
            systemctl.write_text(textwrap.dedent(FAKE_SYSTEMCTL), encoding="utf-8")
            for executable in (docker, curl, browser_setup, systemctl):
                executable.chmod(0o755)
            docker_log = temp_path / "docker.jsonl"
            browser_log = temp_path / "browser.log"
            environment = os.environ.copy()
            environment.update(
                {
                    "DOCKER_BIN": str(docker),
                    "PATH": f"{temp_path}:{environment['PATH']}",
                    "REMOTE_DEPLOY_DOCKER_LOG": str(docker_log),
                    "REMOTE_DEPLOY_BROWSER_LOG": str(browser_log),
                    "SPARKCLAW_BROWSER_SETUP": str(browser_setup),
                    "SPARKCLAW_TEST_BROWSER_PID": str(os.getpid()),
                    "XDG_CONFIG_HOME": str(temp_path / "config"),
                }
            )
            result = subprocess.run(
                ["bash", str(repository / "scripts/deploy_remote.sh"), "--env-file", str(private_env), *args],
                cwd=repository,
                env=environment,
                input=input_text,
                check=False,
                capture_output=True,
                text=True,
                timeout=20,
            )
            boundary = repository / "data/workspaces/.sparkclaw-deployment.json"
            if result.returncode == 0 and "--check" not in args:
                self.assertTrue(boundary.exists(), "fresh clone successful deployment records email baseline")
            else:
                self.assertFalse(boundary.exists(), "failed/check-only deployment cannot record success")
            docker_calls = []
            if docker_log.exists():
                docker_calls = [json.loads(line) for line in docker_log.read_text().splitlines()]
            browser_calls = browser_log.read_text().splitlines() if browser_log.exists() else []
            return result, docker_calls, private_env.read_text(encoding="utf-8"), browser_calls

    def test_remote_profile_versions_endpoints_and_leaves_thinking_to_capacity_profile(self) -> None:
        values = {}
        for path in (PRODUCT_PROFILE, PROFILE):
            values.update(
                line.split("=", 1)
                for line in path.read_text(encoding="utf-8").splitlines()
                if line and not line.startswith("#")
            )

        # The thinking switch is a trait of the capacity profile's physical model.
        self.assertNotIn("SPARKCLAW_MODEL_DISABLE_THINKING", values)
        self.assertEqual(values["SPARKCLAW_MODEL_CAPACITY_PROFILE"], "sparkclaw-product-v1")
        self.assertEqual(values["SPARKCLAW_WORKFLOW_STAGE_EVIDENCE_MAX_BYTES"], "0")
        self.assertEqual(values["SPARKCLAW_WORKFLOW_RUN_OBSERVATION_COMPACTION_BYTES"], "72000")
        self.assertEqual(values["SPARKCLAW_WORKFLOW_RUN_MAX_OBSERVATION_BYTES"], "96000")
        self.assertEqual(values["SPARKCLAW_SPEECH_BASE_URL"], "https://sparkclaw.infinimesh.cloud/asr")

    def test_deploy_keeps_profile_defaults_out_of_private_env(self) -> None:
        result, calls, final_env, browser_calls = self.run_script("SPARKCLAW_WEBCHAT_PORT=19876\n")

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("deployment complete", result.stdout)
        self.assertIn("SPARKCLAW_WEBCHAT_PORT=19876\n", final_env)
        self.assertIn("SPARKCLAW_CONTAINER_UID=", final_env)
        self.assertIn("SPARKCLAW_CONTAINER_GID=", final_env)
        self.assertIn("SPARKCLAW_SANDBOX_HOST_WORKSPACE_ROOT=", final_env)
        self.assertNotIn("SPARKCLAW_WEBCHAT_PROXY_TOKEN=", final_env)
        self.assertRegex(final_env, r"(?m)^SPARKCLAW_DEPLOYMENT_ID=[0-9a-f-]+$")
        self.assertIn("SPARKCLAW_DESKTOP_CLIENT_FILE=/run/sparkclaw/runtime/desktop-client.json", final_env)
        for profile_key in (
            "SPARKCLAW_DEPLOYMENT_PROFILE",
            "SPARKCLAW_MODEL_CAPACITY_PROFILE",
            "SPARKCLAW_FAST_BASE_URL",
            "SPARKCLAW_EMBEDDING_BASE_URL",
            "SPARKCLAW_GUARD_BASE_URL",
            "SPARKCLAW_SPEECH_BASE_URL",
            "SPARKCLAW_OCR_BASE_URL",
        ):
            self.assertNotIn(f"{profile_key}=", final_env)
        self.assertTrue(any("stop" in call for call in calls))
        self.assertTrue(any("up" in call for call in calls))
        self.assertIn("", browser_calls)
        self.assertIn("--check", browser_calls)

    def test_check_does_not_change_containers_or_private_env(self) -> None:
        original = (
            "SPARKCLAW_WEBCHAT_PROXY_TOKEN=remote_check_webchat_proxy_token_0123456789abcd\n"
            "SPARKCLAW_WEBCHAT_PORT=19876\n"
        )
        result, calls, final_env, browser_calls = self.run_script(original, "--check")

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("deployment check passed", result.stdout)
        self.assertFalse(any("stop" in call or "up" in call or "exec" in call for call in calls))
        self.assertTrue(any("config" in call for call in calls))
        self.assertTrue(final_env.endswith(original))
        self.assertTrue(browser_calls)
        self.assertTrue(all(call == "--check" for call in browser_calls))

    def test_configure_writes_only_optional_api_credential(self) -> None:
        result, _, final_env, _ = self.run_script(
            "", "--configure", input_text="secret-token\n"
        )

        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn("OPENAI_API_KEY=secret-token\n", final_env)
        self.assertNotIn("SPARKCLAW_FAST_BASE_URL=", final_env)

    def test_local_endpoint_override_is_rejected_before_docker(self) -> None:
        result, calls, _, _ = self.run_script(
            "SPARKCLAW_FAST_BASE_URL=http://sparkclaw-fast:8001/v1\n"
            "SPARKCLAW_DEEP_BASE_URL=http://sparkclaw-fast:8001/v1\n",
            "--check",
        )

        self.assertNotEqual(result.returncode, 0)
        self.assertIn("must not use a local model address", result.stderr)
        self.assertEqual(calls, [])

    def test_existing_public_endpoint_override_is_preserved(self) -> None:
        original = (
            "SPARKCLAW_WEBCHAT_PROXY_TOKEN=remote_check_webchat_proxy_token_0123456789abcd\n"
            "SPARKCLAW_OCR_BASE_URL=https://models.example.com/ocr/v1\n"
            "SPARKCLAW_OCR_MODEL=custom/ocr\n"
        )
        result, calls, final_env, _ = self.run_script(original, "--check")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertTrue(final_env.endswith(original))
        self.assertTrue(any("config" in call for call in calls))


if __name__ == "__main__":
    unittest.main()
