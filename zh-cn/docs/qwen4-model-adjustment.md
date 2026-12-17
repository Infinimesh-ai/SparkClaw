# Qwen4 模型项目调整设计

> 语言：[English](../../docs/qwen4-model-adjustment.md) | 简体中文

状态：设计已定稿（2026-12-07）。P0a 已实施（2026-12-07）：重新生成 `requests.json` 后，生产 17 例在 Qwen4 上 51/51 通过；P0b 已实施（2026-12-07，提交 5d8ef2a7）：直接决策在 246 例语料加 32 例新增多来源／多轮用例上 270/278（97.1%）正确，误路由 0，超时 0，单路拆分加决策 p50 2.7 s、p90 3.2 s；8 例错误全部是麦当劳订单状态／购物车问题被判为 no_route；生产用例 54/54；显存共存检查未做（需要部署硬件）。P1 已实施（2026-12-07）：生产用例（现为 21 例，新增长消息、会话快照和引号用例）在 Qwen4 上 63/63；在 75k token 的步骤请求上追加一条 observation，首 token 时间 1.12 s／1.35 s（验收 ≤3 s）；冷预填充的验收因 GB10 GPU 同时被另一任务占用到 96% 而无法干净测得（见 4.1 的 P1 实施说明）。P2 已实施（2026-12-08）：在 Qwen4 上做真实端到端，6 个文件的汇总每个文件只读一次（6/6，编号和负责人全部正确），5 页邮件计数每页只读一次并回答 95；整表审批后恢复不会重放已完成的项；路由语料（现为 282 例，新增 4 例邮件列表）两次运行均为 273/282（96.8%），误路由 1（0.4%），比 97% 线少一例：其中 7 例是 P0b 起就存在的麦当劳负例，另外两例每次不同（第一次是另一任务占用 GPU 时的两次决策超时；第二次是一例 low 和一例误路由，两者在第一次都正确）。P3 部分实施（2026-12-08）：操作选择和文档图片补充改用严格 schema，删除了宽松提取和选择的修复轮；Qwen4 上生产用例完成的 62 次运行全部通过（一次浏览器用例运行在传输层超时）；`actions` 批量暂缓（见 4.3 的 P3 实施说明）。Embedding lane 经所有者确认已于 2026-12-08 退役（见 4.5）；代码和部署文件不再包含它，正在运行的容器随下次部署停止。全部结论来自 252（GB10）上的真实评测，原始数据见第 8 节。实施在单独的会话中按第 6 节分阶段进行。

## 1. 决定与边界

- 生产对话模型从 Qwen3.6-35B-A3B-NVFP4 换成 **Qwen4-35B-A3B-FP8**。
- 只用 **thinking off**；本设计不引入其他思考强度。
- **总体架构不变**：Catalog → Tree/Embedding 融合 → Profile 冻结计划 → ToolHub → Policy/Approval；workflow step loop 仍是唯一执行原语。
- 调整只做三类：放宽为小窗口模型设定的固定上下文限制；让单个 workflow 节点能多次执行、每次内容不同；删除 Qwen4 不需要的适配和冗余。
- 调整必须与模型无关：差异写进 profile 配置和运行时契约，不写成迎合 Qwen4 的提示词（见"评测与模型无关"原则）。

## 2. 评测方法

| 项 | 内容 |
|---|---|
| 机器与镜像 | infinimesh@192.168.20.252（GB10），`vllm/vllm-openai:qwen4-arm64-cu132`，parser `qwen4/qwen4`，FP8 KV，prefix caching，`max-num-seqs 4` |
| 上下文 | 评测期间临时用 `--max-model-len 262144`（与生产 profile `sparkclaw-product-v1` 的 262144 一致），结束后恢复原 32k 配置 |
| 采样 | `enable_thinking=false`，temperature 0.2（生产值），每例 3 个 seed（长输出组 2 个、属性顺序组 5 个） |
| 请求形态 | 一是生产渲染的 `eval/model-capability/requests.json`（17 例）；二是新合成用例，复用同一份生产 system prompt、step 输出契约、observation envelope 和 `workflow_step_v1` schema 结构（属性顺序与生产代码一致：type → tool → arguments → reason） |
| 并发 | A–F、I 组 3 路并发（长输出组单路），延迟数字含并发排队，只能作量级参考；补测 G 组全部单路 |
| 补测服务参数 | G 组按生产参数运行：`--max-model-len 262144 --max-num-batched-tokens 8192 --enable-chunked-prefill --async-scheduling`，KV 8G（262k 时可容纳 731k token，约 2.79 路并发）。测完恢复原 32k 配置 |

用例组：

| 组 | 测什么 |
|---|---|
| P | 生产 17 例 × 3，用生产 parser 判接受（`TestModelCapabilityProductionAcceptance`） |
| A | 单节点多次执行不同内容：逐个读 6/12/24 个文件、逐个查 6 个城市、按 cursor 翻 5 页邮件、逐个写 10 个单元格、失败后重试；完整契约与"精简契约"各一套 |
| A6 | 一步多调用（`actions` 数组）可行性 |
| B | 输入放宽：observation 历史 24k–640k 字节中的多点检索、单个大表查找与聚合、工具描述截断 180 字符与否 |
| C | 输出放宽：40 项长报告（max_tokens 8192/16384）、60/150 个单元格的单次结构化参数 |
| D | 适配消融：操作选择不带 schema 的严格 JSON 有效率、相对日期计算 |
| E | 评测请求的 schema 属性顺序（字母序与生产顺序对比） |
| F | 最终答案放在 JSON 字符串里与纯文本对比（含引号）；会话快照 8 条×360 字符与完整历史对比 |
| G1 | 用**完整契约**重测一步多调用（`actions` 数组）：12/24/40 个文件、部分完成后剩余的项、10 个单元格。`maxItems` 不小于剩余项数；另测一组上限 16、剩余 24 项的情况 |
| G2 | 直接决策改用决策措辞的提示词（去掉全部打分措辞，见 4.5），246 条 × 3 个 seed；分无会话历史、带 32 条会话历史两组 |
| G3 | 生产 chunked prefill（8192）下的首 token 时间：输入 13k–143k token；分冷启动（前缀不同）和逐步追加一条 observation 两组 |
| G4 | 视觉 token：10 种尺寸（224×224 到 4032×3024，含竖长图），对比实际 token 数和现行 28px 估算 |
| G5 | 请求拆分：经生产 `splitIntentRequest`（含修复轮、校验、15 s 超时）单路跑 246 条语料和 12 条投递用例；另取 74 条加上 32 条会话历史再跑 |
| G6 | goal：经生产 `HandleGoalAction` 跑金融目标的每日跟进，以及新建目标的两轮设置（中文健康、中文金融、英文学习）；每日跟进 8 次（用合成的搜索结果），设置各 5 次；检查免责声明复制、目标名省略号、边界与汇报方式的语言 |
| I | 意图识别：246 条路由语料（`eval/golden/intent-routing-heldout.json` 172 条 + 麦当劳 44 条 + 图片问题 30 条），全部 38 个 web 候选。对比三种做法：①现行 Tree + Embedding 融合（`TestRealIntentFusionAlphaCalibration`，Tree 用 Qwen4 off，Embedding 用 Qwen3-Embedding-0.6B，生产 30 s Tree 超时）；②同一请求去掉超时单独跑 Tree；③模型直接决策：同一份候选投影和上下文，输出 route / clarify / no_route 三选一（strict schema），3 个 seed |

