# SparkClaw 模型加载方案

> 语言： [English](../../docs/model-loading.md) | 简体中文

本文记录 SparkClaw 在 DGX Spark 级硬件上的模型加载策略。它补充 [模型基线](../benchmarks/model_baseline.md) 中的实测证据，以及 [部署文档](deployment.md) 中的运行步骤。

简短结论：当前单机产品 runtime 会把 `Qwen/Qwen4-35B-A3B-FP8` 作为 `fast` MoE chat 模型，并同时加载 guard、Qwen3-ASR 语音转写与 OvisOCR2 文档适配器。逻辑 Deep Workflow profile 别名到同一个 Fast endpoint，因此不会启动 Deep 模型进程。可选的 dual-light 对照保留 `nvidia/Qwen3.6-35B-A3B-NVFP4`；原 Qwen3.6 实测只作为历史证据保留。

## 当前 Qwen4 基线

产品默认使用 `Qwen/Qwen4-35B-A3B-FP8` 与固定 digest 的
`vllm/vllm-openai:qwen4-arm64-cu132` 镜像（仅支持 ARM64）。在 GB10 上（2026-12-08，32K context、
8 GiB KV cache、4 条 sequence、关闭 MTP），模型加载占用 36.5 GiB，引擎进程约占 46 GiB。
产品形态的请求也在 262K context、8 GiB KV cache 下实测过。Compose 默认值
（`SPARKCLAW_FAST_GPU_MEMORY_UTILIZATION=0.42`，不固定 KV 大小），以及与 guard、ASR、OCR
同机常驻，尚未在 Qwen4 上实测；Local 部署前需要先核对这两项。

## 此前的 NVFP4 基线

上一次通过资格验证的 GB10 residency 基线使用 vLLM 0.24.0、32K context、8 GiB KV cache、
4 条 sequence，并关闭 MTP。当前产品契约已经要求 262K context 与 Remote 对齐；本地物理模型
资格验证和资源调整仍是后续工作，不存在自动回退到 32K 的路径。SparkClaw 只选择 NVIDIA
checkpoint 并设置运行容量；项目不覆盖 checkpoint
quantization metadata、activation scale、linear/MoE kernel、attention backend 或 KV-cache
dtype。vLLM 读取 checkpoint 的 ModelOpt 配置，并完整负责权重与激活的 dispatch。

`configs/model.profiles.json` 同时也是可执行容量事实源。每条所选 lane 解析一个物理模型的正数
`context_tokens`；SparkClaw vLLM entrypoint 把该值注入为 `--max-model-len`，并拒绝手工传入
同名参数。同一 profile 为逻辑 lane 分配少量 output capability class，供 Gateway 准入使用。
因此 context/output capacity 不会重复存在于加载环境文件中，非法所选 profile 会同时阻止
Gateway 与模型启动。

物理模型还记录各模型之间不同的特性，换模型只改 profile，不改代码：

- `thinking`（`off` 或 `on`）：Gateway 向该模型发送每个请求时使用的 chat template thinking
  开关。Fast 与 Deep 的物理模型必须设置。它取代已退役的 `SPARKCLAW_MODEL_DISABLE_THINKING`。
- `vision_grid_px`：一个视觉 token 边长对应的像素数，用于图片准入估算（Qwen3.6 为 28，
  Qwen4 为 32）。Fast 与 Deep 的物理模型必须设置。
- `serving`：该模型的 vLLM 启动特性，包括 `checkpoint`、可选的 `image`、`reasoning_parser`、
  `tool_call_parser`、`model_args`（例如量化参数）、MTP 用的可选 `speculative_method`，以及
  可选的 `env`。SparkClaw vLLM entrypoint 与 `scripts/serve_*.sh` 会追加这些参数；Compose
  命令只保留部署参数，不得重复这些参数。选择 checkpoint 不同的 profile 时，仍需相应设置
  `SPARKCLAW_FAST_MODEL_ID`/`SPARKCLAW_DEEP_MODEL_ID` 与 `SPARKCLAW_CHAT_VLLM_IMAGE`。

`sparkclaw-product-qwen4-v1` 是基于 Qwen4-35B-A3B-FP8、thinking 关闭的产品契约
（见 [Qwen4 模型项目调整](qwen4-model-adjustment.md)）。

Qwen3.6 NVFP4 checkpoint 声明 130 个 FP8 层和 161 个 `W4A16_NVFP4` 层；这些标签会原样交给 vLLM。
此前标准加载中，vLLM 对 W4A16 linear 使用其支持的 weight-only FP4 回退。该行为是可接受的：
模型 ID 包含 NVFP4，并不代表 SparkClaw 有权重新解释 activation precision。

