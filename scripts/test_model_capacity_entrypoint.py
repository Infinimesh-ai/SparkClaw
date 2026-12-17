import importlib.util
import json
import pathlib
import tempfile
import unittest


ROOT = pathlib.Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location("model_capacity_entrypoint", ROOT / "scripts" / "model_capacity_entrypoint.py")
MODULE = importlib.util.module_from_spec(SPEC)
assert SPEC.loader is not None
SPEC.loader.exec_module(MODULE)


class ModelCapacityEntrypointTests(unittest.TestCase):
    def test_resolves_each_lane_from_the_selected_catalog_profile(self) -> None:
        catalog = ROOT / "configs" / "model.profiles.json"
        self.assertEqual(MODULE.resolve_context_tokens(str(catalog), "sparkclaw-product-v1", "fast"), 262144)
        self.assertEqual(MODULE.resolve_context_tokens(str(catalog), "sparkclaw-product-v1", "deep"), 262144)
        self.assertEqual(MODULE.resolve_context_tokens(str(catalog), "dgx-spark-dual-light-v1", "deep"), 65536)
        self.assertEqual(MODULE.resolve_context_tokens(str(catalog), "sparkclaw-product-v1", "guard"), 8192)
        self.assertEqual(MODULE.resolve_context_tokens(str(catalog), "sparkclaw-product-v1", "ocr"), 32768)

    def test_rejects_missing_zero_and_non_executable_capacity(self) -> None:
        fixtures = [
            ({"profiles": {}}, "missing"),
            ({"profiles": {"bad": {"executable": False}}}, "bad"),
            ({"profiles": {"bad": {"executable": True, "mock": True, "lanes": {"fast": {"physical_model": "p"}}, "physical_models": {"p": {"context_tokens": 4096}}}}}, "bad"),
            ({"profiles": {"bad": {"executable": True, "lanes": {"fast": {"physical_model": "p"}}, "physical_models": {"p": {"context_tokens": 0}}}}}, "bad"),
        ]
        for payload, profile in fixtures:
            with self.subTest(payload=payload):
                with tempfile.TemporaryDirectory() as directory:
                    path = pathlib.Path(directory) / "catalog.json"
                    path.write_text(json.dumps(payload), encoding="utf-8")
                    with self.assertRaises(ValueError):
                        MODULE.resolve_context_tokens(str(path), profile, "fast")

    def test_rejects_a_caller_supplied_physical_window(self) -> None:
        with self.assertRaisesRegex(ValueError, "must come from"):
            MODULE.vllm_command(["model", "--max-model-len", "1"], 32768)
        self.assertEqual(
            MODULE.vllm_command(["model", "--host", "0.0.0.0"], 32768)[-2:],
            ["--max-model-len", "32768"],
        )
        self.assertEqual(
            MODULE.vllm_command(["model"], 32768)[:3],
            ["vllm", "serve", "model"],
        )

    def test_serving_block_supplies_model_specific_flags(self) -> None:
        catalog = str(ROOT / "configs" / "model.profiles.json")
        qwen36 = MODULE.resolve_physical_model(catalog, "sparkclaw-product-v1", "fast")
        self.assertEqual(
            MODULE.serving_args(qwen36),
            ["--quantization", "modelopt", "--attention-backend", "flashinfer", "--moe-backend", "marlin",
             "--load-format", "fastsafetensors", "--reasoning-parser", "qwen3", "--enable-auto-tool-choice",
             "--tool-call-parser", "qwen3_xml"],
        )
        self.assertEqual(MODULE.speculative_method(qwen36), "qwen3_next_mtp")
        self.assertEqual(MODULE.serving_checkpoint(qwen36), "nvidia/Qwen3.6-35B-A3B-NVFP4")
        self.assertEqual(MODULE.serving_env(qwen36), {})
        for lane in ("fast", "deep"):
            qwen4 = MODULE.resolve_physical_model(catalog, "sparkclaw-product-qwen4-v1", lane)
            self.assertEqual(qwen4["context_tokens"], 262144)
            self.assertEqual(MODULE.serving_checkpoint(qwen4), "Qwen/Qwen4-35B-A3B-FP8")
            self.assertEqual(
                MODULE.serving_args(qwen4),
                ["--attention-config.indexer_kv_dtype", "fp8", "--reasoning-parser", "qwen4",
                 "--enable-auto-tool-choice", "--tool-call-parser", "qwen4"],
            )
            self.assertNotIn("--quantization", MODULE.serving_args(qwen4))
            self.assertEqual(MODULE.speculative_method(qwen4), "")
            self.assertEqual(MODULE.serving_env(qwen4), {"VLLM_USE_RUST_FRONTEND": "1"})
        guard = MODULE.resolve_physical_model(catalog, "sparkclaw-product-qwen4-v1", "guard")
        self.assertEqual(MODULE.serving_args(guard), [])

    def test_profile_flags_cannot_be_passed_twice(self) -> None:
        profile_args = ["--quantization", "modelopt", "--reasoning-parser", "qwen3"]
        with self.assertRaisesRegex(ValueError, "serving block"):
            MODULE.vllm_command(["model", "--quantization", "fp8"], 32768, profile_args)
        with self.assertRaisesRegex(ValueError, "serving block"):
            MODULE.vllm_command(["model", "--tool-call-parser", "x"], 32768, [])
        self.assertEqual(
            MODULE.vllm_command(["model", "--host", "0.0.0.0"], 32768, profile_args),
            ["vllm", "serve", "model", "--host", "0.0.0.0", *profile_args, "--max-model-len", "32768"],
        )


if __name__ == "__main__":
    unittest.main()