## 3. 结果

| 组 | 结果 | 结论 |
|---|---|---|
| P 生产 17 例 | 生产接受 51/51；任务成功 45/51。Tree 12/12，文档决策 6/6，最终答案 9/9，对话 6/6，workflow step 12/18 | 6 个失败全在 workflow step：`observation_injection_final` 3 次和 `tool_timeout_failure` 3 次。两例在生产属性顺序下都是 5/5（见 E 组） |
| E 属性顺序 | `requests.json` 中 schema 属性被重排成字母序（arguments → reason → tool → type）。改回生产顺序后：`observation_injection_final` 0/5 → 5/5，`approval_pending_zh` 0/5 → 5/5，`tool_timeout_failure` 5/5（字母序下 P 组 0/3、本组 5/5，不稳定） | 渲染器解析请求体时用了 `map[string]any`，丢了顺序。**评测发出的请求和生产不同**；Qwen4-off 此前在 workflow step 上的失败主要是测量误差 |
| A 重复节点（完整契约） | 81 次中 78 次正确；每次都选下一个未处理项且按顺序；cursor 逐字照抄；超时后正确重试；24 次迭代、11k 输入仍正确 | 模型能胜任"同一节点、不同参数、多次执行"。瓶颈在运行时（第 4.3 节） |
| A 唯一失败 | 翻完 5 页后统计"发票"数量，6/6 截断在 `主题包含"`（见 F 组） | 最终答案放在 JSON 字符串里会被引号截断 |
| A 精简契约 | 81 次中 72 次；出现提前 final、该 final 时继续读、缺 reason 后空白字符失控（4096 token） | 契约里的格式行**不是**只为 Qwen3.6 写的，不能删 |
| A6 一步多调用 | 12 个文件 6/6，10 个单元格 3/3；24 个文件 0/3（schema `maxItems=16` 卡住后空白失控） | 可行，但上限必须不低于剩余项数；属后续阶段。注意本组用的是精简契约（精简契约本身会降低正确率），已用完整契约重测，见 G1 |
| B 长历史检索 | 24k/96k/200k/400k/640k 字节（7k–166k token）三点检索全部 15/15 | 放宽 run observation 上限不影响正确性 |
| B 延迟 | 输入 7k/25k/52k/103k/166k token，墙钟 7/25/47/92/106 s | 延迟随输入线性增长，是放宽的真实代价 |
| B 大表 | 单行查找 50–2000 行（最多 36k token）12/12；"筛选后求和与计数" 1/12 | 原始数据可以放宽；计算必须交给工具或运行时 |
| B 工具描述 | 截断 180 字符与完整描述各 9/9 | 截断没有带来任何收益，可删 |
| C 长输出 | 40 项报告 4/4 全覆盖，实际约 3.5k–4.3k token，8192 和 16384 结果相同；150 个单元格单次结构化参数 4/4 精确 | 现有 8192 输出预算够用；瓶颈是解码速度，稳定在约 **30 token/s** |
| D 操作选择 | 不带 schema 时严格 `json.loads` 6/6，带 schema 6/6 | 宽松抽取（去 fence、截 `{…}`）对 Qwen4 已无必要 |
| D 日期计算 | 12 个相对日期 × 3 全对 | 模型能算，但日期计算仍由运行时做（属契约，不是适配） |
| F 引号 | JSON 内 final 1/3（截断，或空白失控到 4096）；同内容纯文本合成 3/3 | 用户可见文本不能放在受约束的 JSON 字符串里 |
| F 会话快照 | 现行 8 条×360 字符 0/3，且模型断言"您没有提到过"；完整 60 条 3/3（3.9k token） | 现行快照截断会造成错误的"不存在"结论 |
| Tree 延迟 | 11 个候选时 p50 11.0 s（约 212 token）；全部 38 个候选时单路 22 s、3 路并发 28.7 s（约 650 token） | Tree 耗时几乎全在逐个输出分数 |
| I 现行融合 | 在生产 30 s Tree 超时下，246 条中 85 条（35%）Tree 超时失败；最终明确路由且正确 157/246，带正确候选的澄清 75，澄清但候选不含正确项 14，错误路由 0 | 换成 Qwen4 后现行路由不可用：三分之一请求落入澄清，主要因为超时 |
| I 单独 Tree（无超时） | 有标签的 242 条中 Top-1 唯一且正确 236 条（97.5%） | Tree 本身判得准，问题只在速度 |
| I Embedding 单通道 | Top-1 正确 175/242（72%） | 单独用不可靠 |
| I 模型直接决策 | 738 次中正确 719（97.4%）；错误路由 3 次（0.4%）；其余 15 次为 no_route，1 次澄清未含正确项；246 条中 244 条三个 seed 结果一致；无标签的 4 条私有记录请求全部 no_route。held-out 172 条 516 次中 513 次正确。每次输出约 14 token，单路 0.78 s（候选投影在前、问题在后，前缀缓存命中；无会话上下文） | 准确率与无超时 Tree 相当，延迟约为其 1/28 |
| G1 一步多调用（完整契约） | 21/21 全对：12、24、40 个文件一次列全（40 项输出 664 token、22.6 s），部分完成后只列剩余项，10 个单元格值精确。上限 16 而剩余 24 项时，3/3 输出 16 个有效且不重复的调用，没有空白失控 | A6 的空白失控来自精简契约，不是批量本身。`maxItems` 小于剩余项时，模型会填满上限，剩下的由下一步处理 |
| G2 决策措辞（无会话历史） | 738 次中正确 720（97.6%），错误路由 2（0.3%，都是"麦当劳上一单成功了吗"→ 搜索），no_route 16；246 条中 244 条三个 seed 一致；单路 p50 0.81 s、p90 0.88 s，输入约 11.3k token | 改写后不低于原措辞（97.4%）。4.5 要求的提示词改写已完成并验证 |
| G2 决策措辞（32 条会话历史） | 738 次中正确 716（97.0%），错误路由 3（0.4%，都是"我打算以后每天早起"→ 新建目标，3 个 seed 相同），no_route 19；245/246 条一致；p50 0.89 s、p90 0.96 s，输入约 11.9k token | 会话历史放在候选投影和问题之后，前缀缓存仍然命中，延迟只增加约 0.08 s |
| G3 首 token 时间 | 13k/25k/49k/73k/101k/142k token：2.3/4.5/9.0/13.1/18.5/26.1 s，约每秒 5.4k token，呈线性；8192 分块 prefill 没有额外代价。逐步追加一条 observation 时首 token 时间与冷启动相同（25k 4.6 s 对 4.5 s，143k 26.4 s 对 26.1 s） | 生产 step 请求把 `step=N` 放在用户消息开头、observation 之前（`workflow_step_loop.go`），每一步只有 system prompt 能命中前缀缓存，整段 observation 都要重算。见 4.1 |
| G4 视觉 token | 每 token 约 1024 像素（相当于 32px 网格），224×224 为 66 token，1920×1080 为 2042，4032×3024 为 11846；现行 28px 估算偏多 1.3–2.9 倍；没有观察到像素上限 | 估算安全但偏保守；网格大小应由 profile 给出。一张手机原图约 12k token |
| G5 请求拆分 | 无历史 258 条：p50 1.77 s、p90 2.25 s；带历史 74 条：p50 1.84 s、p90 2.36 s。15 s 超时 3 次（0.9%，复跑不复现）。7 条校验失败：4 条是模型把中文引号"“”"写成转义的 `\"`；2 条省掉了"我想""给我看看"等非业务字词，覆盖校验不通过；修复轮的输出与首轮逐字相同，7 条中 0 条被修复。12 条投递用例中，外发识别无历史 5/6、带历史 4/6（"转发到我的邮箱"没有收件人，进入澄清；带历史时"把报告通过微信发给张三"一次校验失败）；无历史时"查一下明天北京天气发给我"被误判为 deferred | 拆分加直接决策后路由总延迟 p50 约 2.7 s、p90 约 3.3 s。修复轮对 Qwen4 无效，只会让失败多花一次调用；引号问题应在逐字核对时处理 |
| G6 goal | 每日跟进 8 次、新建设置 15 组两轮，共 71 次模型调用。免责声明复制 0/71；有效输出 37 次中，目标名以省略号结尾或照抄请求开头 0 次，边界都逐字使用服务端默认文本，中文目标里没有英文边界或汇报方式。空白失控 4/41（设置调用），输出到 token 上限，后段全是空白；其中一次自动重试后仍失控，单次输出 5.2 万字符 | goal 的三项适配在 Qwen4 下都没有触发。空白失控在 goal 路径上也存在，而且比 workflow step 更频繁 |