chat 服务具有独立的 `SPARKCLAW_CHAT_VLLM_IMAGE` 默认值，因为 Qwen4
需要包含其模型类与 parser 的镜像，共享 image 不具备；dual-light NVFP4 对照另行设置 chat image。Guard、ASR 与 OCR 继续使用各自已验证的 runtime。
该派生 image 只增加 SparkClaw readiness helper，不包含 quantization compatibility hook
或 activation 处理代码。

## 历史 FP8 基线

早期 GB10 运行结果是：一次只加载一个 chat lane，128K context，vLLM，FP8 Qwen 模型，并且 MTP 设为 2 个 speculative tokens。这些数据只用于对比，不再是加载默认值。

| Lane | Model | Context | Model memory | KV cache | Model + KV | 实测表现 |
|---|---|---:|---:|---:|---:|---|
| `fast` | `Qwen/Qwen3.6-35B-A3B-FP8` | 131072 | 34.18 GiB | 59.55 GiB | 93.73 GiB | warm request 约 59-70 tok/s |
| `deep` | `Qwen/Qwen3.6-27B-FP8` | 131072 | 28.08 GiB | 63.98 GiB | 92.06 GiB | 约 13-18 tok/s |

重点是：full profile 的常驻消耗主要来自 KV cache reservation，而不只是模型权重。按当前实测 full settings，`fast + deep` 合计约 185.79 GiB，还没有算其他运行时开销，所以不能把单台 128 GB unified-memory 机器上的 full-context dual residency 当成可行默认方案。

之前 dual-residency 尝试看起来只差一点，是因为失败发生在一次增量分配上：`deep` 已加载后机器只剩 12.08 GiB，`fast` 启动路径又请求 12.16 GiB。这个 12.16 GiB 不是 `fast` 的完整成本，只是当时失败的那一段分配。

## 单机策略

单机默认使用 Local 拓扑与共享的 `sparkclaw-product-qwen4-v1` 容量 profile：

- 所有 Workflow 模型调用只运行一个 Fast chat endpoint。
- trace 保留逻辑 fast/deep profile 选择，但两个 profiles 都通过 `SPARKCLAW_DEEP_BASE_URL=http://sparkclaw-fast:8001/v1` 与 `SPARKCLAW_DEEP_MODEL=sparkclaw-fast` 指向 Fast。
- 产品启动路径不启动 `sparkclaw-deep` 容器。
- 专用 guard 保持小型并在产品 profile 中常驻，在 routing 或 tool execution 前审核
  owner prompt。原 Embedding lane 已于 2026-12-08 退役，路由使用 Fast 直接决策。
- Qwen3-ASR 作为有界语音转写 adapter 常驻。它不是 Model Router lane，只接受 Gateway
  已校验的音频请求。
- OvisOCR2 作为文档适配器保持常驻。它不是 Model Router lane，只为选中的文档图片提供
  有界且不可信的文本证据。

单机阶段的性能项保持保守：

- 不修改 quantization metadata 或 activation scale；checkpoint 的 mixed-precision 解释与
  kernel 选择完全由 vLLM 负责。
- chat endpoint 保持关闭 MTP；Qwen4 profile 未声明 MTP 方法。
- 单机方案不依赖 DFlash 或类似 attention/runtime 加速。
- 加速项放在 residency 稳定之后再评估。
- 每次修改 context、KV budget、MTP、serving image 或 model checkpoint 后，都重新跑 endpoint benchmark 和 golden eval。

## 当前产品容量 Profile

Local 与 Remote 统一使用 `sparkclaw-product-qwen4-v1` 容量契约：

- 共享产品契约：`docker/env/sparkclaw.product.env`
- Local 模型连接与资源：`docker/env/sparkclaw.local.env`
- Local 模型服务：`docker/compose.models.local.yaml`
- Profile 元数据：`configs/model.profiles.json`
- Local 模型启动 helper：`scripts/serve_models_compose.sh single-fast`

快捷方式会先停止此前运行的 Deep 容器，再通过一次 Compose 操作同时启动 Fast、
guard、ASR 和 OCR。正常产品入口是 `npm run start:local`，它会完成该模型组 reconcile，
再从共同产品 Compose 启动 PostgreSQL、Sandbox Runner、Gotenberg、Gateway 与 WebChat。
Remote 启动相同应用服务，只切换模型传输，因此不使用常驻 Fast endpoint。
修改目标组之前，启动脚本会验证每个容器存在、running、healthy，并使用当前 Compose
configuration hash。healthy/current 模型组会被保留；任一成员缺失、停止、不健康或配置漂移
时，完整目标组会先停止再 force-recreate。设置 `SPARKCLAW_FORCE_MODEL_RECREATE=true` 可对
健康模型组执行相同的完整刷新。产品启动或故障恢复不要直接使用 `docker start` 或
`docker restart`。

