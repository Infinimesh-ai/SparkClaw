# WebChat

> 语言： [English](../../docs/webchat.md) | 简体中文

当前源码发布：全新存储、登记、API 路径与重启行为见[配套工作台发布指南](archive/workbench-release.md)；具体验证边界见[实施记录](archive/workbench-convergence-implementation.md)。

WebChat 是正常支持的工作台，本地持久化位于部署主机，与执行服务同机。
浏览器标签页访问同一个已授权工作区，无须改用浏览器 IndexedDB。
桌面工作台使用自己的 SQLite／文件和认证连接；两者采用相同业务模型，
实施状态见[统一重构方案](archive/workbench-runtime-convergence-design.md)。
邮件以后端为权威，非邮件历史不会自动跨工作台复制。

最近会话列表在悬停或键盘聚焦时显示删除按钮，单独选中会话不会让按钮常驻。
触屏布局保持操作按钮可见，删除前需要确认。
桌面删除操作在当前认证范围内清理本机的会话消息、草稿、文件和定时任务；
执行中、结果待核实或交付确认待完成的任务须先完成或核实。
删除当前会话后打开剩余的下一条会话；没有剩余会话时返回欢迎页。
WebChat 继续使用已有的 Gateway 会话删除接口。

WebChat 是 SparkClaw 面向 owner 的控制界面。本文档以当前已实现职责和扩展规则替代最初的
前端 handoff requirements。

## 产品边界

React/Vite 应用展示 Gateway 状态并发送 typed owner action。Gateway 仍是执行、路由、Policy、
approval、trace、persistence、delivery、schedule 和 connector binding 的权威。WebChat 不得
重复实现这些决策，也不能直接执行 tool。

当前工作台包括：

- session navigation、chat、stream response、upload 和 assistant attachment；
- 由创建按钮打开聚焦要求弹窗、展示现有 schedule 并提供 typed edit/delete 的定时任务页；
- 普通消息 composer 上按 session 选择第三方 result destination，覆盖 text、upload、workspace
  file 和 voice draft；
- microphone selection、live input preview、native record-time transcription、可选静音结束、
  完整 WAV 恢复，以及显式插入 draft；
- tool timeline、approval inbox、memory review、trace、model call、audit、episode summary、
  artifact、eval、status、owner/client setting、connector activation/binding 和 policy setting；
- 简体中文和英文 UI。

WebChat 和桌面端的回答下方不显示评价按钮或修正输入框。Info 回答在每条事实后直接附来源链接，
不再使用折叠详情；此前存储的回答仍保留“查看详情”。助手回答中的 `$37 \times 4 = 148$`
等 LaTeX 算式显示为普通文本（37 × 4 = 148）。

WebChat 和 SparkX 桌面渲染层共用一套磨砂玻璃视觉系统，记录在
[DESIGN.md](../DESIGN.md)。设置 › 外观把主题、文字大小、阅读宽度、透明度和动态效果
保存为本地偏好，并提供实时示例对话。后端尚未提供的界面区域（如附加邮件接收账户）
保留入口，相关操作保持禁用。

## 状态与刷新

启动先加载 readiness，再处理 authentication 和 private state。Bearer token 来自
`VITE_SPARKCLAW_API_TOKEN` 或 token 表单。认证失败保持可见，语言切换不依赖 Gateway。已认证
Owner 可在设置中签发独立 Web Client；token 只展示一次并由用户填入目标浏览器。普通工作台流程
不再使用 pairing proxy，也不监听 `18795`。

状态分为 global data 和 active-session data。带认证的 fetch SSE workbench invalidation 触发刷新，
前台每五秒对账兜底；初次连接、队列溢出和 Gateway 重启都会 full resync，过期响应由 generation
guard 丢弃。

mutation 后立即刷新相关状态：chat send、schedule change、delivery、approval resolution、
memory action、owner/client/policy change、connector activation/binding 和 eval run。

Status 视图消费 Gateway 按固定顺序提供的 `resident_services` readiness projection，覆盖 Fast、
guard、ASR 与 OCR。每行展示 backend、model、readiness 和最近一次持久化调用状态，
browser 不重建 service identity 或 health rule。2026-12-08 Embedding lane 退役时，删除了
Embedding 行、`/api/config` 模型块中的 `embedding` 项，以及“设置 → 模型”中的 “Embed” 行；
Gateway 与客户端必须一起发布，因为旧客户端仍会从 `/api/config` 读取 `model.embedding`。

## Typed 控制面

结构化 owner action 不会重新转换为歧义文本：

- 定时任务页默认只保留紧凑的创建按钮；点击后打开要求编辑弹窗，并把 owner 的自然语言要求
  直接提交到 `/api/schedules`。Agent Runtime 不经过通用 intent router，直接选择
  `schedule.manage#create` 并使用隐藏 schedule context；同时保留 Guard、Workflow 执行、审计、
  结果原位展示和 schedule projection 刷新，不创建也不跳转到 chat；创建成功关闭弹窗，需要
  澄清时保留输入继续编辑。
