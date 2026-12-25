#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
MODEL="${SPARKCLAW_FAST_MODEL_ID:-${SPARKCLAW_FAST_CHECKPOINT:-}}"
SERVED_NAME="${SPARKCLAW_FAST_SERVED_NAME:-sparkclaw-fast}"
HOST="${SPARKCLAW_FAST_HOST:-127.0.0.1}"
PORT="${SPARKCLAW_FAST_PORT:-8001}"
TENSOR_PARALLEL_SIZE="${SPARKCLAW_FAST_TENSOR_PARALLEL_SIZE:-1}"
CAPACITY_CATALOG="${SPARKCLAW_MODEL_CAPACITY_CATALOG:-$ROOT/configs/model.profiles.json}"
if [[ -z "$MODEL" ]]; then
  MODEL="$(python3 "$ROOT/scripts/model_capacity_entrypoint.py" --resolve-checkpoint "$CAPACITY_CATALOG" --lane fast)"
fi
MAX_MODEL_LEN="$(python3 "$ROOT/scripts/model_capacity_entrypoint.py" --resolve-context "$CAPACITY_CATALOG" --lane fast)"
# Model-specific flags (quantization, parsers, ...) and the MTP method come
# from the capacity profile's serving block.
PROFILE_ARGS="$(python3 "$ROOT/scripts/model_capacity_entrypoint.py" --resolve-serving-args "$CAPACITY_CATALOG" --lane fast)"
SPECULATIVE_METHOD="$(python3 "$ROOT/scripts/model_capacity_entrypoint.py" --resolve-speculative-method "$CAPACITY_CATALOG" --lane fast)"
GPU_MEMORY_UTILIZATION="${SPARKCLAW_FAST_GPU_MEMORY_UTILIZATION:-0.42}"
KV_CACHE_MEMORY_BYTES="${SPARKCLAW_FAST_KV_CACHE_MEMORY_BYTES:-}"
MAX_NUM_SEQS="${SPARKCLAW_FAST_MAX_NUM_SEQS:-4}"
SPECULATIVE_TOKENS="${SPARKCLAW_FAST_SPECULATIVE_TOKENS:-0}"
SPECULATIVE_CONFIG="${SPARKCLAW_FAST_SPECULATIVE_CONFIG:-}"
EXTRA_ARGS="${SPARKCLAW_FAST_EXTRA_ARGS:-}"

command -v vllm >/dev/null 2>&1 || {
  echo "vllm is not installed or not on PATH"
  exit 1
}

export VLLM_ALLOW_LONG_MAX_MODEL_LEN="${VLLM_ALLOW_LONG_MAX_MODEL_LEN:-1}"
# vLLM reports anonymous usage statistics to its project unless told not to.
# A local model service sends nothing out by default.
export VLLM_NO_USAGE_STATS="${VLLM_NO_USAGE_STATS:-1}"
export DO_NOT_TRACK="${DO_NOT_TRACK:-1}"

args=(
  serve "$MODEL"
  --host "$HOST"
  --port "$PORT"
  --served-model-name "$SERVED_NAME"
  --tensor-parallel-size "$TENSOR_PARALLEL_SIZE"
  --max-model-len "$MAX_MODEL_LEN"
  --gpu-memory-utilization "$GPU_MEMORY_UTILIZATION"
  --kv-cache-dtype fp8
  --max-num-batched-tokens 8192
  --trust-remote-code
  --enable-chunked-prefill
  --async-scheduling
  --enable-prefix-caching
)

while IFS= read -r argument; do
  [[ -n "$argument" ]] && args+=("$argument")
done <<<"$PROFILE_ARGS"

if [[ -n "$KV_CACHE_MEMORY_BYTES" ]]; then
  args+=(--kv-cache-memory-bytes "$KV_CACHE_MEMORY_BYTES")
fi

if [[ -n "$MAX_NUM_SEQS" ]]; then
  args+=(--max-num-seqs "$MAX_NUM_SEQS")
fi

if [[ -n "$SPECULATIVE_CONFIG" ]]; then
  args+=(--speculative-config "$SPECULATIVE_CONFIG")
elif [[ "$SPECULATIVE_TOKENS" != "0" ]]; then
  if [[ -z "$SPECULATIVE_METHOD" ]]; then
    echo "SPARKCLAW_FAST_SPECULATIVE_TOKENS needs serving.speculative_method in the capacity profile" >&2
    exit 1
  fi
  args+=(--speculative-config "{\"method\":\"$SPECULATIVE_METHOD\",\"num_speculative_tokens\":$SPECULATIVE_TOKENS}")
fi

if [[ -n "$EXTRA_ARGS" ]]; then
  # shellcheck disable=SC2206
  extra=( $EXTRA_ARGS )
  args+=("${extra[@]}")
fi

exec vllm "${args[@]}"