模型 checkpoint 与 Hugging Face 元数据继续持久化在 `data/models`。GPU 进程缓存与其分离：
vLLM/TorchInductor AOT 产物、Triton kernel、FlashInfer cache 与 NVIDIA runtime 注入都
留在可丢弃的容器实例中。整体重建会清除这些进程内缓存并刷新 GPU device 注入，但不会重新
下载 checkpoint。产品契约给两个逻辑 chat lane 统一提供 262,144-token context 与 Remote
output-class budget；guard、OCR 分别使用 8K、32K 契约。本地模型 entrypoint
接收同一 profile 并必须满足它。历史 32K/64K 双常驻测量只保留为 benchmark 证据，不构成
静默 fallback；本地 KV cache 与 residency 数值仍属于基础设施配置。模型启动会等待 Docker health。Fast health 会为每个模型进程
执行一次贴近生产负载的 chat completion：合成输入在 Qwen3.6 上约为 3.4K token（Qwen4 未重新计数），并强制
解码 480 token，在接收用户流量前覆盖长 prompt 的冷路径。Guard health 保留较小的有界
chat completion。readiness helper 被复制进配置的 vLLM 镜像派生出的本地镜像，因此
healthcheck 不依赖 checkout source file 的 bind mount。两个 probe 都把完成 marker 存放在
专用的容器本地 tmpfs，并绑定到模型、预热形状和当前服务进程启动时刻。成功 warmup 后 marker
持久化是 best-effort；tmpfs 不可写时 readiness 仍成功，但后续 probe 可能再次 warmup。只有
准确进程完成预热且 marker 成功保存后，周期检查才改用轻量模型列表。

Qwen3-ASR 是 speech adapter，不是 Model Router lane。Local 模型组通过
`docker/compose.models.local.yaml` 在端口 `8006` 加载 `Qwen/Qwen3-ASR-0.6B`；派生 vLLM 镜像补充
有界音频依赖，模型使用共享 Hugging Face cache。服务分配显式 2 GiB KV cache：
五服务冷启动的 encoder profiling 后，仅依赖 utilization 的分配算出
`-10.24 GiB` 可用 cache。Gateway 通过匹配的 ASR 环境启用 OpenAI-compatible
transcription adapter。使用固定 cache 后，vLLM 报告初始空闲 44.55 GiB、
18,720 cached tokens，8K 下预计并发 2.29x；整个五服务 force-recreate 中
ASR 在 92 秒后 healthy，1 秒 WAV 转写冒烟请求也成功完成。

OvisOCR2 同样是 document adapter，而不是 Model Router lane。Local 模型组
会通过 `docker/compose.models.local.yaml` 在端口 `8007` 将 `ATH-MaaS/OvisOCR2` 与 Fast、
guard、ASR 一起加载。该服务定义固定使用
模型文档要求的 vLLM `0.22.1`，关闭 thinking、使用确定性生成，并由 Gateway 限制响应 byte、
并发和队列；生成 token budget 来自 profile 的 `ocr_document` output class，同时给 OCR 分配
固定 2 GiB KV cache。在 GB10 上，只有先停止已常驻的模型服务，
再一起加载 Fast、embedding、guard 和 OCR，组合启动才验证成功；当前产品启动在该原子组中
继续加入 ASR。直接向已常驻栈增加 OCR
会在 CUDA 初始化阶段失败。OvisOCR2 随后成功加载 1.72 GiB 权重，但仅设置
`gpu-memory-utilization=0.12` 会算出 -1.96 GiB 可用 KV cache，因此显式 2 GiB KV cache
是该 profile 的必需配置，不是可选调优。设置后 vLLM 报告初始空闲 53.26 GiB、2 GiB cache
可容纳 164,352 tokens，预计 32K 并发为 5.02x。这验证了组合启动，不代表已经建立稳定常驻
预算或 OCR 质量基线。一次并发图片与扫描 PDF 冒烟调用已成功，但宣称模型质量前仍需更广泛
的质量测量。

## IMMS E2 证据复刻面边界

ProjectGroup-2 决策 0026 已由 InfiniCenter commit `42bc8a4` 接受。SparkClaw 同时接受
IMMS ADR 0019 proposal `ac9a33d3c55f3c9d55af21e91586902f530aa39f`，exact document 为
`c073202cff039dee23211ec6785464ef093d13992cfeee16840547cfa7001165/10006`，但只限于
以下精确范围：

- E2 是 evidence-only 复刻 profile，不属于 `sparkclaw-product-v1`，也不是生产个人数据处理方。
  公网路由只允许合成评测输入；真实 Source/Memory 内容必须保留在未来 GB10 本地
  loopback 服务内。
- 唯一接受目标是
  `Qwen/Qwen3-Reranker-4B@22e683669bc0f0bd69640a1354a6d0aebcfeede5`，served name
  为 `imms-qwen3-reranker-4b-e2`，使用 BF16、无量化、tensor parallel 1、
  max model length 8192、max sequences 1、seed 0、eager execution，并关闭 prefix
  caching、speculative decoding 与 LoRA。ADR 0019 获 central accepted 前仍不得部署。