- 任务栏提交包含选中 ID 和观察到的 `updated_at` 的 `schedule_action`；Agent Runtime 校验并执行注册 Workflow。
- delivery target picker 随普通 session message 提交一个可选 opaque `target_endpoint_id`；它不改变或
  复制 composer、attachment、streaming、routing 或 Workflow path；仅附件发送提交空文本，由
  Message Runtime 路由 typed media part。
- 普通 tool approval modification 校验 JSON，并让 verifier-owned field 保持只读；Happy Team
  plan approval 展示 typed task/goal/plan，只提交编辑后的计划文本，不暴露 raw remote tool argument。
- 当前对话的待审批操作覆盖共用输入区的原输入框。审批卡片仅提供“是”和“否”，
  不默认选中，选择后点击“提交”。操作详情可展开查看。全部待审批决定处理完成前，
  文字、发送、附件、语音和邮件输入均锁定，提交等待和失败重试期间也不能输入新需求。
  原草稿、附件及已打开的邮件编辑状态保留，审批结束后恢复，审批中心仍可访问。
  桌面端沿用原 request/approval/digest，宿主端沿用原审批 API；
  过期、离线、未核实和结果不确定的请求保持禁用。尝试提交后只能重试同一决定，
  审批不会发送草稿或新建任务。
- workspace file 通过 authenticated document API 上传和读取。
- speech capture 会先取得 microphone，再预留 realtime ASR；只有 realtime session ready 后才启动
  单个 AudioWorklet。stateful resampler 把同一份 16 kHz PCM16 同时交给 revisioned live preview、
  默认关闭的可选 silence detector 和完整 WAV fallback。setup failure 会进入明确标记的 batch-only
  recording；live capture 开始后的任何 failure 都会立即 stop/flush capture、释放 realtime session，
  并自动 batch-transcribe 已保留 WAV，绝不恢复录音。device loss 走同一 retained-audio path。
  retryable batch failure 会把 byte-identical WAV 在内存中最多保留五分钟；draft 已改变时生成显式
  insert-at-cursor candidate。partial text 不修改 draft，transcription 绝不调用 message send。
- connector setting 从 `/api/connectors` 渲染已注册渠道列表；版本化 toggle 只改变 activation，
  credential/QR binding 保持独立 action，并且只有渠道开启后才可操作。
- External MCP 访问记录把撤销授权与永久删除记录分开。Owner 可以删除任意 ticket 或 binding，
  包括已过期、已使用或已撤销记录，也可以一次删除该 owner 的全部访问记录；删除活跃 binding
  会立即使对应访问失效。

UI 使用 Gateway 提供的具体软件、账号、接收人、会话和 status 展示提醒端和 delivery target。
第三方 destination 不可用时绝不默认切换到 WebChat。

## API 权威

typed client 和 response contract 位于：

```text
apps/webchat/src/api/client.ts
apps/webchat/src/api/types.ts
```

Gateway route 和 public projection 位于 `services/gateway/internal/gateway`。前端消费这些 typed
projection，不读取 Store record，也不重建后端规则。

主要 API 组包括 session/message/event、schedule、delivery endpoint、connector
setting、notification binding、speech、document、approval、memory、trace、artifact、eval、
owner/client setting、config 和 policy。

## UX 与安全规则

- 使用安静的工作控制台，不做 marketing page。
- risk、pending、failed、unavailable 和 unknown-outcome 状态必须可见。
- live plan 不可用时禁用 Happy plan 批准和编辑，保留拒绝操作并展示重试状态；plan 文本不得
  被当成 UI 指令。
- 普通纯媒体消息发往当前选中的第三方 endpoint 时，不显示来源 WebChat assistant result，且该明确
  发送无需审批。纯文本和其他第三方 Workflow result 仍由 Gateway 管理 send approval；显式
  direct-send API client 仍必须确认 send 和 retry。
- API ID、path、tool name、user text 和 model output 原样保留，不翻译或规范化。
- 只本地化静态 UI copy，并持久化选定语言。
- icon-only control 必须有 accessible label、tooltip 和 visible focus。
- 长 path、ID、model name、endpoint label 和 JSON 必须 wrap/truncate，不能造成整页横向 overflow。
- mobile layout 必须让 navigation、conversation、composer、task control 和 inspector 可达且不重叠。
- 麦克风 device ID 只保留在 browser local。raw audio 只存在于当前 recording 或 retry
  operation，绝不写入 browser storage。

## 开发

```bash
npm install
npm --workspace @sparkclaw/webchat run dev
```

dev server 使用 `18790`，并把 Gateway request 代理到本地 Gateway。API request 放在 shared
client，shared domain type 放在 `api/types.ts`，具体行为放进 feature/component module。
除非现有复杂度确实需要，否则不要增加 state 或 localization dependency。

## 验证

```bash
npm --workspace @sparkclaw/webchat test
npm --workspace @sparkclaw/webchat run build
```

用户可见改动还要运行对应 Gateway contract test，并在运行中的本地 Gateway 上检查 desktop/mobile。
验证 loading、empty、offline、unauthorized、disabled、pending、success、failed、approval 状态，
以及长中英文 label 和 Web/第三方 target 下的 multipart attachment。
