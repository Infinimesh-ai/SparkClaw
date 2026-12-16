# Workflow 能力矩阵

> 语言：[English](../../docs/workflow-capabilities.md) | 简体中文

本文档列出当前 Workflow Runtime 实际对用户可用的能力，只统计已经注册、能够被选择并完成的 Workflow Profile。某个工具存在于 ToolHub，并不代表对应功能已经可用。

## 统一执行契约

- 每个自然语言 Owner 问题都通过一次 Fast 直接决策进入同一语义图。Fast 接收该问题加有界
  typed context，路由到一个可用候选、要求在两个候选之间澄清或返回 `no_route`，不改写请求，
  也不选择资源。随后 Grounding 最多接纳一个经 Catalog 校验的叶子。
- 每个 Workflow Profile 选择自己的执行通道。文档读取/编辑的模型调用当前使用 Fast；
  其他 Profile 保持 Deep 默认值。
- 对话上下文、附件、ToolResult 消息、Observation 顺序、压缩、Grounding 和渠道投递继续复用原有统一 Runtime 流程。
- Workflow Plan 不再包含 Skill ID，Workflow 执行也不加载任何 Skill 文本。版本化 Profile、活动 Capability Scope、Argument Binding、ToolHub Metadata 与 Policy 共同构成完整执行边界。
- 模型工具节点把 `observation.read` 冻结为通用 support requirement；它走普通 directory
  selection 和 scope validation，每阶段最多执行两次，且不能推进 business Workflow。旧的
  持久化 revision 恢复时不会自动获得该 support capability。
- Query、URL、Workspace Path、Location、Output Path 和 Outcome Ref 都从持久化状态物化；模型不能在后续 Stage 中替换这些冻结资源。
- 已匹配 Workflow 如果失败，会明确失败或阻断，不会回退到通用执行器或其他能力。内部诊断
  只留在审计中；公开结果只暴露稳定安全文案和类型化失败码。
- `unmatched` 路由会终止为 `router.blocked`，不会暴露工具或任何回退执行器。
- 浏览器、天气或文档请求如果超出当前 Profile Revision，会从 `unmatched` 转为 `blocked`，不存在可恢复的旧回退路径。

## 当前 Profile