- vLLM completion protocol 无需 scoring adapter 即能表示 ADR 0019：`/v1/completions`
  接受 direct integer token-ID array，并支持要求的 `allowed_token_ids`、
  `logprob_token_ids`、`add_special_tokens`、`truncate_prompt_tokens` 和 token-ID response
  controls。未来 pinned image/version 必须在任何 calibration request 前以 content-free
  deployment smoke transcript 证明这些字段；只返文本 label、服务端重新分词、fallback 或 retry
  都不是可接受替代。
- E2 run 只有在绑定 immutable Hugging Face model revision、immutable vLLM image digest
  及 reported version、完整 serving config 和 deployment revision 时才可 admission。run 前后
  `/models` 的可变名称相同只能发现 run 中漂移，不能单独成为 immutable pin。
- 本仓管理的模型变更由 operator 发起。对已进入 accepted IMMS evidence scope 的端点，
  SparkClaw 会在主动修改模型、量化、serving image 或评分语义前，通过 ProjectGroup-2
  status/inbox 通知 IMMS。若独立托管路由是自动或未知更新机制，在它提供可解析
  immutable deployment revision 之前不具备 E2 admission 资格。
- reranker lane 已于 2026-07-24 从当前 product profile 移除。因此，托管 reranker 路由或
  proposed 4B evidence profile 都不得被表述为当前 `sparkclaw-product-v1` 依赖。它与未来
  E3 GB10 profile 的差异当前未知，E3 admission 前必须实测，或明确保留为未知。

本评审本身不产生部署，也不产生 SLA、可用性、专用配额、Gateway wire 或 runtime integration
义务。中断只会推迟新 evidence run，不会使已封存证据失效。

### 2026-09-01 在线部署发现（不是 E2 pin）

operator 随后部署了公网 `reranker` 与 `embedding` 路由。`2026-09-01T05:09:24Z`
的 content-free discovery 只调用 `GET /v1/models`、`GET /version`、`GET /health`
和 `GET /metrics`；没有发送 completion、embedding、calibration、held-out、Source 或
Memory request。

- reranker 路由报告 `id=sparkclaw-reranker`、
  `root=Qwen/Qwen3-Reranker-4B`、`max_model_len=8192` 和 vLLM `0.23.0`。
  选定字段规范化后的 `/models` projection 为
  `90a38557bf407359a8f6c32d24828ed379b4536c74daa2fa7cd63c76705d5e8b/114`；
  规范化 version response 为
  `075e267960c71451371b4267a2b98efd65f045237544f950a51ceef72ad63700/20`。
- embedding 路由报告 `id=sparkclaw-embedding`、
  `root=Qwen/Qwen3-Embedding-8B`、`max_model_len=8192` 和同一 vLLM version；
  选定字段规范化后的 `/models` projection 为
  `545cb9fb49dc73b784d2bfbbb0a5303c24c312f3108bfed23956cf16bd9902cb/116`。
  该 identity response 不能证明 operator 所称的 FP8 weight representation，且 8B
  embedding 路由不在 ADR 0019 scorer critical path 上。
- reranker 当前不具备 E2 admission 资格。served name 与 accepted
  `imms-qwen3-reranker-4b-e2` 不同；公网 identity surface 无法解析 exact Hugging Face
  revision、完整 artifact catalog、container image digest、deployment revision、CUDA/driver
  identity、dtype、quantization、tensor parallelism、maximum sequences、seed、eager mode
  或 disabled feature flags。同一观察点的公开 metrics 还报告
  `prefix_cache_queries_total=41961`、`prefix_cache_hits_total=576`，而 ADR 0019 要求
  prefix caching disabled。

本发现是 fail-closed external-boundary 结果，不是 canonical immutable deployment
manifest/profile 或其接受。IMMS calibration authority 仍未签发；operator 补齐 immutable
pins、profile 与 ADR 0019 一致且 reviewed content-free smoke contract 通过前，不得发送
任何 calibration request。
IMMS `d16eb56` 已独立接受该 deployment-admission STOP 且没有改变 calibration counter；
InfiniCenter `7eab880` 已记录跨仓结果。

### 决策 0027 provider 评审（无 runtime 改动）

SparkClaw 已独立评审 InfiniCenter 提案 0027 的精确 commit
`1c94387f63437a490c48895d3f40fa0d59322e7e`，并无异议地接受其 provider 边界。
这只是仓库内评审：没有部署或联网请求，没有生成 manifest 或 smoke receipt，也没有消耗
model、calibration 或 held-out request。

本次接受的评审边界是严格的：

- 未来 provider 必须是独立 evidence-only profile，不得并入 `sparkclaw-product-v1`、复用其
  chat-string readiness probe，也不得成为产品 Runtime/Gateway 依赖。