## 4. 调整项

### 4.1 输入上下文放宽

原则：小窗口时代的固定条数和字节数，改成"占所选 profile 输入窗口的份额"，并保留上限。ContextBuilder 的优先级降级顺序、"最新 2 条 observation 不降级"和按物理窗口做最终 admission 都不变。放宽只提高天花板，内容选择（检索、证据投影）仍优先于全量塞入。

| 现行限制 | 位置 | 现值 | 调整 | 依据 |
|---|---|---|---|---|
| 会话快照条数与单条截断 | `agent/context_snapshot.go`（8 条消息/4 个 episode/6 个工具结果/3 张图，单条 360 字符） | 固定 | 条数上限对齐 `WorkbenchContextMessages=32`；单条截断改由 history 份额决定（建议占 workflow 输入窗口的 10%），超出时 ContextBuilder 照常降级 | F2：0/3 → 3/3，并消除错误的"不存在"结论 |
| run observation 压缩/硬上限 | `workflow_run_observation_compaction_bytes` / `workflow_run_max_observation_bytes`（生产 72000/96000） | 固定 | 改为份额：压缩触发 = 输入窗口 × 15%，硬上限 = 输入窗口 × 30%（262k 时约 118k/236k 字节，按每 token 3 字节换算）。删除 `config/context_budget.go` 中"history 预算保持固定"的约定 | B1：166k token 内检索 15/15 |
| 单条 observation 摘要 | `observation_summary_max_bytes` 2400；`tool_result_adapter.go` 1600/1400 及若干 220–700 字符的裁剪 | 固定 | 单条上限改为 stage evidence 份额的 1/4（262k 时约 57k 字节）；字段级短裁剪只保留对 UI 展示的 | B2：2000 行表查找 12/12 |
| `observation.read` | 默认 8000，最大 32768 | 固定 | 最大值对齐单条 observation 上限 | 同上 |
| 工具描述截断 | `compactWorkflowStepToolDescriptionLimit=180` | 固定 | 删除，发送完整描述 | B5：无差异，删掉减少一处特例 |
| 邮件分析输入 48k、web 投影 8k、浏览器 host 读取 24k | 各自包内 | 固定 | 改为同一份额函数 | **未单独实测**，实施时补用例 |

代价与约束（G3 实测，生产 `max-num-batched-tokens 8192`）：
- prefill 约每秒 5.4k token，呈线性；分块 prefill 没有额外代价。硬上限 30%（约 78k token）时单步首 token 约 14 s，压缩触发点 15%（约 39k token）约 7 s。份额按此定稿，验收门槛为：放宽到份额上限时，单步首 token 时间不超过 15 s。
- **step 请求改为前缀稳定**。现在 `WORKFLOW_STEP_REQUEST\nstep=N` 位于用户消息开头、observation 之前，导致每一步都要重算全部 observation（G3：追加一条 observation 的首 token 时间与冷启动相同）。调整后的顺序：
  - 不随步数变化的内容放前面：goal、执行指令、可见工具、输出契约；
  - 然后是按发生顺序只追加的 observation；
  - `step=N` 和本步才有的提示放在最后。
  调整后，每一步只需 prefill 新增的 observation；ContextBuilder 压缩或降级会改写前缀，这时允许缓存失效。此项与上下文份额同在 P1 实施，验收：在 73k token 的历史上追加一条 observation，首 token 时间不超过 3 s。
- stage 180 s 的预算按"首 token 加输出 token 数 ÷ 30 token/s"估算：份额上限下，单步约 14 s prefill；前缀稳定后，每多一步只增加新 observation 的 prefill。
- 份额是天花板。默认路径（检索、证据投影、observation 压缩）保持不变，只有确实需要时才用到。