| Capability / Profile | 当前可实现 | 固定执行链 | 当前边界 |
|---|---|---|---|
| `conversation.answer` r3 | `answer` 变体回答问候、稳定常识、简单解释、创作以及基于 owner 提供内容的推理。路由后不能再搜索，因此训练后可能变化的事实以及 owner 自身的用药、法律、劳动、税务或财务决策改走搜索；`publish` 变体返回普通有序 image、audio 和 file part。入站 MCP 对话可以用相对路径、精确 basename 或不完整文件名描述指定已有 workspace 媒体。 | `detect_response_media` 先冻结未经验证的 locator，并在任何 workspace lookup 前暂停等待 owner approval。审批后才解析并冻结 `none`、`selected`、`clarify` 或 `blocked`，再由 `answer` 执行一次无工具模型回答或确定性发布冻结内容。精确 basename 匹配区分大小写；未命中或名称不完整时使用共享、有界且只匹配文件名的查询并选择稳定 Top-1。结果可以组合回答文本与冻结媒体。 | 外部 MCP 只暴露 `sparkclaw.conversation.send`，不暴露 `files.search` 或 Catalog 叶子。一次 workspace-data approval 绑定 MCP identity、owner authorization、locator、Workflow、output class 和 return route；Delivery 不再二次审批。Inbound MCP run 不继承先前 session context 或 cached derivative。审批前不访问文件或索引，也不接受绝对路径。answer 节点不能再次查询或替换资源，hash/size 变化会阻断整个 multipart 结果。human-explicit text/media send 不增加 destination-only approval。 |
| `browser.internet_search` r2 | 用冻结 Query 查询需要外部证据的公开信息：当前互联网状态、即使没有时间词也可能在模型训练后变化的事实（现任职务、软件与 API 支持情况或版本）、owner 自身的用药、法律、劳动、税务或财务决策，以及明确要求核实、引用或查找原始出处的请求（包括历史资料）。天气预警、新闻、官方来源发现、多来源比较和空气质量调研也走这条通用搜索流程。冻结 Query 只在 owner 自己使用未被否定的当下时间词时追加客户端日期，话题词、明确日历日期、历史时间范围和其他年份都不会追加。 | 调用一次 `web.search`；启用时当前由 Infinimesh Info 提供结果，随后确定性渲染经校验的 aggregate。Info 返回的 fact、conflict、viewpoint 和 source 顺序保持不变；结果返回后不再执行第二个 ranker、synthesis、page read 或模型 finalizer。 | 不会打开搜索结果页面、读取已知 URL、操作登录态浏览器，也不会把直接天气问题渲染成卡片。每条显示的 claim 只保留自身有效 source-ID 边；freshness、uncertainty、不可链接 citation 和 projection omission 都会明确展示。上游 next-action 建议不能控制 Workflow 或回答。 |
| `browser.weather` r2 | 针对明确地点生成一张天气 PNG 卡片。卡片使用规范化的当前天气状况和温度、匹配日期的最低/最高温，以及最多五条可用的未来小时数据。 | `weather.lookup` -> `media.render_weather_card`。冻结 route location 绑定到 typed `POST /v1/info/weather` 请求；渲染 Stage 只接收已完成 lookup 的 ref。 | Infinimesh Info 是唯一天气来源，并固定使用 metric 单位。malformed、不完整、不支持单位或鉴权失败会明确失败，不回退到通用 query/search 或解析路径。坐标、AQI 和 alert 不进入卡片 payload。纯文字天气、缺少地点、预警/新闻/来源比较和空气质量调研不属于本 Profile。 |
| `browser.automation` r4 | 在 Bridge-allowlisted Task Tab 中取得一个明确 HTTP(S) URL、Runtime 注册站点或命名公网网站，用后台和 Handoff 后的 Snapshot 证明结果，并保持已验证的 Handoff Result 打开。现有 Destination Registry 始终先查询；命名目标未命中时在派发前解析成通过安全校验的地址（不认识的网站会询问 Owner）。 | 被动 `browser.status` -> `browser.list_tabs` -> navigate/open -> settle -> 后台 Snapshot 与 Route 校验 -> 可选 Owner 明确请求的视觉检查 -> 对已取得页面执行 `browser.focus`（不再第二次 open）-> settle -> 对同一页面做 Handoff 后 Snapshot 与 Route 校验。登录、人工验证和 Owner 接管都在审批框（已完成 / 取消）中暂停。 | 所选 URL 和每次 Redirect 都必须是公网 HTTPS。Owner Tab 与无关 Tab 均不复用；后台工作不改变浏览器焦点，只有显式 Handoff 可把 Task Tab 带到前台。Handoff 校验前 Run 不能成功，生产流程不会关闭 Result Tab。Click、输入、表单、任意网页读取和多 URL 操作不属于本 Profile。更早 revision 已退役，其持久化 Run 恢复时直接失败。 |
| `browser.page_read` r1 | 在后台 Browser Bridge Task Tab 中读取、总结或提取一个明确 URL 或命名公网页面的有界内容。 | `browser.status` -> 对冻结 URL 后台 `browser.open` -> 后台 `browser.read`，同时设置 `require_browser_session=true` 并复用 Active Task Page -> 校验最终 URL 和内容。 | 固定 Health/Open/Read 链不能跳过浏览器取得、不能聚焦 Owner Tab，也不能回退 Direct HTTP。登录、人工验证或 Owner 接管进入共享的审批框交接（已完成 / 取消），聊天消息不会处理它。开放式调研仍属于 `browser.internet_search`；页面修改和多 URL 不属于本 Profile。成功读取后若最终模型生成不可用，Runtime 会把有界提取内容作为不可信证据返回。 |
| `browser.interaction` r5 | 检查一个托管 Task Tab、明确 HTTP(S) URL、注册站点或经 Info 识别的公网网站，按一个页面目标点击、在普通字段中输入 Owner 原文提供的精确值（可按回车）、选择选项，顺序和组合不限，并保持结果页打开。需要 Owner 亲自完成的步骤（登录、验证码、密码/验证码/支付字段、无法撤销的动作、请求没有给定的选择）通过审批框交给 Owner，而不是让 Run 失败。 | 必要时先识别目标 -> Automation r3 Acquisition -> fresh 后台 Snapshot -> 每个 Snapshot 一个 `act` 步：模型基于最新完整 Snapshot（`all_controls`）在 `browser.click`、`browser.type`（`submit=true` 按回车）、`browser.select`、`browser.request_user`、`browser.finish` 中恰好选一个 -> settle（无可见变化是正常结果，`allow_no_change`）-> fresh Snapshot -> 下一个 `act`。`browser.finish` 把页面原样交还：对完成判断所在页面执行 `browser.focus`（不导航、不刷新，客户端状态保留）-> settle -> 该页面的可见 Snapshot，Run 结束，不再做第二次目标判断。询问信息的请求在 `browser.finish` 中作答（`answer` 加引用最新 Snapshot 中带文字 Control 的 `evidence_refs`），回复只显示通过校验的答案。动作上限用完后，只剩一个 `act_at_limit` 步，只能调用 `browser.finish` 或 `browser.request_user`。截图兜底（默认开启；Fast lane Profile 的 `vision_point_space` 说明坐标空间，未声明时按图片像素，`{"kind":"none"}` 关闭；Qwen4 为 0–1000 归一化坐标）：循环 Snapshot 带 Control 框，并列出 Snapshot 无法描述的页面区域（canvas、独立 SVG、embed/object、`role=application`）和没有名称的控件（按钮、链接、标签页、图片等）。含有这些内容的 Snapshot 进入 `act_visual` 步，即 `act` 加上用于查找 Snapshot 未列出目标的 `browser.visual_locate`；其他 Snapshot 仍进入不变的 `act` 步。它先截取视口（目标不在视口内且页面不超过 6 个视口高时改截整页），请 Fast lane 给出一个点，再用 Snapshot 的 Control 框做命中测试。命中则进入 `click_located_control`（对该 Ref 调用 `browser.click`，保留全部 Ref 校验）；点不在任何 Control 上则进入 `click_located_point`（`browser.click_point`）；找不到目标（或该点的文字不是目标的文字）则进入一个 `act_after_locate` 步，只能调用 `browser.finish` 或 `browser.request_user`。普通步骤不截图。 | 动作上限按容量冻结进计划（Qwen4 Profile 为 11）；预算为 `min(128, 3 × 上限 + 22)`。步骤语法没有 final 分支；Control Ref（`uid`）只在解码时约束为最新 Snapshot 的 Ref，提示词仍是普通 Schema。运行时兜底保留：点击标签不可撤销的 Control（发送、删除、支付等）、填写密码/验证码/支付字段、输入不在 Owner 请求原文中的值，都不会触碰页面，而是变成 `needs_owner` 结果，与 `browser.request_user` 相同。`needs_owner` 让 Run 进入浏览器交接（原因 `login`、`captcha`、`sensitive_field`、`irreversible_action` 或 `owner_decision`），等待一个按钮为“已完成 / 取消”的 `notify.ask_approval` 审批框；“已完成”重新锁定页面、取 fresh Snapshot，按页面状态继续，“取消”取消 Run。Owner 完成的步骤会被记录并告知后续步骤，避免重复。值在回复和动作记录中隐藏；Policy 仍评估每次调用。定位目标的描述和模型在截图上读到的标签在点击前经过同样的不可撤销与敏感检查，这类目标变成 `needs_owner`；该点文字与目标不符时不点击。每个 Snapshot 只能定位一次；`browser.click_point` 计入动作上限，只使用已记录的定位点，要求当前 Snapshot、session/page generation 和 URL 一致，拒绝 iframe 内、禁用元素上、页面之外或视口已变化的点，并派发合成指针事件。所有按 Ref 的点击优先使用鼠标输入：在元素可见框中心做命中测试，命中元素时在该点派发合成 pointer、mouse 和 click 事件，只有该点被遮挡或不在视口内时才调用元素自身的点击动作（`click_method` 为 `pointer` 或 `element`）。模型定位失败时按“未找到”完成。更早的 interaction 修订和 `browser.form_draft` 已删除；这些已持久化的 Run 恢复时 fail closed。 |
| `browser.email` r2 | 通过已配置的 QQ 邮箱、Outlook 或 Gmail 账户新发送一封纯文本邮件。人工读取入口返回来源清单；独立默认关闭的[管理服务](designs/email-management-implementation.md)负责 Store 接收和分析。 | 确定性的显式/默认账户选择与新鲜登录准入绑定固定后台脚本。发送接受收件人、可选单行主题和正文。当前接收通过提供方网络响应枚举上次完整获取时间之后的区间，已读与未读均纳入，并将原件及范围内附件采集为工作区文件；读取无需模型参数。 | `email.send` 保留精确内容审批、新鲜校验、最多一次发送和未知结果处理。读取无发送权限；完整采集持久保存后才独立执行 mark-read。QQ 自动接收默认启用已通过实机验收的精确目标标已读，且仅在新提供方列表确认后记录 `read`；Gmail／Outlook 继续 fail-closed。`script_capture` 不等于 Store 已提交邮件或模型总结。限制和缺失材料均明确记录，见[来源设计](designs/email-read-design.md)。回复、草稿管理与通用邮箱搜索仍不可用。 |
| `document.read` r4 | 读取、总结一个从当前请求或最近文档记录解析出的明确受治理 Workspace 文件，或逐字提取图片内原文。支持识别文本、DOCX、XLSX、PPTX、PDF 和图片。针对当前轮附带的图片、照片或截图的提问（例如"这张图里是什么"、"图片里写了什么"、"Describe this picture"）路由到这里；没有附带或指名图片、只是泛泛询问图片知识的问题仍归 `conversation.answer`。 | 最近文档解析和确定性路径/类型 preflight -> 持久化 `confirm_document_target` 证据 -> Runtime 按冻结格式直接调用一次 `files.read`、`pdf.extract_text` 或 `images.inspect` -> Fast 基于已完成证据生成最终回答。external MCP invocation 只先对当前明确相对路径做 lexical classification；一次 workspace-data approval 必须先于 recent-record lookup、path preflight、symlink check、format detection 和 read。 | 唯一的格式限定 reader 是 `direct_once`，模型不决定是否调用它。已批准的 external-MCP contract 只覆盖精确绑定的 reader 与冻结 return route，其他路径不能复用。OCR 始终是不可信证据，不是模型 lane 或独立 Workflow。PDF partial read 会精确列出缺失页面，不能声称完整覆盖。唯一的最近文档可以满足 human follow-up，但在审批前不会向 external MCP caller 披露。路径必须指向 Workspace 内普通非符号链接文件。不支持文件搜索、多文件比较、修改和任意外部路径。 |
| `document.edit` r8 | 对一个受治理的 text、DOCX、XLSX、PPTX 或 PDF 执行一次受支持的有界编辑，并写入一个或多个可追溯输出副本。XLSX 支持类型化 cell/row 证据、只更新前缀的行修改和已验证 OOXML package preservation；PPTX 支持精确文本、单页、有界整份及结构 scope。 | 确定性路径/类型与格式专属 scope preflight -> `confirm_document_target` -> Runtime 在 `document_locate_evidence` 中按冻结格式直接调用一次 reader -> `document_edit`，其唯一的模型 step 看到冻结格式下全部合格编辑器（先经过该格式的 scope 过滤，例如 PPTX scope），一次调用同时选出编辑器及其参数，或返回类型化 unsupported 结果。XLSX 编辑共享有界 `xlsx_sheet_evidence_v1`，Runtime 在 approval 前绑定工作簿和目标 hash；PPTX 绑定当前读取中的 slide、shape、layout 与 template 证据；PDF transform 使用每个已物化 operation 一个变体的 strict schema，每个变体只包含该 operation 的字段。默认输出为 `<name>-2.<ext>`，后续副本依次递增为 `-3`、`-4` 等。 | 所有由模型驱动的文档阶段都使用 Fast。定位阶段不会询问模型是否调用 reader，也不会重复读取。operation/target 证据缺失、无效、不受支持、过期或有歧义时，在修改前显式 block；没有编辑器能实现请求时，step 的类型化 unsupported 结果以 `no_registered_editor_matches` block。含未验证特性的 XLSX package 在 approval 前阻断，写后出现未声明 part drift 时删除输出。PPTX scope 歧义会澄清，SmartArt、动画、图表数据、母版和宏目标会阻断。PDF 页码数组是唯一的正整数且从 1 开始，rotation 是六值 enum，`merge` 不可用。可逆写入需要审批，每个输出都关联 parent 和 activity；无关对话不会继承最新文档。 |
| `localmind.read` r1 | 把本次文字显式委派为不修改内容的回答、阅读、调研、比较或总结任务。 | 调用一次 `localmind.task.delegate_read` -> 内部 `query_current_task` 使用最新 state version 长轮询直到终态。 | 必须明确写出 LocalMind。只传本次消息文字，不包含历史、媒体、文件、tool output 或 `documentIds`。无需审批；只有 `completed` 算成功，总等待最多 10 分钟。 |
| `localmind.write` r1 | 把创建、更新、重命名、转换、导出、删除或其他会修改 LocalMind workspace 内容的本次文字任务显式委派出去。 | Approval -> 调用一次 `localmind.task.delegate` -> 进入同一条有界内部 `query_current_task` 路径。 | 远端与 read 使用同一 delegation 操作，但 SparkClaw write route 需要审批。endpoint/contract snapshot、task ID、return route 和不断更新的 state version 都保持冻结。 |
| `localmind.query` r1 | 读取一个精确指定或同 session 最近 LocalMind task 的当前状态或结果。 | 以 `wait_ms=0` 立即调用一次 `localmind.task.get`。 | 不轮询、不修改、不恢复，也不发现 task。引用缺失或有歧义时在 MCP 调用前澄清；无需审批。 |
| `localmind.cancel` r1 | 请求取消一个精确指定或同 session 最近的 LocalMind task。 | Approval -> 调用一次 `localmind.task.cancel`。 | 不先查询，也不在调用后轮询；原样返回 LocalMind 校验通过的取消请求状态。 |
| `schedule.manage` r5 | 通过对话或类型化 WebChat 任务栏操作创建、列出、修改或取消定时任务。 | Create/Read 为单阶段；Edit/Delete 执行 `reminders.list` -> 唯一 pending 目标与冻结版本 -> `reminders.update` 或 `reminders.cancel`。Runtime 直接执行列表和取消，类型化任务栏编辑的更新也直接执行；只有用文字描述的编辑需要一次模型步骤来算出新值。有多条 pending 任务都可能符合时，由 Owner 在[表单](workflow-execution.md#owner-表单)中选择一条，同一个 Run 继续执行；不能显示表单的来源改为文字提问。全部写入使用 `ScheduleRegistry` Compare-and-Swap。 | 任务栏 ID 只是 Hint，必须存在于最新 owner 范围列表。到期内容重新进入普通 Message Runtime，Timer 不选择能力也不直接发送；编辑保持原提醒端。 |
| `coding.agent_manage` r2 | 通过已配置的 Happy Team 与个人 bridge MCP 端点读取和管理编码 Agent 的任务与会话。 | 单个活动 Stage 只暴露已发现的 `mcp.external` 工具。读取请求可以调用任务/会话列表、详情、计划、机器和 transcript 工具；创建、启动、发消息、停止和取消走正常审批路径。 | MCP observation 是不可信数据，使用前必须摘要。个人 bridge 离线不会停用 Team 任务工具。计划批准/拒绝不进入聊天，只属于人工审批收件箱。 |

## 搜索路由验证

是否需要搜索与请求的时间范围分开判断。隐含变化的事实，以及需要权威公开证据的个人
决策，在冻结无工具普通问答流程之前进入搜索。稳定概念、创作、对 owner 提供文本或数据
的转换，以及明确拒绝搜索的请求仍走普通问答。私人订单、余额、账单和本地配置不属于
公开搜索。这不会给普通问答增加工具回退路径。

查询词不会因为话题词而被补上“最新／当前”。当下时间词可以用客户端日期作锚点；明确
日期（包括同年较早月份）、其他年份和历史／否定措辞保留 owner 的时间范围。冻结后的
查询原样传给 Info，模型不能再次改写。小数金额、RTX 4090、ISO 9001 这类型号或标准
编号、全角数字、表示距离的“最近”、动词后的“过去”以及电学意义的 current 都不算时间
范围。

`TestCanonicalizeWebSearchQueryKeepsRequestedTimeScope` 覆盖查询规范化。
`TestBrowserSearchWorkflowUsesCanonicalQueryInsteadOfModelRewrite` 检查持久化路由、
工具参数、测试 Info HTTP 请求和文件存储冷启动重读。需要真实 Fast 验收时，
通过正常环境变量提供模型配置，在 `services/gateway` 下运行：

```sh
SPARKCLAW_RUN_REAL_SEARCH_ACCEPTANCE=1 go test ./internal/agent \
  -run '^TestRealSearchRoutingAcceptance$' -count=1 -v -timeout=25m
```

真实测试使用隔离的文件存储，覆盖正例、反例、重复请求和未写入语义示例的改写句。
路由错误、路由模型不可用或查询词被改写都会导致失败。测试不调用真实 Info 搜索或业务
工具；路由验收不代表最终答案质量或部署状态。

## 文档编辑操作

| 格式 | 支持的 Edit Operation |
|---|---|
| Text | `replace_text` |
| DOCX | `replace_text`、`replace_paragraph`、`insert_paragraph`、`delete_paragraph`、`set_text_style` |
| XLSX | `replace_text`、`update_cell`、`insert_row`、`delete_row`、`update_row`、`append_row` |
| PPTX | `replace_text`、`add_slide`、`update_slide`、`update_deck`、`duplicate_slide`、`delete_slide` |
| PDF | `extract_pages`、`delete_pages`、`rotate_pages`、`split` |

PPTX 文本编辑会保留受支持的 paragraph、run、bullet 与 hyperlink 结构，并拒绝含 field 的目标。
整份更新是原子的，上限为 12 页、64 个形状与 32 KiB replacement text。新增页使用当前读取中的
layout 或 template-slide 引用及证据绑定位置；含 notes 的 clone 来源会被拒绝。所有 PPTX 编辑
共用 125,000 ms 端到端 deadline，超时会清理部分输出并返回
`document_operation_timeout`。共享 Pipeline 尚不能精确区分 `reread`/`preserve` 超时 stage。

## 未迁移能力

代码/命令辅助、图片检查、记忆和其他没有注册 Workflow 的领域会终止为 `unmatched`。旧的
通用循环已删除；恢复迁移前持久化的运行会以明确的“旧运行时已下线”消息终止。当前 Workflow
矩阵之外的已注册工具继续保留在 ToolHub 中等待后续迁移，但不能作为可用功能对外宣称。