- operator 必须从真实服务导出每一个真实部署值：闭包完整且逐 path 记录 SHA-256/size 的
  model/tokenizer file catalog、exact model revision、immutable OCI image digest、vLLM
  version、CUDA/driver、service build revision、唯一 deployment revision、启动参数及 ADR 0019
  的全部 serving flags。fixture、IMMS、InfiniCenter 与 SparkClaw tooling 都不得伪造或补填缺失 pin。
- identity、health、metrics 与 completion response 必须返回精确的
  `X-SparkClaw-Evidence-Manifest-SHA256` 和 `X-SparkClaw-Deployment-Revision` header，
  使在线服务与 reviewed manifest 机器闭合。profile 必须关闭 prompt、request、response、token
  与 logprob content logging，并声明真实的 operator-controlled update 和变更通知机制。
- 只有 0027 经中枢 accepted，且中央 machine contract、schema、canonical validator 与 synthetic
  conformance artifacts 已冻结后，provider/consumer 才能开始实现。真实 content-free POST 仍被禁止，
  直到 operator 的真实 manifest 通过离线门，并且其 exact commit/path/SHA-256/size pin 已完成评审。

当前公网 endpoint 继续 fail closed：提案中的 GET-only 证据显示没有 `/v1/completions` route，
且 prefix caching 仍开启。`/score`、`/rerank`、pooling 或 chat-string warmup 都不能替代已冻结的
direct-token protocol。本评审不声称 endpoint 已修复，不授权 POST，也不接受任何 deployment pin。
Qwen3-Embedding-8B-FP8 route 仍在本交换范围外；E3/GB10 事实继续保持
`unknown_pending_e3_measurement`，直到在真实硬件上测量。

### 离线 evidence provider 实现

决策 0027 的 accepted machine contract 由 InfiniCenter commit
`717970a95997be18a073060cba6422d906a7dece` 固定。SparkClaw 现已提供独立的离线工具
`scripts/e2_reranker_evidence.py`，以及仅允许 synthetic loopback 的时序 client
`scripts/e2_reranker_fake_smoke.py`。

provider 在解析中央 manifest 前先核对 accepted conformance root
`ea245a63c8ba343ee73899df5f8006bdf407108daaa0317f17310bb007dc2f0a/7840`；随后核对
manifest 所 pin 的全部 contract、schema、README、validator 与 fixture path/SHA-256/size，验证
派生 count 和磁盘 inventory，并由 SparkClaw adapter 动态执行每个列出的 case，不复制 case list
或 artifact field registry。external verifier 要求 manifest/receipt 的四个 reviewed SHA-256/size pin，
并在 artifact JSON decode/schema 前先比较两份完整 bytes；即使 pin 正确，也不能提升
`synthetic_fixture`。

manifest producer 会枚举传入 snapshot root 的完整 inventory，拒绝 symlink 与未分类文件，逐个
regular file 计算 hash，并要求 caller classification 精确覆盖全部文件后才闭合 catalog。阶段 3 smoke
client 只接受 synthetic manifest 与 numeric loopback 地址；它关闭 proxy，禁止 DNS name、redirect、
retry 与 fallback。fake-server tests 验证九步观察、exact canonical 48-token completion request、单次
POST、重复 header 拒绝、raw/projection commitment 分离，以及两个有限 label logprob 的 bits。它不是
live endpoint client，也不能接受 deployment candidate。

安装独立测试依赖并运行离线门：

```bash
python3 -m pip install -r scripts/requirements-e2-evidence.txt
PYTHONDONTWRITEBYTECODE=1 python3 scripts/e2_reranker_evidence.py check-contract
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest scripts.test_e2_reranker_evidence
```

本实现阶段没有创建真实 profile、manifest、receipt、external pin 或 POST。状态继续是
`deployment_manifest_unaccepted`；IMMS authority 仍未签发，calibration budget 仍为 `0/5`，held-out
未触碰，E3/GB10 仍未验收。

### 决策 0028 原生 rerank v2 provider（无 runtime 改动）

SparkClaw 已独立评审 InfiniCenter 提案 0028 的精确 commit
`5d82a6aae9d6ca4c1020c3fd8c64f7cf09be4f74`；被评审 decision 的精确 bytes 为
`433d77c0829d50ae2b66cfaf3aa1c2160a54676a85ec10d514767f7d3325fb8e/11943`。
SparkClaw 无阻断异议地接受其 no-runtime provider 方向。本次评审只进行了只读 OpenAPI 与
上游源码 GET；没有部署或 POST，没有创建真实 profile、pin、manifest 或 receipt，也没有消耗
model、calibration 或 held-out request。

InfiniCenter 随后在 commit `e9c4182cd02c52a6a6ab7f63480248103bdb6a9e` accepted 并冻结了
决策 0028 与 machine closure。accepted conformance root manifest 的 external pin 为
`44e157b4af232f46aa52a6487922ca2894c31a64e769a0c795183f7d4ca53bb1/12110`。

原生 transport 已在以下精确边界内实现：

