#!/usr/bin/env python3
"""Start vLLM with the selected SparkClaw catalog capacity."""

from __future__ import annotations

import json
import os
import pathlib
import sys
from typing import Any


DEFAULT_CATALOG = "/opt/sparkclaw/model.profiles.json"


def _required_object(value: Any, label: str) -> dict[str, Any]:
    if not isinstance(value, dict):
        raise ValueError(f"{label} must be an object")
    return value


def resolve_physical_model(catalog_path: str, profile_id: str, lane: str) -> dict[str, Any]:
    if not profile_id.strip():
        raise ValueError("SPARKCLAW_MODEL_CAPACITY_PROFILE is required")
    if not lane.strip():
        raise ValueError("SPARKCLAW_MODEL_CAPACITY_LANE is required")
    try:
        catalog = json.loads(pathlib.Path(catalog_path).read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        raise ValueError(f"load model capacity catalog: {exc}") from exc
    profiles = _required_object(_required_object(catalog, "capacity catalog").get("profiles"), "capacity profiles")
    profile = _required_object(profiles.get(profile_id), f"capacity profile {profile_id!r}")
    if profile.get("executable") is not True:
        raise ValueError(f"capacity profile {profile_id!r} is not executable")
    if profile.get("mock") is True:
        raise ValueError(f"capacity profile {profile_id!r} is a mock profile and cannot launch a model server")
    lanes = _required_object(profile.get("lanes"), f"capacity profile {profile_id!r} lanes")
    lane_config = _required_object(lanes.get(lane), f"capacity lane {lane!r}")
    physical_id = lane_config.get("physical_model")
    if not isinstance(physical_id, str) or not physical_id.strip():
        raise ValueError(f"capacity lane {lane!r} has no physical model")
    physical_models = _required_object(profile.get("physical_models"), f"capacity profile {profile_id!r} physical models")
    physical = _required_object(physical_models.get(physical_id), f"physical model {physical_id!r}")
    context_tokens = physical.get("context_tokens")
    if isinstance(context_tokens, bool) or not isinstance(context_tokens, int) or context_tokens <= 0:
        raise ValueError(f"physical model {physical_id!r} context_tokens must be a positive integer")
    return physical


def resolve_context_tokens(catalog_path: str, profile_id: str, lane: str) -> int:
    return resolve_physical_model(catalog_path, profile_id, lane)["context_tokens"]


# Launch flags that belong to the served model rather than to the deployment.
# The profile's serving block owns them; a caller must not pass them too.
PROFILE_OWNED_FLAGS = ("--reasoning-parser", "--tool-call-parser", "--enable-auto-tool-choice")


def _string(value: Any, label: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise ValueError(f"{label} must be a non-empty string")
    return value


def serving_args(physical: dict[str, Any]) -> list[str]:
    """vLLM arguments the physical model's serving block contributes."""
    serving = physical.get("serving")
    if serving is None:
        return []
    serving = _required_object(serving, "serving")
    model_args = serving.get("model_args", [])
    if not isinstance(model_args, list) or not all(isinstance(item, str) and item for item in model_args):
        raise ValueError("serving.model_args must be a list of non-empty strings")
    args = list(model_args)
    if "reasoning_parser" in serving:
        args += ["--reasoning-parser", _string(serving["reasoning_parser"], "serving.reasoning_parser")]
    if "tool_call_parser" in serving:
        args += ["--enable-auto-tool-choice", "--tool-call-parser", _string(serving["tool_call_parser"], "serving.tool_call_parser")]
    return args


def serving_env(physical: dict[str, Any]) -> dict[str, str]:
    serving = physical.get("serving") or {}
    env = _required_object(serving, "serving").get("env", {})
    env = _required_object(env, "serving.env")
    for key, value in env.items():
        if not isinstance(value, str):
            raise ValueError(f"serving.env.{key} must be a string")
    return dict(env)


def serving_checkpoint(physical: dict[str, Any]) -> str:
    serving = _required_object(physical.get("serving") or {}, "serving")
    return _string(serving.get("checkpoint"), "serving.checkpoint")


def speculative_method(physical: dict[str, Any]) -> str:
    serving = _required_object(physical.get("serving") or {}, "serving")
    method = serving.get("speculative_method", "")
    if not isinstance(method, str):
        raise ValueError("serving.speculative_method must be a string")
    return method


def vllm_command(arguments: list[str], context_tokens: int, profile_args: list[str] | None = None) -> list[str]:
    if "--max-model-len" in arguments:
        raise ValueError("--max-model-len must come from the SparkClaw capacity catalog")
    profile_args = profile_args or []
    owned = set(PROFILE_OWNED_FLAGS) | {item for item in profile_args if item.startswith("--")}
    duplicated = sorted(owned.intersection(arguments))
    if duplicated:
        raise ValueError(f"{', '.join(duplicated)} must come from the capacity profile's serving block")
    # Use vLLM's supported CLI instead of importing the deprecated API server
    # module directly. Recent vLLM releases parse the positional model as
    # ``model_tag`` in the module entry point but leave ModelConfig.model at its
    # Qwen3-0.6B default; ``vllm serve`` performs the required mapping.
    return ["vllm", "serve", *arguments, *profile_args, "--max-model-len", str(context_tokens)]


def main() -> int:
    # Helpers for scripts/serve_*.sh: --resolve-context | --resolve-serving-args |
    # --resolve-speculative-method | --resolve-checkpoint CATALOG --lane LANE.
    queries = {
        "--resolve-context": lambda physical: [str(physical["context_tokens"])],
        "--resolve-serving-args": serving_args,
        "--resolve-checkpoint": lambda physical: [serving_checkpoint(physical)],
        "--resolve-speculative-method": lambda physical: [speculative_method(physical)],
    }
    if len(sys.argv) == 5 and sys.argv[1] in queries and sys.argv[3] == "--lane":
        try:
            physical = resolve_physical_model(sys.argv[2], os.environ.get("SPARKCLAW_MODEL_CAPACITY_PROFILE", ""), sys.argv[4])
            for line in queries[sys.argv[1]](physical):
                print(line)
        except ValueError as exc:
            print(f"model capacity configuration error: {exc}", file=sys.stderr)
            return 2
        return 0
    try:
        physical = resolve_physical_model(
            os.environ.get("SPARKCLAW_MODEL_CAPACITY_CATALOG", DEFAULT_CATALOG),
            os.environ.get("SPARKCLAW_MODEL_CAPACITY_PROFILE", ""),
            os.environ.get("SPARKCLAW_MODEL_CAPACITY_LANE", ""),
        )
        command = vllm_command(sys.argv[1:], physical["context_tokens"], serving_args(physical))
        checkpoint = (physical.get("serving") or {}).get("checkpoint")
        if checkpoint and sys.argv[1:2] != [checkpoint]:
            print(f"warning: serving {sys.argv[1:2]} with a profile written for {checkpoint}", file=sys.stderr)
        os.environ.update(serving_env(physical))
    except ValueError as exc:
        print(f"model capacity configuration error: {exc}", file=sys.stderr)
        return 2
    os.execvp(command[0], command)
    return 127


if __name__ == "__main__":
    raise SystemExit(main())