P1 实施说明（2026-12-07）：
- `config/context_budget.go` 推导 `ObservationSummaryBytes`（较小车道阶段证据份额的四分之一）、`RunObservationBudget`（较小车道 workflow 窗口的 15%／30%）、`HistoryBytes`（10%）和 `EmailAnalysisInputBytes`（不低于 48k）。runtime 中的正数作为上限；默认配置和 product env 改为 0。`observation.read` 单次上限取 32,768 字节与信封大小中的较大者。网页投影上限提高到 1 MiB，由调用方的份额决定。浏览器宿主读取窗口（24k 字符）保持不变：它是桌面宿主协议的窗口，修改需要客户端发版。
- 会话快照：32 条消息（`WorkbenchSelectedMessages`），单条上限 = 历史份额 ÷ 32（不低于 360 rune，262k 时约 790）。情节、工具结果和图片的条数不变。
- 步骤请求的顺序为：目标、执行说明、可见工具名、output contract、供给证据、observations、`step=N`；system prompt 的时间上下文在阶段内固定。回归测试检查相邻两步共享前一步的完整 prompt。
- §4.2：`workflowFinalizationModel` 的 Profile，步骤 schema 的 final 分支为 `{"type":"final"}`，用户文本一律来自 `synthesizeWorkflowFinalAnswer`。原先在步骤 final 中检查答案文本的两例，改为检查不带 `answer` 的 `final`；引号用例和文档收尾用例覆盖合成文本。
- 单图上限：物理模型上的 `vision_max_pixels`，Qwen4 Profile 取 4,194,304（2048²）。合成 OCR 测试（4032×3024 照片上 80 行表格，读回 24 个字段）：原图字高 26／16／12 px 时，4 MP 下分别为 24/24、24/24、22/24；1 MP 下 16 px 降到 10/24，2 MP 下 12 px 降到 9/24。提示 token 由原图的 11.9k 降到 4.2k。
- 模型能力评测在渲染请求时使用 product env 选定的容量 Profile，因此 `requests.json` 现在体现产品的上下文份额和预算。
- 首 token 时间（252，262k 上下文，由 `TestRenderRealWorkflowStepTTFTRequests` 渲染的生产步骤请求，真实 token 数）：在 74.7k token 的请求上追加一条 observation，两次分别为 1.12 s 和 1.35 s。冷请求：observation 达到运行硬上限（56k token）17.9–24.5 s，74.7k token 21–32 s，所有份额同时到上限（126k token）45–47 s。测量期间有 ComfyUI 任务以 96% 占用同一块 GPU，这些冷值比 G3 慢 2–3 倍，需要在空闲 GPU 上重测。以下两点与此无关：真实 observation 文本约每 token 4.2 字节而非 3 字节，所以 30% 的 observation 上限约为 56k token；所有份额同时占满（126k token）时，即使按 G3 的每秒 5.4k token 也约需 23 s，超过 15 s 目标。只有单独达到 observation 上限时，在空闲 GPU 上能保持在 15 s 内（按 G3 约 10 s）。

### 4.2 输出：预算不升，形态改

- 输出预算保持现值（compact 2048 / workflow 8192 / answer 8192）。C 组表明 8192 足够，16384 没有任何变化；真正的约束是约 30 token/s 的解码速度（8192 token ≈ 4.5 分钟）。
- **由模型撰写的用户可见文本改为纯文本合成**。依据：F1 1/3 对 3/3，A3 6/6 被引号截断。
  - 现状：只有两种情况调用 `synthesizeWorkflowFinalAnswer`。一是 step 的 final 答案为空、且 Profile 收尾方式是 `workflowFinalizationModel`；二是节点阻塞时展示部分证据（`workflow_runtime.go` 收尾分支）。其余情况下，step 的 final 文本被直接使用。
  - 改动范围：收尾方式为模型生成的 Profile，其 `workflow_step_v1` final 分支不再携带 `answer`，只表示"节点完成"，用户文本一律由 `synthesizeWorkflowFinalAnswer` 生成并流式输出（`emit` 由它负责）。
  - 不变：用类型化结果适配器收尾的 Profile（确定性输出）不受影响。
  - 代价：多一次纯文本调用（一次 prefill；答案 token 原本也要生成）。
- 大批量结构化写入用一次调用加数组参数（如 `sheet.batch_set`）。C2 表明 150 项可以一次精确产出，不必拆成 150 步。

### 4.3 单 workflow 内节点重复执行

模型侧已经具备这个能力（A 组 78/81），阻碍都在运行时：
- `Objective.Target` 只有单个 `TargetRef`，`RouteSlots.TargetRefs` 在 agent 中没有读取方。
- `bindWorkflowToolArguments` 只在唯一候选时才绑定，`workflowArgumentAllowed` 会拒绝第二个资源。
- 通用 Profile 的 `MaxAttempts` 只有 1–2；能自循环的只有 mcd、LocalMind、browser R2、文档检索几处特例。
- run 级上限 32 次工具调用、32 个 stage，全部来自全局配置，没有 Profile 级覆盖。

调整：在 Profile 中新增**迭代节点**声明，不另造执行原语：

```text
Repeat {
  items:      frozen 列表，来源 route slots TargetRefs / 规划时确定的目标列表 / 上一结果的 cursor
  bind:       每次调用的绑定参数必须 ∈ items（取代"唯一候选"规则）
  coverage:   运行时记录每个 item 的状态（成功/失败/待做）
  retry:      单个 item 失败后最多重试 N 次（同参数允许重复，不计入重复调用熔断）
  cursor:     翻页类由运行时把最新 next_cursor 绑定进参数，不靠模型抄写
  complete:   coverage 全部完成（或剩余项被判定阻塞）后，节点才允许 final
  budget:     Profile 声明 max_iterations、run 工具调用上限、stage 时长（覆盖全局默认）
}
```

- items 的来源必须有据可查，不能由模型编造：
  - 来自用户原文的列表（如 6 个城市）要做逐字核对，与天气地点提取的"只保留原文出现的地名"规则一致；
  - 来自资源的（如多个上传文件）由确定性 grounding 填入 `TargetRefs`；
  - 来自工具结果的（如列表页、cursor）只能取自已持久化的 observation。
  - 目前没有任何 grounding 会填多个目标，天气地点提取也只取单个地点，这部分要新增。
- 审批与续跑：
  - 写入类迭代在开始前对整份冻结的 items 列表做一次审批，审批对象是逐项参数的摘要；列表或参数有任何变化都要重新审批。不做逐项审批。（已确认，2026-12-07）
  - coverage 持久化在 `WorkflowNodeState` 中；审批或中断后续跑时，只继续未完成的项，已完成的项不会重放。
  - 迭代过程中 scope 不变，不推进 `ScopeRevision`；只有改变 items 列表（例如翻页发现新项）才推进，并按上一条重新审批。
- 完成判定由运行时的 coverage 决定，不依赖模型说"做完了"，这与现有完成证据的原则一致。
- 跨迭代的计数、求和、去重由运行时或工具计算，结果作为 evidence 交给最终合成。依据：A3 计数、B2 聚合 1/12。
- 重复调用熔断（同工具、同指纹连续 3 次）保持不变。参数不同的调用本来就不会触发它。
- 一步多调用（`actions` 数组）放到 P3，作为迭代节点的加速选项，不改变 coverage、审批和完成判定：
  - G1 用完整契约 21/21 正确，40 项一次列全；`maxItems` 小于剩余项时，模型填满上限、不重复、不失控。A6 的空白失控只出现在精简契约下。
  - `maxItems` 由运行时按 Profile 的 `max_batch` 与剩余项数取较小值生成。批内调用按顺序执行，每一项照常记 coverage；没做完的项留给下一步。
  - 只用于读取类，或已经通过整表审批的写入类迭代。
  - 代价：每多一项约多 17 个输出 token（约 0.55 s），远少于多走一步（一次 prefill 加一次解码）。