- 当前观察到的 vLLM `0.23.0` OpenAPI 暴露 `POST /v1/rerank`；其 raw observation 为
  `7ac74a96ff007c018e0faee58b190e46bd477abb40f1eb40a6636efb0acc5f57/68719`，选定的
  rerank projection 为
  `620b1d18f6a8f105a30d5bd984bc13cccacda8b6e4468cb4464533220754c98e/4176`。
  两者都不是 accepted deployment pin。提案的单 query、单
  document body 类型兼容，其中包括精确 served name `sparkclaw-reranker`、ADR 0010
  instruction bytes、`use_activation=true`、`top_n=1`、两个逐字段 token limit 为零，以及
  combined-prompt truncation 字段为 null。body 继续省略 `request_id`、`cache_salt`、
  `chat_template_kwargs`、`mm_processor_kwargs` 与 `user`；公网 request schema 允许
  additional properties，因此 v2 client 必须在本地拒绝 unknown 或默认注入字段。
- vLLM `0.23.0` tag 源码会从 HTTP `X-Request-Id` 读取 pooling request identity 并添加
  `score-` 前缀；该 response ID 不使用 body `request_id`。源码也会返回配置的 served
  name、精确 string document echo、相等的 prompt/total token usage，以及 rerank result
  index 与 score。因此提案的 constrained projection 可表示。公网 `200` OpenAPI schema
  仍是 empty object，所以源码兼容性不是在线 response evidence；未来 synthetic smoke 仍须逐字段
  验证，并分别 commitment raw bytes 与 projection。
- 使用 `runner=pooling`、`Qwen3ForSequenceClassification`、
  `classifier_from_token=["no","yes"]` 与
  `is_original_qwen3_reranker=true` 时，vLLM `0.23.0` 会选择
  `from_2_way_softmax`，以 `W_yes-W_no` 构造唯一 score weight，并在
  `use_activation=true` 时应用 sigmoid。它与 v1 `p_yes` 具有相同的二项概率代数，但不能据此
  证明数值 parity；真实 manifest 仍须证明 exact tokenizer token IDs、template 与 instruction bytes、
  `num_labels=1`、不存在 affine
  calibration 或二次 activation，以及实际 image/version 的有效行为。仅看到 finite `[0,1]`
  字段并不能证明这些事实。
- Prefix caching 是被记录的配置与观测，不再是单项 rejection。未来 manifest 和 pre/post receipt
  必须绑定实际设置与 counter commitments。cold、warm 或 repeat observation 都必须是分别计划的
  synthetic request，绝不能作为 retry；在 calibration 或 held-out 使用前由 IMMS 预注册 tolerance
  之前，该项继续关闭。

operator 仍须提供真实的闭包 model/tokenizer catalog、model 与 tokenizer revision、immutable image
digest、vLLM/CUDA/driver 与 service build、deployment revision、exact launch arguments、
pooling/Qwen overrides、template、truncation behavior、score transform、cache state、content logging
关闭、update mechanism、served name 与两个 live identity headers。SparkClaw tooling 只能验证这些
事实，不能编造。v2 lane 必须保持 synthetic-only，并与 `sparkclaw-product-v1`、Gateway、JingSi Runtime、
Source、Memory 及 embedding route 隔离，同时保持 retry、fallback、redirect、automatic batching
与 private route adaptation 全部为零。

SparkClaw 已在 `scripts/e2_reranker_evidence_v2.py` 独立实现 accepted closure，并在
`scripts/e2_reranker_fake_smoke_v2.py` 实现仅允许 synthetic numeric loopback 的原生 client。
provider 在 decode 前先验证 external root SHA-256/size，闭合全部 pinned regular files 与动态列出的
case，验证 ordered vLLM startup argv 和包含 `document.multi_modal=null` 的原生 raw response，并在
decode 任一 external artifact 前先核完 manifest/receipt 的四个 SHA-256/size pins。pin 全部正确也不能
把 synthetic material 提升为 live evidence。

fake client 精确执行四个 GET、一次 `/v1/rerank` POST 与四个 postflight GET，并禁用 proxy、DNS、
redirect、retry、fallback 和 automatic batching；因此 preflight identity 或 cache drift 时 POST 为零。
cache-enabled positive 会记录实际 synthetic counters，但 cache hit 本身不是 acceptance 必要条件。运行：

```bash
PYTHONDONTWRITEBYTECODE=1 python3 scripts/e2_reranker_evidence_v2.py check-contract
PYTHONDONTWRITEBYTECODE=1 python3 -m unittest scripts.test_e2_reranker_evidence_v2
```

决策 0027 与 commit `736f442bedc75d5aa18cfaa11433b469115f86ac` 继续作为未改写的 v1 历史
证据；任何 v1 fixture 或 digest 都未重标为 v2。本实现没有创建真实 profile、manifest、receipt 或
external pin，也没有连接 live endpoint。真实 synthetic POST 仍须等待 externally reviewed real
manifest pin。当前状态仍为 `deployment_manifest_unaccepted`，没有 accepted smoke 或 authority，
calibration budget 为 `0/5`，held-out 未触碰，E3/GB10 仍未验收。