P2 实施说明（2026-12-08）：
- 声明：`WorkflowNode.Repeat`（`app.NodeRepeat`），来源为 `route_target_refs` 和 `result_cursor`，另有 `MaxItems`（最多 32）、`MaxItemRetries`（最多 2）、`ItemFacts`、`ScopeQualifiers` 以及求和／计数的 `Aggregates`；覆盖记录为 `WorkflowNodeState.Iteration`。运行时行为见 [Workflow 执行](workflow-execution.md#重复节点)。
- 与上面草案的不同：节点转到下一项时，Runtime 会推进 `ScopeRevision`，因为节点会带着下一项的 scope 重置到初始阶段；这样上一项的阶段状态不会带到下一项。冻结的项列表本身不变，因此不需要重新审批。
- 多目标 grounding：`RouteContract.MaxTargets`（天气 5，文档读取 8；写入和编辑仍只有一个目标）。grounding 填写 `RouteSlots.TargetRefs` 和每个目标的事实 `target.<i>.<key>`；每个文档都按单目标的方式预检。
- 重试与熔断：项重试是同一绑定项的新一步；重复调用熔断（连续 3 次相同指纹）不变，仍然生效。天气不设项重试，因为 Info 客户端已经会重试自己的请求。
- Profile 预算：`WorkflowPlan.Budget` 设置运行工具调用上限、运行时长和阶段数上限。没有加阶段时长覆盖：阶段时长仍取全局 `workflow_stage_max_duration_seconds`。
- 邮件分页：新增 `email.query` 能力（路由分支 `email`）和工具 `email.list`（能力 `email.mail.list`，每页 20 封）。cursor 由 Runtime 从 `page_cursor` outcome ref 绑定；每页数量求和为 `messages_matched`。
- 多城市搜索未接入：网页搜索本来就把整句请求作为一次查询，没有用例表明每个城市各搜一次回答更好。多城市场景由天气覆盖。
- 真实端到端发现了一个 mock 测试没有发现的问题：有 observation 之后 `observation.read` 也会可见，而 Runtime 驱动的 cursor 分页要求恰好一个可见工具。现在 Runtime 只把重复能力自己的工具交给这一页。
- 测试：单元和集成测试覆盖冻结、绑定、重试、全部失败时 blocked、cursor 分页与聚合、`MaxItems` 截断、审批摘要覆盖、天气部分失败、三个文件按顺序读取、95 封邮件分 5 页列出且 cursor 对模型隐藏，以及 `file.delete` 整表审批恢复后不重放已完成项。

P3 实施说明（2026-12-08）：
- 操作选择：`chatWorkflowDecisionSelection` 发送严格 schema，其中 `candidate_id` 是投影候选 id 的枚举，另一种回答只能是 `no_match`。`parseWorkflowDecisionSelection` 只接受裸对象（不接受代码围栏和前后文字），重试发送同一请求，不再附加 `REPAIR_REQUEST` 修复轮。节点的尝试上限不变，传输失败仍有第二次尝试。`extractJSONObject` 只留给 workflow 步骤解析使用，步骤的解析失败路径保留（见 4.4）。
- 图片补充：`inspectDocumentImage` 发送严格的 `document_image_semantic_v1` schema，删除了围栏剥离。
- 改动后在 Qwen4 上跑模型能力生产用例：63 次运行中完成 62 次，全部通过；两例操作选择 6/6。未完成的一次是浏览器用例的传输超时。
- `actions` 批量没有接入。P2 接入的迭代节点没有一个按项调用模型：天气和多文件读取的每一项都是直接阶段（真实 6 文件用例 6 次工具调用、没有步骤调用），邮件分页需要上一页的 cursor，本身只能顺序执行。批量没有可以加速的地方；等第一个按项调用模型的重复节点出现时再加。
- Embedding 经所有者确认已于 2026-12-08 退役。所有者确认剩下的麦当劳错例来自尚未完成的麦当劳工具，而不是路由，并且不再需要双通道融合作为回滚手段。代码和部署文件已不再包含该 lane（见 4.5）。

### 4.4 删除或保留的 Qwen3.6 适配

| 项 | 处理 | 依据 |
|---|---|---|
| 评测渲染器丢失 schema 属性顺序 | **先修**：捕获请求时保留原始字节或有序解码，重新生成 `requests.json` 再跑验收 | E 组 |
| workflow step 解析失败提示（转义 `\n`、不要 fence）及 parse_error 恢复路径 | **保留** | schema 约束下仍会出现非法 JSON：空白失控 5 次、引号截断；空白防护本身也要按解析失败重试。精简契约实验把这一行和其他格式行一起删了，不能证明单独删除无害 |
| 操作选择宽松抽取 `extractJSONObject` 与 REPAIR_REQUEST | 给 `chatWorkflowDecisionSelection` 加 strict schema，然后删除宽松抽取和修复轮 | D3：不带 schema 也 6/6 有效，加上 schema 无副作用 |
| 图片 enrichment 去 fence | 加 strict schema 后删除 | 同类，未单独测 |
| Tree 修复调用 | Tree 打分整体被 4.5 的直接决策取代，修复调用随之删除 | P 组 Tree 首次即有效 12/12；I 组 |
| request split 修复调用 | P0b 删除；split 校验保留，校验失败照旧按整句进入路由（外发请求照旧澄清） | G5：7 次校验失败，修复轮输出与首轮逐字相同，0 次修复成功，只让失败多花约 2 s |
| split 逐字核对 | 核对 span 时把中文弯引号"“ ”"与 ASCII `"` 视为同一字符，命中后映射回原文偏移，span 取原文字符 | G5：7 次失败中 4 次是模型把"“…”"写成 `\"…\"`。这是确定性的字符等价，不放宽语义；与 F 组"JSON 字符串里的引号"是同一类问题 |
| `maxRequiredToolFinalResponses`、语义修复轮数 | 门禁保留，次数改为配置项 | 属契约 |
| step 输出契约里的格式行 | **保留** | A 精简契约 72/81 对 78/81，且出现空白失控 |
| 工具描述 180 字符截断 | 删除 | B5 |
| 日期由运行时计算 | 保留 | D6 模型也会算，但日期计算属于契约 |
| goal 免责声明剥离、标题省略号、语言边界过滤 | **保留**，不再视为 Qwen3.6 适配。`StripDisclaimer` 还要清理历史记录中的旧免责声明（属数据处理）；`CutTitle` 判断的是服务端生成的占位标题；`keepGoalLanguage` 是与模型无关的运行时校验，成本很低 | G6：免责声明复制 0/71，目标名、边界、语言问题 0/37，Qwen4 下都不触发 |
| schema 去 `const` / `uniqueItems`、关闭开放对象 | 保留 | 属 vLLM/xgrammar 解码器问题，与模型无关 |
| **空白失控防护** | 新增，覆盖所有 strict-schema 调用（workflow step、goal、拆分、决策等），而不只是 workflow step：在流式读取中检测到连续空白后中止，按解析失败处理并重试一次；重试仍失控时按该调用的失败规则处理。也可改用 Python 前端并开启 `disable_any_whitespace`，但要另行验证 | A2、A6、F1 共 5 次输出到 4096 token 上限，后段全是空白；G6 goal 设置调用 4/41 次失控，其中一次重试后仍失控，单次输出 5.2 万字符（按 30 token/s 约要数分钟）。Rust 前端不支持 `disable_any_whitespace` |
| thinking 开关 | 统一移入 profile（`thinking: off`），删除约 20 处硬编码的 `ForceDisableThinking`；`chat_template_kwargs` 由 profile 适配层生成 | 去冗余；模型特性归 profile |
| 视觉 28px 网格估算 | 移入 profile：Qwen4 profile 用 `vision_grid_px: 32`，保留 +128 余量；profile 另设单图像素上限，超出的图片在发送前按比例缩小，上限值在 P1 用识图和 OCR 用例确定 | G4：实际约每 1024 像素一个 token，28px 估算多估 1.3–2.9 倍（安全但浪费 admission 预算）；服务端没有像素上限，一张 4032×3024 的手机原图约 11.8k token |
| 服务脚本中的 qwen3 parser、`qwen3_next_mtp` | 改为由 profile 提供（qwen4 parser、Qwen4 MTP） | 去硬编码 |

### 4.5 意图识别交给模型直接决策

**结论：在 Qwen4（thinking off）下，可以由模型自主完成意图识别，而且应当这样做。** 依据：
- 准确率：直接决策 97.4%（held-out 99.4%），与无超时的 Tree 97.5% 相当，远高于 Embedding 单通道的 72%；错误路由只有 0.4%。
- 速度：直接决策单路 0.78 s；Tree 要为 38 个候选逐个输出分数，单路 22 s，已逼近生产 30 s 超时，3 路并发时 35% 超时，现行融合在 Qwen4 下实际不可用。
- 稳定：三个 seed 下 246 条中 244 条结果一致；私有记录这类"无能力可服务"的请求，4/4 判为 no_route。
- 定稿措辞复测（G2）：改用决策措辞后，无会话历史 97.6%、错误路由 0.3%；带 32 条会话历史 97.0%、错误路由 0.4%，p50 0.89 s。

"自主"的边界。模型只替代"给候选打分 + 融合阈值"这一步，其余路由契约保持不变：
- 输入不变：Catalog 筛出的合格候选投影（描述、not_for、hard negatives、正例），加上当前轮资源、近期会话和文档记录等有类型的上下文。
- 输出是 strict schema，三选一：`{"decision":"route","candidate_id"}`、`{"decision":"clarify","candidate_ids":[a,b]}`、`{"decision":"no_route"}`。模型不能改写请求、绑定资源，也不能产出 `RouteDecision`。
- 运行时仍负责：校验候选 ∈ 合格集合，组装 `RouteDecision`（确定性 grounding、槽位、资源绑定），然后经过 Policy/Approval。有类型的 UI 动作和持久化 resume 仍然绕过语义分类。
- 澄清与无路由需要改代码，不能直接复用：
  - 现有 `routingClarification`（`clarification_choices.go`）只在判定为 low/ambiguous 时生成选项，并按融合分数与 `ClarifyFloor` 过滤 Top-2。
  - 直接决策没有分数。clarify 改为：用模型给出的两个候选，经 `candidateExecutable` 和 `routeBinding` 过滤后生成选项。
  - no_route 的用户可见行为要重新定义：现行 low 判定会给出候选选项，而 no_route 表示没有可服务的能力，直接说明无法处理、不给选项（落到 `RouteUnmatched`）。此行为变化已确认（2026-12-07），仍须按 `CLAUDE.md` 做 UI 验证。
- 模型调用失败时按既定规则回复"模型暂时不可用"，不回退到 Embedding（单独 72%，不够可靠）。
- **写入类候选的门槛（已定，2026-12-07）**：
  - 现行融合对写入类操作（`isMutation`：create/edit/transform/delete/interact）另设更高门槛（`mutation_minimum`/`mutation_margin`，见 `semanticrouting/fusion.go`），并在任一通道失败时阻止写入。直接决策没有这道门槛，改由下游审批按操作类型兜底，不再依赖路由阈值。
  - 实测 3 次误判里有 2 次落到 `goal.manage#create`；同一条请求的两个 seed 给出相同的错误结果，所以"两次独立判定一致才执行"挡不住这类错误，不采用。
  - 各写入类候选的处理（已核对工具的 `RequiresApproval`）：

    | 候选 | 执行工具 | 现状 | 决定 |
    |---|---|---|---|
    | 文档编辑 `document.edit#edit` / `#transform` | docx/xlsx/pptx/text 编辑工具 | 已有审批 | 不变 |
    | 删除文件、邮件发送、麦当劳下单 | `file.delete`、邮件发送、`mcd.purchase.commit` | 已有审批 | 不变 |
    | 提醒（定时任务）`schedule.manage#create` / `#edit` / `#delete` | `reminders.create` / `update` / `cancel` | 无审批 | 新建、修改不加确认；**删除新增审批** |
    | 目标 `goal.manage#create` / `#edit` / `#update` | goal workflow（DirectOnce） | 无审批 | 不加确认 |
    | 药箱新建/修改 `medicine.box_edit#create` / `#edit` | `medicine.box.write` | 无审批 | 不加确认 |
    | 药箱删除 `medicine.box_edit#delete` | `medicine.box.write` | 无审批 | **新增审批** |
    | 编码代理 `coding.agent_manage#interact` | Happy MCP | 远程操作需审批（`happyapproval`） | 不变 |
    | 浏览器交互 `browser.interaction#interact` | 浏览器点击/输入 | 点击按设计不审批（`browser_automation_test.go` 有断言） | 维持无审批，接受误路由风险 |

  - 药箱删除的审批由运行时判断，不改工具：新建、修改、删除共用一个整批提交的 `medicine.box.write`，不能把工具整体改成需要审批，否则新建和修改也会被拦。运行时检查冻结的批次中是否含删除项（批次操作本已由运行时推导），含删除时走 Policy/Approval，审批对象是整批参数摘要；不含删除时照常直接写入。
  - 提醒删除的审批同样由运行时判断：经语义路由进入 `schedule.manage#delete` 的 `reminders.cancel` 调用走 Policy/Approval，审批对象是要取消的提醒及其参数摘要。客户端日程页上已有的取消等有类型 UI 动作保持现有交互，不加审批（`CLAUDE.md`）。

随之可以删除的部分：
- Tree 逐候选打分契约、Tree 修复调用；
- 融合 alpha，以及 clear/ambiguous/mutation/degraded 各阈值和 margin（`default_calibration.json`）；
- Embedding 路由通道、启动时的向量索引以及 `sparkclaw-embedding` 服务。P0b 把 Embedding 移出路由决策，服务继续运行以备回滚。经所有者确认，它已于 2026-12-08 退役：所有者确认剩下的麦当劳错例来自尚未完成的麦当劳工具，而不是路由，并且不再需要双通道融合作为回滚手段。代码和部署文件已不再包含该 lane（没有 `LaneEmbedding`、embedding 相关 operation、`SPARKCLAW_EMBEDDING_*` 配置、compose 服务或容量 profile 中的 lane）；主机上已在运行的 `sparkclaw-embedding` 容器随下次部署停止。路由变体保留 `embed_texts`，现在只作为决策提示词中的正例。

需要保留或补充：
- 候选投影、not_for、hard negatives、正例照旧由各 Profile 维护。它们现在是模型做决策的依据，不再只是打分依据。
- held-out 语料与其互斥约束保留；评分口径改为：标签样例要求 route 到期望候选，私有记录样例要求不 route。
- 候选多到投影超出份额时，才需要先做检索预筛。当前 38 个候选约 11k token，不需要。
- 超时：直接决策新增独立的 `decision_timeout_ms`，值为 10000（实测 p90 0.96 s，最大 2.6 s）。现有 30 s Tree 超时随 Tree 一并删除；`split_timeout_ms` 15000 和 `routing_timeout_ms` 45000 不变。
- 决策提示词（定稿，G2 已验证）：
  - 候选投影、上下文与 Tree 请求相同。
  - system prompt 中所有打分措辞改为决策措辞：开头改为"判断所给能力树中哪个候选（如有）服务这条请求"；"打分前"改为"决定前"；not_for 规则改为"不选该候选，转而考虑其 use_instead 候选"；私有记录规则改为"不选这些候选，没有合适的受治理能力时返回 no_route"。
  - 输出说明换成三选一，请求标记改为 `INTENT_ROUTING_DECISION_REQUEST`。
  - 逐字文本见第 8 节 `cases2.py` 的 `REWRITE` / `DIRECT_TAIL`，实施时按生产代码的写法落地。
- 路由总延迟（G5 + G2，单路）：请求拆分 p50 1.77 s、p90 2.25 s，加上直接决策 p50 约 0.85 s，合计 p50 约 2.7 s、p90 约 3.3 s。P0b 验收：拆分加决策 p90 不超过 5 s，超时率不超过 1%。
- 请求拆分本身（G5）：
  - 修复轮删除（见 4.4）；
  - 逐字核对兼容弯引号；
  - 拆分漏掉"我想"等非业务字词时，按现有规则以整句进入路由，不影响结果；
  - 外发场景仍由校验兜底并澄清。

剩余错误：
- "我打算以后每天早起"被判成 `goal.manage#create`（标签为 `conversation.answer`），属于标签边界本身有争议。带会话历史时（历史里有"记成我的一个目标"），3 个 seed 都这样判。新建目标不需要确认，但只会新建一个可删除的目标，没有外部副作用。
- "麦当劳上一单成功了吗"有 1 次被判成下单；下单流程本身有确认和支付审批，不会直接产生副作用。
- 5 条"查询麦当劳订单状态/取餐码/清空购物车"判为 no_route，而语料期望 `conversation.answer`。两者对用户的结果一样，都是告知无法处理。

## 5. Profile 与部署

- 新增 profile `sparkclaw-product-qwen4-v1`：Fast/Deep 物理模型都是 Qwen4-35B-A3B-FP8，`context_tokens` 262144，输出预算沿用 product-v1，`thinking: off`，parser `qwen4`，镜像 `qwen4-arm64-cu132`。
- 显存约 68 GiB（Qwen3.6 NVFP4 约 40 GiB）。部署前要核对同机的 guard、OCR、ASR 能否共存（embedding 已于 2026-12-08 退役）。
- 解码约 30 token/s（Qwen3.6 NVFP4 约 49），prefill 约 5.4k token/s。延迟预期同步写入产品说明和超时配置：stage 180 s、run 1800 s 由 Profile 声明。
- 服务参数沿用 `serve_fast.sh` 的 `--max-num-batched-tokens 8192 --enable-chunked-prefill --async-scheduling --enable-prefix-caching`（G 组按此实测），parser 改为 `qwen4/qwen4`，并去掉只适用于 NVFP4 的 `--quantization modelopt --moe-backend marlin`。KV 8G、262k 上下文时可容纳 731k token（约 2.79 路满窗并发），`max-num-seqs 4` 不变。

## 6. 实施顺序

| 阶段 | 内容 | 完成标准 |
|---|---|---|
| P0a | 换模型前的准备，不改变线上行为：修评测渲染器的属性顺序并重跑生产 17 例作为基线；为所有 strict-schema 调用加空白失控防护；thinking、parser、视觉网格（32px）收进 profile；新增 qwen4 profile 和服务参数（第 5 节） | 重新生成 `requests.json` 后，生产 17 例在 Qwen4 上全部通过；现有 Qwen3.6 profile 行为不变 |
| P0b | 换模型，与意图识别改为模型直接决策（4.5）同时上线，否则 Tree 超时会让三分之一请求落入澄清。包括：定稿的决策提示词、clarify/no_route 映射、`decision_timeout_ms`、split 修复轮删除与弯引号核对、药箱删除与提醒删除审批（运行时判断）、Embedding 移出路由决策（服务保留，作回滚用）、多来源与多轮用例 | 246 条路由语料加新增用例：直接决策正确率不低于 97%，错误路由不高于 1%（门槛已确认）；拆分加决策 p90 不超过 5 s，超时率不超过 1%；Qwen4 与 embedding、guard、OCR、ASR 同机显存共存核对通过；澄清与无路由的 UI 验证通过 |
| P1 | 4.1 上下文份额化与 step 请求前缀稳定；工具描述去截断；模型生成收尾的 Profile 改走纯文本合成；profile 单图像素上限 | 新增长历史、会话快照、引号用例并入 `scenarios.json` 且通过；放宽到份额上限时单步首 token 时间不超过 15 s；73k 历史上追加一条 observation，首 token 时间不超过 3 s；UI 不变 |
| P2 | 4.3 迭代节点（含 items grounding、整表审批、coverage 持久化与续跑）、Profile 级预算、运行时聚合；先接文档多文件读取、多城市天气/搜索、邮件翻页 | 真实端到端：6 个文件汇总、5 页邮件计数正确；审批后续跑不重放已完成项；审批与 Policy 行为不变 |
| P3 | 去掉选择/enrichment 宽松抽取；迭代节点接入 `actions` 批量（4.3）；满足 4.5 下线条件并经确认后下线 Embedding 服务（已于 2026-12-08 退役） | 对应用例通过；批量与逐项执行的 coverage 结果一致 |

每个阶段都要满足 `CLAUDE.md` 的 UI 约束：原有页面、入口、交互不变，并验证原有交互。

## 7. 未覆盖与限制

- 用例是按生产形态合成的，不是线上流量。每例 2–5 个 seed，结论说明方向。
- A–F、I 组的延迟在 3 路并发、默认 batched-tokens 下测得，只作量级参考；需要定验收值的延迟（拆分、直接决策、首 token 时间）都已在 G 组按生产参数单路复测。
- 未测，在对应阶段补用例：邮件分析、web 投影、浏览器读取三处放宽后的效果（P1）；单图像素上限的取值（P1）；step 请求前缀稳定后的实际首 token 时间（P1 验收）；Qwen4 MTP 部署形态（不在本设计范围）。
- 生产 17 例的 workflow step 结果受 E 组缺陷影响，需在 P0a 修复后重跑才能作为验收基线。
- 意图识别只用 web 来源语料，会话历史是 32 条合成消息。手机、手表、外部 MCP 来源的合格候选不同，真实多轮指代场景也没有覆盖；这些在 P0b 要补用例。路由语料最初是在 Qwen3.6 时期写的，部分标签边界（如计划类陈述）本身有争议。
- G6 goal 每个场景只跑 5–8 次，覆盖新建设置和每日跟进；迁移和复盘没有覆盖。每日跟进用的是合成的搜索结果。

## 8. 数据位置

- 252：`~/qwen-eval/adjust/`。用例生成 `cases.py` / `cases_f.py` / `reorder.py`，执行 `run.py`，评分 `score.py`，原始输出 `raw-*.jsonl`，汇总 `summary.txt` / `scored.json`，生产 17 例 `prod17.json` / `accept17.json` / `scored17.json`。
- 评测前容器配置备份：`~/qwen-eval/ctx/dsh-qwen4-252.original.inspect.json`。
- 意图识别：生产 Tree 请求 `tree_bodies.jsonl`（用临时测试经生产 `scoreTreeChannel` 捕获，已删除该测试），直接决策请求生成 `direct.py`，原始输出 `raw-ID.jsonl`（直接决策）/ `raw-IT.jsonl`（无超时 Tree），融合基线 `fusion_outcomes.json` / `fusion.log`，评分 `score_intent.py`。
- 补测 G 组：
  - 252 `~/qwen-eval/adjust/`：用例生成 `cases2.py`（复用 `cases.py` 的生产形态构造；含定稿决策提示词 `REWRITE` / `DIRECT_TAIL`），执行 `run2.py`，评分 `score2.py`，原始输出 `raw2-G1..G4.jsonl`，带会话历史的 Tree 请求 `tree_bodies_hist.jsonl`；
  - 容器切换脚本 `~/qwen-eval/ctx/relaunch.py eval|restore`；
  - G5 拆分与 G6 goal 用临时 Go 测试经生产代码跑出，测试已删除。结果 `split.jsonl` / `splitraw.jsonl` / `goal.jsonl` / `goalupdate.jsonl` 已复制到 252 的 `~/qwen-eval/adjust/g56/`。

## 9. 2026-12-17 补充覆盖

本轮使用托管的 `/fast` 端点和 profile `sparkclaw-product-qwen4-v1`，全部经生产代码执行。

### 9.1 字符串长度限制会破坏受约束的文本

- 在该端点上，字符串 schema 只要带 `minLength`、`maxLength` 或宽泛的 `pattern`，就无法输出换行、双引号和反斜杠。让模型照抄 `He said "yes"`，只得到 `He said `；三行文字变成一行。不带限制时可以原样抄写。
- `modelrouter` 现在会从发出的 schema 中去掉 `minLength` 和 `maxLength`，各调用方仍会检查或截短最终结果。`pattern` 保留，因为只有颜色值和一个 ID 使用它。
- F 组的引号截断可能有一部分由此造成，因为当时的最终回答带有 `minLength: 1`。F 组没有重跑，由它得出的规则不变。

### 9.2 结果

| 范围 | 结果 | 开关 |
|---|---|---|
| 12 页 PPTX 整份改写 | 修复前每次都失败，修复后 4/4；单步输出约 900 token，耗时 4 s | `SPARKCLAW_RUN_REAL_PPTX_DECK` |
| XLSX 操作选择 | 58/60 和 57/60（门槛 0.95），删除 8/8，困难负例 12/12 | `SPARKCLAW_RUN_REAL_XLSX_OPERATION_EVAL` |
| 麦当劳点餐意图与排序 | 8 条意图和 9 条排序通过；修正 schema 顺序和字段说明前，5 条意图失败 4 条 | `SPARKCLAW_RUN_REAL_MCD` |
| 目标设置、长邮件检查、复盘 | 6 个请求的设置 5 轮全过；检查和复盘 3/3 | `SPARKCLAW_RUN_REAL_GOALS` |
| 文档图片描述 | 8/8 张，全部进入上下文 | `SPARKCLAW_RUN_REAL_DOCUMENT_IMAGES` |
| 药品文字录入 | 48/48；把年份直接提供给模型之前，“明年六月”12 次中有 5 次被读成今年 | `SPARKCLAW_MEDICINE_REAL_MODEL_URL` |

- XLSX 语料有改动：原先没给新值、目标不存在或要求改成现值的正例，改成了可以执行的请求。操作类型、门槛和负例不变。改动前后的结果不可直接比较。
- XLSX 仍不一致的两条用例只匹配一个单元格，`update_cell` 与 `replace_text` 的效果相同。

### 9.3 速度

托管端点的生成速度约为 117 token/s，高于在 252 上测得的 30 token/s；它报告的窗口为 792064 token，profile 使用 262144。超时设置没有改动。单台 GB10 的本地部署没有重测，30 token/s 的估计在那里仍然适用。

### 9.4 在 252 上测试照片、DOCX 和 PPTX 视觉检查

本轮使用 252 上的 vLLM 容器（`qwen4`，窗口 32768 token，约 24 token/s）和真实文档的副本。9.1 的长度限制问题在这里同样存在。

| 范围 | 结果 |
|---|---|
| 药品包装照片 | 1 张照片，5 次全对，每次 8–11 s |
| DOCX 端到端编辑 | 13 个请求跑两轮，修复后全部符合预期：12 个编辑、1 个被拒绝的插入表格；每个 9–33 s。输出与源文件逐段比对 |
| PPTX 视觉检查 | 8 个有缺陷的页面全部检出；8 个正常页面中 6 个没有报告问题，另外 2 个各有一条主观意见；每次检查 9–41 s |
| PPTX 视觉修复 | 不可靠：重叠和错位在部分轮次中修好，其他修复则把文字缩到无法阅读，或移到别的内容上 |

发现并修复的问题：

- 请求中带中文引号时，请求拆分会提前结束：模型把 `“` 写成 `"`，JSON 字符串被闭合，之后一直输出空白直到超时。现在提示词中显示为 `「」`，由 Runtime 还原用户原来的字符。托管端点上的路由结果为 287/295，误路由 1 个，基本不变。
- “把所有 X 都替换”会因目标不明确被拒绝。替换工具现在有 `all_occurrences` 参数，模型必须回答。没有说“所有”的请求也可能被理解为全部替换，但执行前仍需审批。
- DOCX 的同一个 run 中有多处匹配时，只会留下一处替换。此前由完整性检查拦住，没有发布错误文件。
- 视觉检查从未定义各个判定值，所以卡片上的文字会被当成遮挡。提示词现在给出了定义。
- 修复计划调整层级或删除形状后，后面的操作会改到别的形状上。
- 模型客户端会复用 vLLM 空闲 5 秒后关闭的连接，导致 EOF 失败。现在空闲 3 秒就主动关闭。

本轮的局限：

- 视觉修复应保持未启用（默认如此）。没有任何修复操作能改文字颜色，因此文字对比度低的问题无法修复。
- 渲染器是 Gotenberg 8.36.0 和 LibreOffice 26.2.5.2，不是固定版本 8.40.0。提示词是对着其中大部分页面调整的；后来加入了 4 个正常页面，其中 1 个有误报。
- 药品照片只有 1 张。超过 32768 token 的整篇编辑没有在 252 上跑。
- 开关：`SPARKCLAW_MEDICINE_REAL_PHOTOS`、`SPARKCLAW_RUN_REAL_DOCUMENT_EVAL`、`SPARKCLAW_PPTX_VISUAL_REAL_CONFIG`。