### 托管 `fast` 与 GB10 产品 Profile 的已知差异

决策 0026 第 5 节要求 SparkClaw 声明托管复刻面与 GB10 实机的差异。托管 `fast` 端点不在任何已接受的
IMMS evidence scope 内，所以这里只是差异声明，不是 pin。

2026-12-08 至 2026-12-17 期间两者提供的是不同模型：托管端点已换成 `Qwen/Qwen4-35B-A3B-FP8`，产品
Profile 仍是 Qwen3.6 NVFP4 checkpoint。2026-12-17 产品默认改为 `sparkclaw-product-qwen4-v1` 之后，两者使用同一个
checkpoint。仍然存在的差异：

| | 托管 `fast` | GB10 产品 Profile |
|---|---|---|
| Serving 镜像 | `vllm/vllm-openai:qwen4`，vLLM 0.36 的预发布构建，由运维方选定；本仓库不 pin | `vllm/vllm-openai:qwen4-arm64-cu132`，在 `configs/model.profiles.json` 中按 digest pin（ARM64） |
| 上下文窗口 | 报告 792064 token | Profile 设为 262144；2026-12-17 照片、DOCX、PPTX 那一轮使用的 GB10 容器为 32768 |
| 生成速度 | 约 117 token/s | 约 30 token/s（32768 窗口时约 24 token/s） |
| `/v1/models` 的 `root` | 本机模型目录 | 未记录 |
| 同机模型 | 由运维方管理；`fast` 换模时其他托管端点没有改动 | guard、ASR、OCR 同机；与 Qwen4 同驻的资源占用尚未实测 |

托管一列来自运维方 2026-12-08 的通报，以及 [Qwen4 模型项目调整](qwen4-model-adjustment.md) 第 9 节
2026-12-17 的观察。量化（FP8）和 `qwen4` 的 reasoning、tool-call parser 两边相同。超时和容量准入按
Profile 执行，托管端点更大的窗口和更高的速度不作为产品数字使用。

没有针对托管端点跑并发、`scripts/model_readiness.py` 或 `scripts/model_capability_eval.py` 的记录。
那里的工作流质量只覆盖到调整文档第 9 节的范围。因此托管端点上的结果不能作为 GB10 实机的
证据，除非在实机上重跑同一轮。

## 可选双 NVFP4 endpoint 对照

如果单台 DGX Spark 需要独立的 Fast 与 Deep endpoint，两者会加载同一个（而非 Qwen4 产品默认的）NVFP4
checkpoint。应从 reduced residency settings 开始，而不是沿用原 full 128K/MTP profile。

建议第一轮目标：

| Setting | `fast` | `deep` | guard | 取舍原因 |
|---|---:|---:|---:|---|
| Context | 32768 | 65536 | 16384 | 优先保 deep context；辅助模型保留适合有界输入的 context。 |
| MTP | off | off | off | 先节省内存和复杂度，验证常驻可行性。 |
| KV cache budget | 8 GiB | 12 GiB | 2 GiB | 直接限制真正的压力点，而不是让每个 server 按 full lane 预留。 |
| Output class budget | compact 1024；workflow/answer 4096；vision 2048 | workflow/answer 8192 | guard 256 | 使用经评测的粗粒度等级，不逐请求规划输出。 |
| Max concurrent sequences | 4 | 2 | 1 | 产品是单用户使用，优先 fit 和 latency，不追求并发。 |
| GPU memory utilization | 0.42 | 0.36 | 0.04 | 显式 KV budget 约束容量；utilization 保持保守的启动检查余量。 |

这个 profile 已实现为 `dgx-spark-dual-light-v1`：

- Compose：`docker/compose.dual-light.yaml`
- 环境变量：`docker/env/sparkclaw.dual-light.env`
- Profile 元数据：`configs/model.profiles.json`
- 启动快捷方式：`scripts/serve_models_compose.sh dual-light`

双 endpoint 更推荐优先保留 `deep` context：

- `deep` 保留能稳定运行的最大 context。
- `fast` 降到 32K 或 64K。
- MTP 和 DFlash 类优化都先关闭。
- 升级为推荐 profile 前，必须测 startup、idle residency、warm request、long-context request 和当前 47-case golden eval。

这样 SparkClaw 仍然有一个响应快的本地 `fast` endpoint，同时给逻辑 `deep` surface 更大的
证据窗口。两者权重完全相同，差异只来自 endpoint budget 与业务 Prompt。

历史 `dual-light-v1` 实验说明两个 chat lanes 加小型辅助端点可以在单机常驻。
Warm `fast` 约 48-50 tok/s，warm `deep` 约 7.3 tok/s；chat-only 对照中 `deep`
吞吐基本不变。该实验还测得 embedding 8K + 2G KV 的 warm request
约 28.5 ms；Embedding lane 已于 2026-12-08 退役。当前产品 profile 常驻 guard：Qwen3Guard 16K + 2G KV 的模型权重占用 1.12 GiB，
warm moderation request 约 80-110 ms。Guard 32K 因需要 3.5 GiB KV 被 vLLM 拒绝。

这个单用户 profile 的验收标准是综合任务表现，而不是并发。2026-05-25 的历史模型栈
通过了当时的 58-case real-model golden eval。后续强制 W4A4 实验虽通过当前 47-case
matrix，但因应用代码不应重新解释 activation precision 而回滚。2026-08-24，干净恢复后的
vLLM-managed 路径通过全部 47 个当前 case，包含 15 次 tool call、2 次 approval 和 1 个
memory candidate。Fast、Deep、Embedding 与 Guard 调用都是真实模型调用（`mock=0`），
且没有 model call error。

### 轻量双常驻测试循环

每轮调参使用这个循环：

```bash
scripts/serve_models_compose.sh dual-light

curl -fsS http://127.0.0.1:8001/v1/models
curl -fsS http://127.0.0.1:8002/v1/models
curl -fsS http://127.0.0.1:8005/v1/models

set -a
. docker/env/sparkclaw.dual-light.env
set +a
SPARKCLAW_FAST_BASE_URL=http://127.0.0.1:8001/v1 \
SPARKCLAW_DEEP_BASE_URL=http://127.0.0.1:8002/v1 \
python3 scripts/benchmark_models.py --append-markdown benchmarks/model_baseline.md

SPARKCLAW_FAST_BASE_URL=http://127.0.0.1:8001/v1 \
SPARKCLAW_DEEP_BASE_URL=http://127.0.0.1:8002/v1 \
python3 scripts/record_model_loading.py --profile dual-light-v1
```

只在 chat-only 对照实验中使用 `scripts/serve_models_compose.sh dual-light-chat`。
`dual-light` profile 包含 fast、deep 和专用 guard（已不再包含 embedding）；它不再是产品
默认启动项。

失败的 profile 也要记录。启动失败加上 logs 和 GPU process state，本身就是有价值的证据。

## 取舍矩阵

| 选择 | 收益 | 代价 | 适用场景 |
|---|---|---|---|
| 单 Fast + profile aliasing | 只需一个 chat 模型进程，常驻可预测 | 暂无 Deep 专项质量 | 当前单机产品模式 |
| 一次一个 full lane | 最稳定，保留完整 128K context | 需要切 lane | 定向模型评估 |
| 轻量双常驻 | 两个 lanes 都是 warm | context、并发降低，且先不开 MTP/DFlash | 单机演示或必须快速切 lane 的工作流 |
| `deep` priority | 高风险/代码审查质量更稳 | `fast` 变成短上下文助手 | 单机上的最佳 SparkClaw 取舍 |
| `fast` priority | 日常 chat 响应更强 | `deep` 失去长上下文优势 | UI-heavy 或短轮次工作流 |
| 两台 DGX Spark | full `fast` 和 full `deep` 都可常驻 | 需要更多硬件和 endpoint 管理 | 长期推荐部署 |

## 双机方案

当有两台 DGX Spark 时，优先按 lane 拆服务，而不是一开始就做跨机器单模型分布式：

| 机器 | 服务 | 备注 |
|---|---|---|
| DGX Spark A | `fast`、guard | 优先优化交互延迟、意图决策和 prompt moderation。 |
| DGX Spark B | `deep` | 给长上下文和 repair/review 任务保留内存余量。 |

只有在这个拆分稳定后，再逐步打开性能项：

1. 先给 `fast` 开 MTP，然后 benchmark。
2. `deep` 只有在内存余量和输出质量都稳定时再开 MTP。
3. 两个 lanes 独立稳定后，再评估 DFlash 或类似 runtime acceleration。
4. 只有 eval 无回退时，才提高 context 或 response caps。
5. 只有未来模型单台 DGX Spark 放不下时，才考虑跨机器 tensor parallelism。

## 验证清单

每个新的 loading profile 都应记录：

- 硬件、driver、serving image 和 model checkpoint IDs。
- Context length、KV cache budget、GPU memory utilization、MTP/DFlash 状态。
- Startup success、idle memory、first-request latency、warmed-request latency。
- Chat、summary、email triage、coding 场景吞吐。
- 记录 guard 可用性和 Gateway semantic-router readiness。
- 记录 ASR 启动与转写延迟，以及 OCR 启动、单页延迟、扫描 PDF 恢复和
  malformed/incomplete Markdown 行为。
- Golden eval 结果和 regression notes。

长期测量结果追加到 [模型基线](../benchmarks/model_baseline.md)。本文档只维护策略和被接受的加载方案。
