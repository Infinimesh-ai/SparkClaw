# 网络原生邮件架构（v4）

> 语言：简体中文 | [English](../../../docs/designs/email-network-native-architecture.md)
>
> **2026-11-20** — §2.1 展示平面的工作台 helper、8 KiB 对象及适配器已退役。桌面邮件改用连接层业务方法与对象。采集设计与服务商测量属于独立的后端邮件服务。[连接协议](../link-contract.md)。

当前源码局限与后续修改边界先看[邮件诊断与修改基线](../archive/email-diagnostics-and-change-control.md)。
下文带日期的部署观察继续作为历史证据保留。

- 状态：**设计提案；N1–N3 及 N4 中 SparkClaw/ISCP 部分已于 2026-10-22 部署；实机门禁部分未完成（第 9.2 节）**
- 日期：2026-10-22
- 基线：SparkClaw `456b9fb3`，App-CLI `a91396e`（release 31），ISCP `2a252fe`
- 方向上取代以下文档（保留其全部已接受不变量）：
  [邮件全链路优化](email-pipeline-optimization-design.md)、
  [时间线增量同步](email-timeline-incremental-sync-design.md)、
  [通知唤醒](email-notification-wakeup-design.md)、
  [跨轮复用](email-cross-round-reuse.md)，以及
  [App-CLI 扩展设计](../archive/app-cli-email-extraction-design.md) 中的邮件部分。

本文围绕一个事实重组邮件系统：**已登录的网页客户端本身已经通过自己的网络接口
完成 SparkClaw 需要的每个操作，并且邮件变化时已经通知页面。** SparkClaw 应监听
这些通知，把网页客户端自己的请求作为模板复用，用网页客户端自己的响应证明每个
结果，并在页面外只保留一个常驻的小型控制面。不再给能推送的页面套一层轮询循环，
不再通过界面驱动网络请求，不再为每条控制消息付出进程与 fsync 成本。

## 1. 范围与约束

- **只用浏览器会话。** 2026-10-22 负责人否决了标准协议连接器（用授权码或应用
  专用密码的 IMAP/SMTP、Gmail API、Microsoft Graph）及任何 OAuth 注册：它们带来
  请求限额与凭据处理。邮件继续在专用已登录浏览器配置中完成，与
  [浏览器邮件设计](browser-email-workflow-design.md) 和 [外部集成](../integrations.md)
  一致。不导出 cookie，不保存凭据。
- **从浏览器自身请求出发。** 每个监听都建立在网页客户端已收到的通知上；每个
  获取或变更脚本都建立在网页客户端自己发出的请求上。DOM 交互只允许作为尚未
  学习到的原生请求的显式*触发器*，绝不作为证据来源。
- **不变量保持**（第 6 节）：结果未知的发送绝不重发；每次调用核对确切账号；
  Gateway Store 仍是业务状态唯一持久化所有者；离开页面的证据有界且不含隐私；
  原有界面与入口保留；未合格的覆盖范围保持可见。

## 2. 现有架构（实际实现）

### 2.1 拓扑更正

邮件获取**不在** Mac 上运行。系统分为两个平面：

| 平面 | 位置 | 路径 |
|---|---|---|
| 获取平面 | work2（Linux），全部本地 | Gateway（容器）→ Controller unix socket → `tools/browser-controller` → App-CLI `MailboxClient` → `ProductClient` → `python -m app_cli --machine` → `node client.mjs` → `executor.sock` → 邮件 handler → HostPort HTTP 回到 Controller → Playwright CLI → Browser Bridge → Chromium 页面 → 受管油猴 Reader → 服务商接口 |
| 展示平面 | Mac SparkX ↔ work2，经 ISCP | Electron → Go helper → Relay（TEST1）→ work2 `iscpworkbench` → Gateway HTTP handler；镜像走 `mail.sync`；原件／附件作为 8 KiB ISCP 对象传输 |

ISCP 从不承载服务商流量。Mac 桌面端 `BrowserHostAgent` 不在任何邮件路径上。

### 2.2 页面已经做好的部分

收信已基于网络：Reader 接管 `fetch`/XHR，保留网页客户端自己的列表请求作为模板
并在页面内重放；原件来自原生接口（QQ `/read/readmail?func=5`、Gmail
`view=att…disp=comp`、Outlook `service.svc/s/DownloadMessage` 并使用页面自身的
请求头令牌）。推送通道已被监听：QQ `wss://wx.mail.qq.com/socket`、Gmail
`punctual/multi-watch/channel`、Outlook worker `subscribeToRowNotifications`。

### 2.3 实测表现

| 测量（来源） | QQ | Gmail | Outlook |
|---|---:|---:|---:|
| 热页面空轮／1 封新信／N 封新信，秒（[跨轮复用](email-cross-round-reuse.md)） | 1.93 / 2.71 / 10.29 | 2.16 / 4.65 / 15.13 | 6.10 / 13.59 / 22.65 |
| 监听常驻时的时间范围查询，秒（[通知唤醒](email-notification-wakeup-design.md)） | 4.36 | 9.24 | 17.22 |
| 服务商收信 → 发现 → 提交，秒（2026-10-15 经验记录） | 9.34 → 11.43 | — | 23.88 → 31.51 |
| 登录检查，秒（2026-10-21，release 31） | 15.10 | 7.88 | 11.24 |

QQ 单封轮次中，页面准备 2.94 秒、发现 0.76 秒、取原件 0.86 秒、写盘不到 10 毫秒——
瓶颈不在持久化，而在编排。

### 2.4 事故画像

2026-09 至 2026-10-21 共记录 73 个邮件问题：围栏／未知结果 18、DOM／页面契约 15、
发行配对 12、ISCP 传输 11、延迟 8、身份 7。反复出现的模式：通用错误码掩盖原因
（4 次）、Reader 部署漂移（5 次）、已关闭页面留下清理围栏（4 次）、把"完成"当作
下一步的证明、Outlook 账号 ID 不等于投递地址。

## 3. 诊断：六个结构性原因

**D1 —— 给能推送的页面套了轮询循环。** 服务商已经告诉页面到达了什么（QQ 通知带
新邮件 `mid`；Outlook `RowAdded` 带 `ItemId` 与 `DateTimeReceived`），但观察器把它
压缩成一个空的 `mailbox_changed` 提示（`App-CLI …/runtime/mail-notification-rules.mjs:7-15`）。
提示随后要等待 Controller 每 5 秒一次的 `tick()` 与一次进程派生
（`tools/browser-controller/src/mail-observer-feed.mjs`）、Gateway 作业认领、收信准入、
2 秒增量间隔和完整区间发现，之后才取原件。Outlook 实测从 Gateway 收到通知到发现
耗时 20.6 秒。

**D2 —— 通过界面驱动网络请求。** Outlook 每一轮区间发现都在 `#topSearchInput`
里输入查询并按回车，只为得到一个可改写的搜索请求（`network-reader.mjs:107-120`）。
Gmail 没有模板时退回到 hash 导航。发送、标记已读、登录探测与账号身份都依赖 DOM
选择器和中英文文案正则（`managed-send-dom.mjs`、`qqmail-mark-read.mjs`、
`*-login-probe.mjs`），这是 `email_page_contract_changed` 与未知结果的主要来源。

**D3 —— 控制面按消息派生进程。** 每条控制消息派生一次 Python：重新校验 82 个
发行文件（约 1 MB 哈希）、重建 Registry 与校验器，再派生 Node 连接 `executor.sock`
（`product-client.mjs:43`、`runtime_transport.py:18`）。`ProductClient.wait` 每 250 毫秒
重复一次，10 秒的读取约派生 85 次进程。每个账本事务另有约 3 次 fsync。

**D4 —— 粗粒度串行化。** Gateway 的服务商锁跨用户覆盖准入、收集、标记已读与发送，
`collect_page` 预算可长达 1 800 秒；同一用户同一服务商的全部操作共用一个 executor
FIFO 通道。

**D5 —— 变更缺少证明。** Gmail 发送只靠约 3 秒内的提示文字匹配；QQ 与单收件人
Outlook 靠已发送列表新首行；Gmail 与 Outlook 标记已读始终返回 `unknown`；回复目标
未在原生编辑器中得到证明。每个缺口都变成 `unknown`、围栏与人工处理。

**D6 —— 展示平面传输成本。** ISCP 对象以 8 KiB 分块严格逐个 RPC 传输（10 MiB 邮件
1 280 次往返，103.7 秒）；每个信封三次重写加密 Relay 日志；work2 每次邮件变更都在
同一互斥锁下列举并 stat 整个回执目录（约 7.1 万文件）；Relay 每 25 毫秒只投递一条
消息，且空闲时每次都开启认领事务。

## 4. 目标架构

### 4.1 原则

1. **页面是网络契约的所有者。** 页面内一个服务商模块统一负责监听、模板、目标
   提取与原生调用；Node 代码不再重构服务商请求。
2. **每个操作 = 原生请求模板 + 原生响应证明。** 模板学习自网页客户端自己发出的
   请求，按形状校验，在页面内用页面自身凭据重放。结果由服务商响应（状态、服务商
   返回码、返回的标识）证明，而不是界面文字。
3. **推送优先，扫描兜底。** 通知携带确切目标并立即抓取；区间扫描仍是完整性保证，
   以兜底节奏运行。
4. **常驻控制面。** 用长生命周期会话取代按消息派生的进程；等待廉价；只在恢复
   需要的地方付出持久化成本。
5. **单一持久化所有者。** Gateway Store、批次日志与 App-CLI 账本职责不变；页面内
   不引入新的持久状态。

### 4.2 组件视图

```
服务商推送通道 ──► 页面监听 ──► 目标提取 ───────────────┐
网页客户端自己的列表／同步响应 ─► 被动记录 ─────────────┤
                                                       ▼
                     页面代理（Reader + 观察器，按服务商一个模块）
                     ├─ 模板注册：learned → qualified → stale
                     ├─ 原件获取队列（服务商节流）
                     └─ 原生变更调用 + 响应证明
                                                       │ 有界事件／结果
executor watch 任务 ──► Controller feed（事件驱动）──► Gateway 观察器
Gateway 推送目标集合 ──► 确切目标抓取轮次 ──► CommitEmailSync
区间扫描（兜底节奏）──────────────────────► CommitEmailSync
```

### 4.3 页面代理

- **监听。** 每个服务商的推送通道（接口不变），加上已在解析网页客户端自身列表／
  同步响应的被动记录器。
- **目标提取。** 每个通知最多产生 16 个*确切目标*：

  | 服务商 | 来源 | 目标字段 |
  |---|---|---|
  | QQ | 通知信封 `type:'0'`、字段 `e`（`mid` 仅用于去重） | `provider_message_id=e`，即列表 `emailid`；选择即邮件本身；文件夹在已知时取自下一条列表行 |
  | Outlook | 带 `Item.ItemId` 与 `DateTimeReceived` 的 `RowAdded`/`RowModified`，或会话 `ItemIds` | 经已记录行解析得到的 `provider_message_id`（ImmutableId 形式）、`received_at` |
  | Gmail | topic 失效通知不含内容；取页面随后自身 `bv`/同步响应中比上次发出的行更新的行 | `provider_message_id`、`provider_native_id`、会话 |

  目标只是*候选*：必须满足与重试目标相同的 `validateMailTarget` 规则，原件头部
  也必须通过现有校验才被接受。页面绝不把主题、地址或正文文字发给宿主。
- **模板注册。** 对每类原生请求（列表、区间搜索、原件、标记已读、发送、身份），
  代理保存网页客户端最近一次发出的请求，按形状指纹（方法、路径、请求头名称、请求
  体键结构）索引。状态：`learned`（见过一次）、`qualified`（合格运行证明了响应契约）、
  `stale`（401/403/形状不符）。模板失效只触发一次界面重新布置以重新学习，绝不盲目重试。
- **原件获取队列。** 每个页面同时只有一个原件在取；QQ 保留 1 秒节流（`-20003`
  反滥用）。推送目标与扫描目标共用队列。

### 4.4 收信事件路径

1. 观察器发出带 `targets` 的 `mailbox_changed`。
2. executor watch 在任务事件中转发目标（有界，按文档去重）。
3. 控制面常驻（N1）后，Controller feed 读取 watch 事件的节奏由 5 秒改为 1 秒，
   并立即发布。
4. **先合格（已实现）。** Gateway 接受可选的 `targets` 字段，在内存中按邮箱保存候选
   （上限 64，15 分钟过期），每次提交轮次后记录每个候选是否命中轮次成员——按邮件 ID、
   条目 ID 或收信时间——以及延迟。日志绝不包含标识；轮次抓取内容不变。原因是标识
   尚未证明一致：Outlook 通知携带可变的 `ItemId`，而合格抓取以 `ImmutableId` 为键；
   Gmail 失效通知不带任何标识。
5. **门禁之后（已实现，默认关闭；见 9.7 节）。** 某邮箱的候选连续三封自然来信命中
   列表行后，Gateway 在自身持久化的门禁中把候选保存为有界、绑定代次的待抓取集合，
   下一次增量作为确切重试目标传入，即使时间范围发现漏掉也能抓取。Gmail 垃圾邮件仍按
   与发现相同的文件夹策略排除。
6. 区间扫描不变，仍对覆盖范围负责。某服务商推送路径合格后，其周期节奏可使用已有的
   五分钟静默档。通知与新计划现在会立即唤醒空闲的邮件 worker，不再等待一秒空闲休眠。

完全驻留在页面内的抓取流（由 watch 直接产出字节、无需 Gateway 轮次即可提交）是
下一步（N5）。它需要三个存储后端都新增 Store 提交命令，并会重新打开耗费 18 次事故
才稳定下来的围栏语义，因此推迟到 N1–N4 完成测量之后。

### 4.5 原生变更路径

- **学习窗口。** 在 DOM 触发的变更（标记已读点击、发送点击）之前，代理布置一个
  有界窗口，记录窗口内网页客户端自己发出的同源请求：方法、路径、状态、服务商结果码
  以及请求体*键形状*，证据绝不包含值。
- **网络确认结果。** 一旦识别出服务商的变更请求，其响应就成为结果证明：服务商
  自己的发送响应成功并返回邮件标识即为 `sent`，在接受前失败即为 `not_sent`。在此
  之前，提示文字与已发送行证明保留为辅助证据。
- **模板重放。** 合格运行证明请求契约后，用在页面内重放已学习请求（替换目标）
  取代点击；先做标记已读（风险低、幂等）。发送重放只在标记已读重放稳定后按服务商
  逐个提升，响应不明确时绝不重试。
- **回复。** 回复目标是已存储的原邮件服务商标识；用原生回复请求（或直接打开原生
  回复路由）取代在界面中选择目标。

### 4.6 来自网络的身份

账号身份取自网页客户端自身的引导／启动响应（Outlook `startupdata.ashx` 的
`SessionSettings.UserEmailAddress`，已作为兜底使用），DOM 文案只作为合格的兜底。
QQ 与 Gmail 的网络来源通过学习窗口识别，合格后提升。

### 4.7 常驻控制面

- **会话池。** `python -m app_cli --machine --session` 每行读一个 JSON 请求、每个
  请求回一行，每个进程只校验一次发行并构建一次 Registry。`ProductClient` 维持一个
  小型会话进程池（每个进程同时只处理一个请求，因此 Registry 无需线程安全），会话
  失败时退回一次性入口。
- **直连 executor。** Python runtime adapter 可配置 executor socket 路径，直接交换
  现有的 EOF 分隔消息，去掉 Node client 派生。线上消息、授权解析与校验不变。
- **廉价等待。** 会话常驻后，状态轮询只是一次 socket 往返；`wait` 自适应轮询
  （50 毫秒逐步增至 250 毫秒）。
- 公共执行入口、授权模型与 lifecycle 3.0 线上协议不变；改变的是进程生命周期，
  不是协议。

### 4.8 并发

通道按用户、服务商与页面类别划分：共享收信页面（watch、发现、抓取）与变更页面
（发送、标记已读）不再互相排队。Gateway 服务商锁收窄为单个页面操作的准入，而不是
整个收集预算。

### 4.9 展示平面（ISCP）

- **对象流水线。** 服务端已公布信用窗口；桌面客户端按公布窗口并发发送／接收，
  服务端窗口由 2 增至 8。旧客户端继续顺序工作。
- **回执容量计数。** work2 在内存中维护回执数量与字节数，启动时重建、由现有每小时
  调度对账，不再在每次变更时扫描目录。
- **Relay 投递排空（ISCP）。** 成功投递后在同一 tick 内（有界）继续排空待投递
  消息，准入时唤醒接收连接的投递循环，空闲 tick 延长。无线上协议变更。
- **授权复用（需决策）。** 每个桌面 RPC 做两次全新 issuer 检查（单独测量约 1.1 秒
  一次）。类似现有流授权快照的有界复用会改变 ISCP–SparkClaw 契约，另行提案，此处
  不实施。

## 5. 服务商矩阵

| 操作 | QQ 邮箱 | Gmail | Outlook |
|---|---|---|---|
| 变化监听 | WebSocket 通知 → **确切 `e`（emailid）目标** | multi-watch 失效 → **自身同步响应中的行** | `subscribeToRowNotifications` → **确切 ItemId 目标** |
| 发现 | `/list/search` 重放（保留） | `bv` 重放（保留） | 界面输入搜索 → **重放已学习的搜索请求**，界面只用于重新学习 |
| 原件 | `/read/readmail func=5`（保留，1 秒节流） | `view=att`（保留） | `DownloadMessage` + 页面请求头令牌（保留） |
| 标记已读 | DOM 行点击 + 搜索确认 → **已学习的原生请求** | `unknown` → **已学习的原生请求** | `unknown` → **已学习的原生请求** |
| 发送证明 | 已发送首行 → **原生发送响应** | 提示文字正则 → **原生发送响应** | 已发送行／提示 → **原生发送响应** |
| 身份 | DOM 页头文字 → **合格后改用网络来源** | DOM 账号按钮 → **合格后改用网络来源** | 启动响应（保留）+ DOM 兜底 |

加粗项为变化，每项都需要第 8 节的证据门禁。

## 6. 安全不变量（不变）

1. 结果不明确的发送绝不重发；对账只依据证据。模板重放继承此规则。
2. 每次页面调用都重新核对确切账号，不一致即阻断。
3. 推送目标只是确切抓取的提示；只有已提交的抓取改变邮箱，只有扫描推进 `PollThrough`。
4. 页面只暴露有界的标识、哈希、大小、状态码与键形状；绝不暴露主题、正文、地址、
   请求头或令牌。
5. App-CLI lifecycle 3.0（epoch、派发释放、ACK、用户处理）与 Gateway 日志／提交
   语义不变。
6. 原有界面、菜单与入口保留；不增加常驻技术状态显示。

## 7. 否决的方案

| 方案 | 原因 |
|---|---|
| IMAP/SMTP、Gmail API、Graph、任何 OAuth | 负责人 2026-10-22 决定：限额与凭据；超出浏览器会话边界 |
| 通过界面导出／下载原件 | 更慢更脆弱；原生原件接口已可用 |
| Playwright/CDP `response` 监听 | 2026-09 已复现 Gmail/Outlook 页面丢失；页面内监听稳定 |
| 先重写提交模型（页面驻留流） | 风险最高；放到 N5，以测量结果为前提 |

## 8. 门禁与测量

| 门禁 | 证据 |
|---|---|
| 推送目标（每个服务商） | 三次自然到达中推送目标先于扫描提交；目标 ID 等于扫描行 ID；无重复抓取 |
| 已学习搜索（Outlook） | 连续十个热轮次无界面输入；强制 401 后恰好重新学习一次 |
| 原生标记已读（每个服务商） | 记录学习窗口形状；重放经独立列表读取确认；不明确时不重复 |
| 网络发送证明（每个服务商） | 负责人批准的真实发送；服务商响应标识与送达原件一致 |
| 控制面 | 稳态下每条控制消息不再派生 Python/Node；现有生命周期测试通过 |

N1–N4 后的目标：通知 → 提交 p95 QQ、Gmail ≤ 5 秒，Outlook ≤ 8 秒；热页面空扫描
QQ、Gmail ≤ 1 秒，Outlook ≤ 2 秒；work2 上控制消息 ≤ 20 毫秒；10 MiB 对象传输 ≤ 30 秒。

## 9. 阶段

| 阶段 | 范围 | 项目 | 状态 |
|---|---|---|---|
| N1 | 常驻控制面：会话池、直连 executor socket、自适应等待；Controller watch 事件节奏 1 秒 | App-CLI、SparkClaw | 已在本地实现 |
| N2 | 推送目标：观察器提取、watch 转发、feed 字段与 Gateway 命中测量；门禁后作为确切重试目标 | App-CLI、SparkClaw | 测量已部署；带门禁的抓取使用已在本地实现，默认关闭（9.7） |
| N3 | Outlook 已学习搜索重放；学习窗口记录器（只作证据） | App-CLI | 已在本地实现 |
| N4 | 展示平面：对象流水线、回执计数；Relay 排空（ISCP） | SparkClaw、ISCP | 已在本地实现 |
| N5 | 页面驻留抓取流与专用 Store 提交 | App-CLI、SparkClaw | 待 N1–N4 测量后再定 |
| N6 | 按服务商的原生标记已读／发送重放与网络身份 | App-CLI、SparkClaw | 实机合格后 |

任何阶段被宣布验收前，都需要在 work2 上实机合格（自然到达、负责人批准的测试发送）；
自动化测试不能证明服务商行为。

### 9.1 实施记录（2026-10-22）

| 改动 | 提交 | 本地证据 |
|---|---|---|
| 常驻会话、直连 socket、自适应等待 | App-CLI `f391ccc` | 20 次状态读取：一次性 2 056 毫秒，常驻 40 毫秒；Python 90 |
| Outlook 已学习搜索重放 | App-CLI `26a0a44` | 40 个区间用例与 4 个 Reader 回退用例 |
| 通知候选目标 | App-CLI `22754ce`；SparkClaw `5fb241be`、`fe89ca9a` | 真实 executor/Registry watch 用例、严格解码契约用例 |
| 学习窗口记录器 | App-CLI `dee39a1` | 只记录形状、脱敏与上限用例 |
| 发行 `.32`、worker r15 | App-CLI `c718108`；SparkClaw `fe89ca9a`、`57e7ad6f` | runtime 477（启用恢复用例）；Controller 291 通过 / 126 跳过；受影响 Go 包与 vet 在 Linux 通过 |
| 回执容量缓存 | SparkClaw `7dc9b003` | 保存／覆盖／退役后缓存与全新扫描一致 |
| 对象流水线、窗口 8 | SparkClaw `9595f139` | Desktop 510；续传与已完成传输回归 |
| Relay 排空与唤醒 | ISCP `f603722` | 关闭空闲 tick 时 24 条连续准入 217 毫秒送达；批次为 1 时失败 |

负责人于 2026-10-22 批准上线及真实测试发信，见 9.2。

### 9.2 部署与实机门禁（2026-10-22）

已部署：TEST1 Relay 为 ISCP `f603722`（仅替换程序，停机 1.5 秒；40 秒内 12 个设备投递
317 条消息）；work2 为源码 `dceb0308`，配 App-CLI `.32`、Tampermonkey 5.5.0.15（r15）与
Bridge 1.0.29（03:51 UTC；41 张表、2 132 个工作区文件、75 815 个回执保全；92 条历史
unknown 执行记录不变）；Mac SparkX 由 `8701f4e7` 构建，该提交重新生成了 `.32` 遗留过期的
桌面托管阅读脚本 preload（6 个 profile、97 张表、22 条消息保全）。work2 上 Tampermonkey
原生导入两次超时，原因是 Chromium 托管策略在 worker 重试预算之后才可读；第三次启动导入成功。

work2 共真实发信 9 封（三轮，每个服务商各发、收三次），全部 `sent`，无结果不明、无重发。

| 门禁 | 结果 |
|---|---|
| 推送目标 | **未通过。** 候选已到达 Gateway，但无一命中：QQ 通知 `mid` 与列表 `provider_message_id` 属于不同标识空间；Outlook `ItemId` 候选未命中；Gmail 无候选。抓取使用继续阻断。随后实测信封显示 QQ 自身的 `e` 字段等于列表 `emailid`（SHA-256 一致）；App-CLI `a849d2d`（未发行）改为发出 `e`，并把 Outlook 搜索行的 ItemId 作为原生定位符返回，发行后可重新测量。 |
| 学习搜索（Outlook） | **部分满足。** 连续 13 轮（04:22–04:35 UTC）搜索框不变，即均未在 UI 输入；强制 401 后重学未验证。 |
| 原生标记已读 | **仅形状。** QQ 记录到 `/read/readmail` 等请求；Gmail、Outlook 尚未发出。重放属 N6。 |
| 网络发信证明 | **仅形状。** QQ 记录到 `POST /send/sendmail`，Gmail 为 `/sync/u/:id/i/s`；Outlook 发信未留下同源页面请求。标识比对属 N6。 |
| 控制面 | **部分满足。** 常驻 `--machine --session` 与直连 executor socket 已生效，控制消息不再逐条新起 Python/Node；但每条 Playwright 页面命令仍新起 `playwright-cli.js`（约 24 次/分钟）。单条消息耗时无法单独测出。 |

对照目标：通知→提交 QQ 为 5.1–8.0 秒，Gmail 为 2.4–11.3 秒（发信占用浏览器时为 85 秒）；
Outlook 未能提交，因其原件解析停在 `modules` 阶段（网页客户端分包编号已变化，非 `.32`
引起），Outlook 来信只停留在已发现、无原件。Outlook 每轮 13–15 秒，每次发信 60–100 秒；
发信会阻塞所有服务商的收信（4.8 节尚未生效）。10 MiB 对象传输未测。

### 9.3 本地学习窗口与 QQ 重放原型（2026-10-22）

App-CLI `claude/mail-native-send` 分支的 `874d1ff` 接续了中断工作。
学习窗口现覆盖有界 XHR/fetch 响应形状、Outlook Worker/MessagePort 回包；
Outlook 发送页也会在导航前安装早期钩子。请求与回包必须属于同一当前学习窗口。

QQ 原型通过 `APP_CLI_MAIL_NATIVE_SEND=qq_mail` 显式开启，仅支持同账号、单收件人、
纯文本新建邮件。独立确认的 DOM 发信可学习一份页面内存模板；过期或账号变化即清除。
旧邮件字段和草稿标识会清空，拒绝不支持的字段与模式；单次派发仍经过既有授权释放和持久 journal。
真实响应标识与独立原生已发送读取尚未合格，故所有重放结果保持 `unknown`，包括 HTTP 200 / `ret=0`。
丢失回包、重启和对账均不重发。原型要求复用仍打开的变更页面，本次未新增页面常驻；冷页面沿用 DOM 流程。

macOS 本地验证：Node 26.2.0 runtime 在文件串行运行且启用恢复用例时 **508/508**、零跳过；
Python 3.11 **90/90**；生成 userscript/binding 与公开树检查通过。基线与候选并行运行均出现两个
短时限 executor 失败，候选完整串行运行通过；规范 `TMPDIR=/private/tmp` 避免基线已有的符号链接路径失败。
新增测试全部使用合成服务商传输，没有真实发信、推送、发行、合入 main、Mac/work2 升级或 UI 修改。
独立的发信/收信通道提交仍待未来配对发行整合与验收。负责人先前要求“部署和真实发信前问我”继续有效；
这些结果不代表 N6 完成，也不代表已获得实机提速。


### 9.4 发信阻塞收信：根因与修复（2026-10-22）

work2 04:00–04:50 UTC 的 executor 账本记录了实际阻塞：04:02:05.8 开始的一次
QQ 发信持续 77 秒，同秒创建的 Gmail、Outlook `collect_page` 分别在 78.8 秒和
78.6 秒后完成，平时热页面轮询分别只需 1.5–3 秒和 10–13 秒。每次发信和 QQ
标记已读（33–38 秒）都有类似现象；发信后的首轮收信因 Reader 页已冷却，耗时 13–29 秒。

不同供应商使用独立 executor 通道，但浏览器整体预留仍将它们串行化，同一供应商的
executor 工作也共用通道。阻塞来自四层：

| 层 | 修复前的位置 | 影响 |
|---|---|---|
| Binding | App-CLI `applications/mail/build-bindings.mjs` | send/mark-read 在 `send`/`mark_read` family 中声明 `activity: 'exclusive'` |
| Browser Controller | `host-driver.mjs` → `controller.mjs` | 独占整个浏览器配置，其他供应商预留等待整个发信过程，`drainIdle()` 关闭所有停驻 Reader 页 |
| Executor | App-CLI `executor.mjs` | `owner + spec.resource` 通道中，send 的 resource 原为供应商，因此同供应商收信排在其后 |
| Gateway | `SendForOwner`、`MarkReadForOwner`、`provider_lock.go` | 操作全程持有同一供应商锁 |

配对 mutation-lane 改动将 send/mark-read 的 `resource` 和 `host.family` 设为
`<provider>.mutation`，并在 binding schema 增加 `mutation` activity。Controller
通过 `reservationPolicy()` 读取 binding：mutation 只预留该供应商的变更通道，
不排空 Reader 页，同时仍让登录、连接验证和通用浏览器访问等待。Gateway 也拆分
inbound/mutation 锁。同一供应商的变更仍跨 owner 串行，取消的等待者不进入浏览器。
任务页位于 Bridge 的非焦点任务窗口，未授权交接时禁止 `Page.bringToFront`，
发信页与 Reader 页不争夺焦点。

单次发信耗时 60–100 秒的主要原因是新建进程。一次 compose 在夹具中执行 23–27
个页面调用；`host-page.mjs` 每次调用单独启动 `playwright-cli.js`，每条命令先
`tab-list` 核对拓扑，click/fill/press 后再 eval `location.href`，总计约 70–85
次进程启动。work2 单次 CLI 冷启动约 0.42 秒；证明等待较短（Gmail 最多 12 × 250 ms，
QQ 列表最多 10 秒）。将受控变更步骤批量执行是另一个改进方向，通道修复使其开销
只影响发信，不再阻塞收信。本节的本地集成不等于部署或实机并发验收。
该改进与发信前登录检查复用已在分支实现，见[邮件发信耗时](email-send-latency.md)；尚未部署。

### 9.5 QQ 重放验收与 work2 33 版部署（2026-10-22）

负责人明确授权提交推送、部署 work2 及新的简短真实测试信，同时禁止重发历史 unknown 邮件。
App-CLI main `8a35bef` 已推送并冻结为 `0.3.0-sparkclaw.33`，配对 SparkClaw `28f87ea5`、
Tampermonkey `5.5.0.16` 和未变的 Bridge `1.0.29`。本轮不升级 Mac 安装或 ISCP，9.4 的独立
mutation 通道已经整合。

QQ 原型仅学习已验证的 `func=1` 发信，`func=2` 自动存稿不能形成模板。同源成功响应必须包含
`head.ret=0` 与 `body.messageid`。DOM 确认后，还须通过独立 `POST /list/maillist` 把该标识
关联到唯一的已发送行，要求 `dirid=3`、主题、发件人及唯一收件人精确一致。正常回执使用该行的
`emailid`，私有日志保留两种标识和证据。重放前另取已发送基线，拒绝既有或有歧义的标识。
仅 HTTP 成功不足以确认发信。模板只使用一次、仅留在同一页面内存中、最多 120 秒，清除旧正文、
收件人和草稿 ID；unknown 不回退、不再次派发。

work2 显式开启后，合格的 QQ 发送页面可以短时保留。它使用独立 mutation 页面池，复用时校验
原文档和账号，停放时清除本轮秘密和诊断。Controller 在重新装载秘密前更新租约登记、取消信号
和期限，防止上次租约已取消的信号污染下一次发送。收信页面保留独立通道。默认部署仍关闭原生发信。

发行验证：App-CLI runtime **533/533**、Python **90/90**、生成资产、公开树及 wheel/runtime/source
精确闭包均通过；Controller **294 通过、126 跳过**；Linux Go **75 个包**测试、build/vet 和
WebChat 构建通过。实际提供的 WebChat 五个文件与原部署逐字节相同，未修改 UI 源码。

work2 于 **07:25:09 UTC** 通过最终发行、服务健康和保全门禁；41 张业务表、2,446 个原工作区文件、
76,892 个原回执文件及 92 条历史 unknown 全部保留。最初两次托管 Reader 导入超时；临时环回诊断
观察到新版 worker 的 managed storage 先返回空，重试 8 次后成功导入。这支持启动时序竞态，但前两次
没有 worker 控制台证据，其确切原因尚未证实。随后正常启动通过全部已安装/原生门禁，临时启动覆盖和
调试端口已移除。恢复期间暂停准入，未还原数据库、账本或浏览器资料。

首封新的 .33 DOM 测试已确认 `sent`，API 耗时 **83.393 秒**，发送适配器内部 **63.686 秒**。
但模板以 `response_identifier` 拒绝，第二封未尝试。实载 QQ bundle 的发送 XHR 默认
`responseType=json`，而 .33 观察钩子对此类型传入空字符串；因此本次实机重放验收未通过。
历史 unknown 保持 92 条，无新增。诊断采集器也有独立问题：Playwright 请求客户端试图读取
浏览器级 cookies，被正式 Bridge 拒绝；零条采集记录不能证明没有网络发信。
临时客户端已撤销（验证 HTTP 401），凭据文件已删除。

### 9.6 JSON XHR 响应修复与 34 版（2026-10-22）

App-CLI `e147d45` 冻结为新的 `.34`，配对 SparkClaw `1def2c5d` 和 Tampermonkey `5.5.0.17`。
通过只读检查 QQ 实载站点 bundle，确认 `/send/sendmail` 使用 `post` 默认 JSON 响应类型，
没有为诊断再发邮件。Reader 现在仅在当前学习窗口规范化浏览器已解析的 JSON；序列化限制为
1 MiB UTF-8、4,096 个节点、32 层，拒绝访问器、循环及无效值，不调用 `toJSON`。
响应形状和发送模板观察共用同一份有界文本，文本 XHR 路径继续受测。旧实现无法通过新的有效
JSON 反例，修复后完整 runtime **547/547** 通过。

配对闭包、全新安装/篡改/混版/回退门禁、Controller **294 通过/126 跳过**、组件测试
**33 通过/1 跳过**、Linux emailautomation 测试、二进制与原 WebChat 构建通过。
Linux 二进制及实际提供的五个 UI 文件与 .33 逐字节相同。Python 应用逻辑未改，沿用 .33 的
**90/90** 验证；.33 全量 75 个 Go 包及 build/vet 结果仍为基线。发行另延长了托管策略和
profile 就绪的有界等待预算，但这本身不能证明此前导入失败的原因或问题已解决。

work2 于 **08:11:08 UTC** 恢复健康，41 张业务表、2,472 个原工作区文件、76,978 个原回执文件
均保全。增加等待预算后，导入仍超时两次；暂停准入诊断时，托管策略由缺失变为预期值，且发生在
显式刷新策略之前，确切时序原因仍未解决。一次带身份校验的 TM 重载后，四脚本导入检查在
**2.388 秒**通过。正常启动通过导入和 Bridge 握手，但过早读取的 Preferences 仍保留重载时的
临时登记；待 Chrome 写回正常登记后，**原始严格偏好门禁**通过，无需例外，也未编辑 profile。
共记录四次浏览器启动、一次扩展重载；准入前已移除临时启动覆盖并关闭调试端口。
未还原数据库、账本或浏览器资料备份。

此次切换前，在活动 Outlook 上下文创建诊断临时页面，与 `page_topology_changed` 及一条
`collect_page` 进入 uncertain 高度关联。Controller 记录未携带任务 ID，确切跨进程关联仍是
基于时间和操作的推断。原有 92 条 unknown 全量不变，总数现为 93；新增项属于读取而非发信，
未重试或处理其结果。后续诊断不得在生产活动任务上下文内另建页面。

最终 `.34` 实机验收**通过**：两封新的简短 QQ→Outlook 邮件，首封形成合格模板，第二封在
同一页面消费模板一次。每封均只观察到一次 `/send/sendmail` `func=1`，返回 `head.ret=0`，
并按两种标识、文件夹、发件人、收件人和主题匹配独立已发送列表。原生发送日志持久化为 `sent`，
证据含 `qq_sent_list_v1`、`fresh=true`、两种标识，正常回执的 emailid 一致；两封信的响应及
已发送标识各不相同。

| 测量项 | DOM 学习 | 原生重放 |
| --- | ---: | ---: |
| 发送 API 总耗时 | 83.823 秒 | 23.874 秒 |
| 发送适配器内部 | 59.361 秒 | 10.386 秒 |
| 被动观察请求至响应 | 735 ms | 484 ms |
| 响应后首次匹配已发送列表 | 1,553 ms | 4,232 ms |

原生适配器自身计时为：请求 **486 ms**、已发送核对循环 **4,617 ms**；其测量边界与被动
网络时间戳不同。这一组样本的 API 耗时约减少 72%，不代表稳定延迟承诺。原始响应标识留在
私有证据中，其哈希和精确等值核对见[验收证据](../../../docs/reports/evidence/mail-native-replay-2026-10-22.json)。

`.34` 验收期间 93 条 unknown 全量不变，无新增。本次获准接续共发四封新测试邮件（.32 基线、
.33 学习失败的一封、最终 .34 两封），没有重发历史邮件。临时客户端已撤销并验证 HTTP 401，
凭据文件已删除；活动诊断监听已清理，原生 mutation 上下文已关闭。一条临时观察器安装失败
保留在证据中，两封邮件的请求/响应/已发送证据均成功采集。Outlook 收件箱到达仍未独立确认：
未获得捕获记录或精确的主题至条目标识关联；这不能证明未投递，也不构成收信链路验收。

后续全任务 ID 保全检查**未通过**：预检中的 102 条终态记录缺失（97 completed、4 cancelled、
1 failed），其中 9 条在 .34 冻结前消失，93 条在健康切换后消失。切换时全部冻结任务 ID 仍在，
unknown 记录始终完整。.33/.34 未改的 GC 源码、五分钟周期及实际时间支持既有保留策略清理，
但缺旧行的 epoch/ACK/完成时间和逐项 GC 日志，归因仍是推断，不能证明每行均已到期。
保留原始失败检查；未恢复数据库，也未引入“终态缺失均可接受”的泛化例外。
独立的 **08:20:53 UTC** 只读检查确认服务健康、无活动发信或待释放任务、93 条 unknown 不变，
两封持久发信证据一致；该快照下缺失的原终态记录已为 110 条，全身份检查仍明确标为失败。

### 9.7 通知目标合格统计、收件到达与带门禁的直接抓取（2026-10-22）

**证据（work2，只读，约 09:20 UTC）。** 来源为三个 Gateway 容器的日志（.32 为 03:49–07:24，
.33 为 07:24–08:10，.34 自 08:10 起）以及对 `email_management_records` 的只读 SQL，
未改动 work2 任何内容。标识未导出；主题仅在探测脚本内以 SHA-256 比较。明细见
[候选与到达证据](../../../docs/reports/evidence/mail-push-candidates-2026-10-22.json)。

| 版本 | QQ | Outlook | Gmail |
| --- | --- | --- | --- |
| .32（`mid`、可变 `ItemId`） | 8 次唤醒；命中 0，未命中 7 | 7 次唤醒；命中 0，未命中 5 | 3 次唤醒，无标识 |
| .33 | 无来信 | 按 `item_id` 命中 1（18.8 秒） | 无 |
| .34（`e`、搜索 `ItemId` 作原生 ID） | 按 `message_id` 命中 2（5.7 秒、6.7 秒），未命中 0 | 按 `item_id` 命中 2（20.4 秒、23.9 秒），未命中 0 | 无 |

“未命中”日志在 15 分钟过期后才惰性写出，容器停止时尚未结算的候选会丢失，因此 .32 的
未命中数是下限。.34 的两次 QQ 命中首次在实机证明 QQ 的 `e` 等于列表行身份；两封均为
自然来信（08:27:54、09:02:28）。Outlook 只以 `ItemId` 命中行的原生定位符；其规范身份
仍是通知不携带的 `ImmutableId`。Outlook 的投递变更唤醒在其自身三次发信时也会触发
（04:06、04:15、04:26），而 QQ 信封唤醒只出现在收信时。Gmail 失效通知不带标识。

**2026-10-22 15 封真实发信的收件到达**（9.2 节九封、05:20 与 05:23 另两封 Gmail→QQ、
.32 基线、.33 学习发信及 .34 两封）：

- 8 封发往 QQ 或 Gmail：每封都有一条主题摘要相同、原件完整的收信记录，于本地已发送
  记录之后 1–78 秒被发现（78 秒为 04:03 那封，当时发信仍阻塞收信，见 9.4 节）。
- 7 封发往 Outlook（收件人为 Outlook 邮箱的投递别名）：每封恰有一条 Outlook 收信记录，
  其服务商收信时间与本地已发送记录相差不超过 11 秒，且顺序一致；已发送记录在发信 API
  返回后写入。当天 Outlook 没有其他收信记录。这 7 条记录均为 `pending`，各有一条
  `original` 阶段的未结失败（`email_network_original_unqualified`，各 16 次尝试）。没有
  原件就没有主题，因此投递仅由时间对应确立；最后三封另有通知 `ItemId` 命中该行原生
  定位符作为关联。
- 各服务商均无法比对 Message-ID：本地已发送记录都没有抓到原件。

**带门禁的直接抓取（本分支，默认关闭）。** Gateway 在
`email/<owner scope>/push/qualification.json` 中按邮箱保存门禁（原子替换；无法读取或保存
时一律仅列表）。候选只有按 `message_id` 命中、且列表行可由该标识重建（文件夹 `inbox`、
selection（及 thread）等于标识、无原生定位符）时才计数。连续
`SPARKCLAW_EMAIL_PUSH_QUALIFICATION_THRESHOLD`（默认 3）次即合格。出现任一未命中候选、
非规范命中、行形状变化、直取失败，或携带直取目标的轮次失败，计数都会归零；新的绑定
代次同样归零。计数不受开关影响；只有 `SPARKCLAW_EMAIL_PUSH_DIRECT_FETCH=true` 才会把
合格标识用作抓取目标。

合格且开关开启时，通知标识作为待抓取目标保存（最多 16 个，15 分钟过期）。下一次非最终
检查的增量最多以普通 Reader 重试目标传入 8 个，并按检查点修订冻结，让让出资源后重放
的轮次请求不变。已在重试、已跳过或 Store 中已有原件的标识留给列表处理。Reader 同时
列出该标识时抓取自身列表行；Gateway 对标记过的直取目标接受该行，若学到的形状已不能
重建该行则降级门禁。列表未列出的标识经既有的保留原件端点抓取，在同一次提交中以原件
`received_at` 计时入库；其失败不记为邮件失败，并降级门禁。两条路径都沿用既有的清单
校验、`PageCaptureInvocationID`、Store 身份与回执。只有列表行能推进计数；仅直取抓到的
邮件单独计数。每一轮仍执行时间范围扫描。

`SPARKCLAW_EMAIL_QUALIFIED_POLL_INTERVAL_SECONDS`（0，或 60–300）仅在开关开启、邮箱
合格且 watch 为 `watching` 时放宽周期扫描。默认 0 时节奏与调度键均不变。配置后，门禁的
状态转换 epoch 会加入调度命令键：命令回执会重放，否则降级后回到此前用过的一分钟键将
不生效。门禁以不含标识的 `sync_health.push_target` 出现在既有的服务商检查响应中，设置
界面不展示。

测试覆盖门槛计数与重启持久化、各条归零路径、Gmail 无标识、Outlook `ItemId` 命中、
冻结且有界的目标、轮询间隔切换及不同调度键，以及列表未列出、列表与直取同时命中、
直取失败三种端到端轮次。Reader 校验用例证明未标记的重试目标仍须精确绑定。

**部署后打开开关的条件。** (1) 先以关闭状态部署；切换后等待 QQ 门禁由至少三封自然来信
报告 `qualified`，且 `unmatched` 为 0。.34 的两次命中不会带入新状态。(2) 只打开直接抓取，
再要求另外三封自然来信期间 `direct_failed` 保持 0、计数持续增长，并由 Store 检查确认每个
服务商标识只有一封邮件，即第 8 节推送目标门禁。(3) 之后才为 QQ 设置放宽间隔（300），
并确认强制降级会把调度恢复为一分钟。Outlook 须等通知携带规范身份且原件恢复抓取后才可能
合格，其自身发信唤醒也会使门禁归零；Gmail 无法合格。

### 9.8 .31 遗留邮件问题：根因与修复（2026-10-22）

分支为 App-CLI `claude/mail-r31-leftovers`（`5210205`、`c013cfd`、`5e43ba5`）和
SparkClaw `claude/mail-r31-leftovers-a91ace`。证据来自源码、历史提交、既有私有证据，以及
work2 账本、日志和 Gateway 的只读查询。本节工作未发送邮件，未改动 work2 状态。每项修复都带
回归用例，旧代码均无法通过。以上改动均未发行。全部 App-CLI 改动和 Tampermonkey worker
改动须合并为一次配对发行，并使用新的 Tampermonkey 产品版本。

| 问题 | 根因 | 修复 |
|---|---|---|
| Gmail 普通收件箱同步 | **并未失效。** work2 上 `.31` 以来每封进入普通收件箱的邮件都被自动采集，例如 10-21 15:41，以及 10-22 04:03、04:15、04:25，各在 7–89 秒内被发现。1,246 轮 `collect_page` 中 1,245 轮完成。`.30` 那两封“未验收”的邮件进了垃圾邮件，而 Reader 按设计不读垃圾邮件。 | 无需修复。另有一个真实缺口，见下文。 |
| 带附件发信 | Outlook 只用 158 字节文件验收过。就绪检查要求卡片尺寸精确为 `<字节数> 字节/bytes`，而 Outlook 只对 1 KiB 以下的文件这样显示，更大的文件显示四舍五入的 KB/MB。因此所有较大附件都会以 `email_attachment_upload_unverified` 超时，草稿随即被丢弃。 | `5e43ba5` 按显示精度接受 KB/MB/GB 标签。字节一致性仍由输入框实际 File 的 SHA-256 清单证明。 |
| Outlook 回复目标 | 收信改为纯网络后，`openNativeReplyTarget` 只在列表中找到该邮件，从不在发信页打开它。编辑器证明却仍读取 `globalThis[evidence_key].records`，而网络 Reader 从不创建这个存储，所以回复永远无法关联到目标。 | `c013cfd`，见下方回复流程。 |
| Outlook 账号检查超时 | 回复时，发件人检查是新打开收件箱后的第一次求值，并在单次 CLI `eval` 内轮询最多 5 秒。这次 eval 只有固定的 10 秒预算，还要覆盖进程启动、两次 500 ms 稳定等待，以及 Playwright 对加载中页面在此期间所发请求的最多 5 秒等待。普通写信之所以能通过，只是因为它先等待了已发送基线。 | `5210205`：每次读取只做一次页面求值，最多 12 次或 12 秒；之后执行原有的账号菜单回退，且总会按 Escape。 |
| 首次导入 Tampermonkey | worker 第一次读取托管存储时得到 `{}`，策略要稍后才出现：2.5 秒、6 秒，`.34` 上 51 秒后仍未出现。上游只在 worker 启动时导入一次，我们的补丁只是加大重试次数，所以迟到的策略要等下一次 worker 启动或 TM 重载才会导入。同一个循环还会让之后的每次启动多等约 50 秒。 | SparkClaw `scripts/browser_components.py`，见下方 Tampermonkey 流程。 |

`c013cfd` 之后的 Outlook 回复流程：

- 发信页打开目标会话自己的路由。
- 早期桥现在保留启动数据中的会话 ID 和计数，不保留主题和正文。Reader 新增的 `replyTarget` 用它们证明该邮件是会话中唯一一封本地、非草稿的邮件；否则以 `email_reply_target_unverified` 关闭失败。多封邮件的会话暂不支持。
- 若路由或已选中的列表行指向其他会话，打开步骤直接拒绝。
- 编辑器必须位于所点“回复”控件所在的窗格内。

Tampermonkey worker 现在这样等待策略：

- 该 provisioning 哈希已消费时完全不等待。
- 否则每 2 秒重读一次，或在收到顶层 `storage.onChanged('managed')` 事件时立即重读。等待上限 240 秒，长于 Chromium 启动后 180 秒的兜底时限。
- 该监听器在策略到达时也会唤醒已被停止的 worker。
- `wait-profile` 放宽到 150 × 2 秒。

测试：

| 范围 | 结果 |
|---|---|
| App-CLI runtime | 并行运行 553 项中 550 项通过、2 项跳过。唯一失败是 9.3 已记录的短截止时间 executor 用例；`executor` 和 `machine-session` 串行运行 26/26 通过。 |
| App-CLI Python | 90/90 |
| App-CLI 公开树检查 | 通过 |
| Controller | 294 项通过、137 项跳过。新增 11 个可选附件用例在修复后的 runtime 上通过；在内置 `.34` 上，6 个应接受的标签用例失败。 |
| SparkClaw `test_browser*` | 64 项通过、1 项跳过。新的 Node 测试台直接执行上游自身的读取代码：60.5 秒到达的策略在旧补丁下丢失，新补丁在到达时即导入。 |
| 真实固定 CRX | 仍可正常 stage，并通过 `node --check`。 |
| Go | 设置 `TMPDIR=/private/tmp` 后 `go test ./...` 全部通过；不设置时，有两个包会拒绝 macOS 带符号链接的临时目录。 |

实机验证（本次未做）：

1. **Tampermonkey，不发邮件。** 安装配对版本后，在停止接纳任务的情况下冷启动一次。通过标准是首次启动即导入成功，无需 TM 重载。记录 worker 输出的 `managed policy available after N ms` 一行。之后再重启一次，不应再等待。
2. **Outlook 回复（需真实发信）。** 回复一封刚收到、会话中只有一封邮件的收件箱邮件，确认：
   - 发件人检查通过，没有 `browser_script_timeout`；
   - 路由与编辑器证明通过；
   - 回复按会话串接送达。
   对多封邮件的会话，应以 `email_reply_target_unverified` 失败且不留草稿。
3. **附件（需真实发信）。** 每个服务商各发约 100 KB 和 5–10 MiB 的附件，核对送达、附件哈希和总耗时。Outlook 的 KB/MB 标签格式是推断，尚未实际观察；可先用 `APP_CLI_MAIL_SEND_EVIDENCE=1` 的草稿诊断确认，再真实发信。

仍未解决：

- **Gmail 候选没有接收时间**（`network-reader.mjs` 的 `candidate()`）。因此 Gateway 从不把 Gmail 邮件记为“仅靠轮询发现”。修复还需要 Gateway 在比较重试目标时（`collect_page.go`）忽略 Gmail 的接收时间。这些文件正由并行的收信会话修改，待其合并后再处理。
- Gmail 文件输入框在写信窗口中的位置未验证；Gmail 从未实际发过带附件的邮件。
- 上传失败后，文件选择器的模态状态按设计会保留，导致丢弃草稿可能失败。
- 两个可选附件用例在 `.34` 上本来就失败（`INPUT_VALIDATION_FAILED`，以及一个已不存在的钩子字符串）。
- Gmail 和 QQ 的回复证明未改动。它们依赖目标邮件已在页面中打开，而网络查找同样不会打开它。

### 9.9 第 8 节控制消息与 10 MiB 对象门槛（2026-10-22）

工具为 `scripts/mail-control-gate.mjs` 和 `scripts/iscp-object-gate.mjs`，测试见
`scripts/test/mail-gate-measurements.test.mjs`。百分位按最近秩法计算。全程未发邮件，
未改动任何发行、配置或服务，也未重启。

**work2 控制消息 ≤ 20 ms：达标。** 控制消息即 Gateway 发件箱排空时发送的
Lifecycle 3.0 `lookup`，对象是三条已准入的发信（每个邮箱一条）。请求发到 Browser
Controller 套接字，依次经过 Controller、MailboxClient、常驻 `app_cli --machine --session`
会话池和直连执行器套接字。`lookup` 只读账本；只有执行器对该行返回 `known` 的样本才计入。

| 轮次（work2，09:22–09:24 UTC） | 样本数 | p50 | p95 | 最大值 |
| --- | ---: | ---: | ---: | ---: |
| QQ | 200 | 6.828 ms | 8.184 ms | 359.276 ms |
| Gmail | 200 | 6.895 ms | 7.971 ms | 9.581 ms |
| Outlook | 200 | 6.877 ms | 8.147 ms | 441.579 ms |
| 合计 | 600 | 6.861 ms | 8.171 ms | 441.579 ms |

计时在客户端进行，从发出请求到收完整个 JSON 响应；使用一条长连接，间隔 100 ms，每轮先发
三次预热。600 个样本中有 2 个超过 20 ms，原因未定位。每轮前后四个常驻会话 PID 不变，
即没有为单条消息新起进程。Gateway 自身的锁和容器跳转不在此边界内。

**10 MiB 对象传输 ≤ 30 秒：本地实验环境不达标；线上未测。** 实验环境
（`iscp-local-lab prepare-expansion`，Relay 由 ISCP `f603722` 构建）在本机运行真实桌面
传输层和 Go helper、参考 Relay 容器以及 Gateway 容器。每个样本以 `file` 用途上传 10 MiB
随机字节，再下载并核对摘要，最后释放对象。最终一轮使用未改动的代码：

| 实验环境，未改动代码（5 个样本，537 秒） | p50 | p95 |
| --- | ---: | ---: |
| 上传 | 49.619 秒 | 51.292 秒 |
| 下载 | 56.914 秒 | 57.369 秒 |
| `capabilities.get`，空闲（n = 30） | 51.148 ms | 62.530 ms |
| `capabilities.get`，传输进行中（n = 843） | 199.794 ms | 333.490 ms |

此前在未改动代码上的几轮为上传 45.9–50.5 秒、下载 52.7–57.9 秒。所有实验轮次期间，
其他会话的容器都在占用 Docker 虚拟机。

窗口并非限制：上传保持 8 个分块在途，下载保持 4 个，但每个方向每秒只传约 23–28 个分块。
把桌面、helper 与 Gateway 的计时记录按 RPC 关联后可见：

- 空闲时单个 RPC 经 Relay 单程约 12 ms。
- 负载下（第一轮未改动代码），分块请求到达 Gateway 的 p50 为 177 ms。Gateway 处理耗时
  24.5 ms，期间持有一把存储互斥锁，并做两次带 fsync 的写入。

**瓶颈：helper 的加密 Relay 待确认日志。** 每提交一个信封，`iscpbridge/relay_pending.go`
都要解密整份日志、重新加密，再连同文件和目录同步整份重写。每个信封重写三次（写出前、
收到 Relay 回执时、等待方确认时），都在同一把日志互斥锁和一把系统文件锁之下。唯一的
套接字写协程要等第一次重写完成，读协程要等第二次。10 MiB 传输从桌面端发出 1,280 个信封，
每个分块都在 Mac 上付出这一开销；Go 在 macOS 上的同步是完整 fsync。

| fsync 测量 | 结果 |
| --- | ---: |
| 环境变量开启的日志基准，1,280 个 12 KB 信封顺序处理，Mac | 59.5 秒 |
| 同上，窗口 8（新增 `TestRelayJournalWindowedChunksQualification`），Mac | 33.7 秒、35.5 秒 |
| work2 ext4，16 KB 日志式重写（文件与目录 fsync），n = 300 | p50 0.726 ms，p95 1.042 ms |
| work2 ext4，存储分块加 `state.json` 重写，n = 1,280 | p50 1.883 ms，p95 2.573 ms |
| Mac → TEST1，ICMP 往返 / 预热 HTTPS `/readyz` | 38.6 ms / 38.5–51.5 ms |

work2 的磁盘开销很低；仅 Mac 发起端的日志就接近整个实验传输时长。实验环境中 Gateway 的
状态也经 Docker 绑定挂载落在 Mac 磁盘上，两端都要付完整 fsync。线上应答端写的是 work2
ext4，但桌面端开销和 38 ms 的 Relay 往返照样存在。

**试验方案，已撤销。** 在本地试过组提交日志（并发改动共用一次加密检查点）和写协程对排队
提交的批量落盘：

- 加计数的一次窗口基准中，3,840 次改动用了 2,416 次检查点，落盘占 32.5 秒中的 31.9 秒。
- 窗口基准耗时 21.3–47.5 秒，波动大。
- 实验环境中上传 36.0–39.9 秒、下载 45.9–59.9 秒（p50），仍超过 30 秒。
- 有两次在 2–3 个样本后传输中断，报 "ISCP transport is unavailable"；未改动代码的
  5 个样本一轮没有中断。

该改动未保留，日志代码仍为 `cd5bb79a` 的版本；修复另作单独任务。

**线上 10 MiB 未测。** 线上唯一的桌面端是用户正在运行的 SparkX。在其设备身份上再起一个
helper，会共用它的加密凭据租约、Relay 日志（带系统锁）和钥匙串密钥，可能干扰用户的连接；
在工具下重启 SparkX 则需要所有者批准。批准后可用
`iscp-object-gate.mjs --helper-config … --allow-production` 执行这次测量。

根据 work2 Gateway 对线上 SparkX 的被动计时记录，服务端 `capabilities.get` 处理耗时
p50 138.9 ms、p95 150.0 ms（n = 585），实验环境中为 2.6 ms；原因未调查。

### 9.10 35 版部署与实机结果（2026-10-22）

上线内容：App-CLI `d8b2a01`（35 版：按功能查找的 Outlook 原件解析器、可复用并带前置检查的
QQ 原生发信、Outlook 回信/发件人/附件修复），SparkClaw `d85233fb`（配对、Tampermonkey
5.5.0.18、常驻页面传输、登录检查复用、带门禁的通知目标直取，默认关闭），以及 Mac 上的
SparkX `aaf98ea9`（`aaf98ea9` 只是在安装包 UI 审计里加入 WebP；Spark X 玻璃设计带有 WebP
图标）。work2 也从本版起提供 Spark X 玻璃风格的 WebChat。

work2 切换（10:47–10:54 UTC）第一次尝试即健康。41 张业务表、2,583 个工作区文件和 77,785 个
回执文件全部保留；93 条历史 unknown 任务在每一步前后都没有变化。

| 项目 | 实机结果 |
|---|---|
| Tampermonkey 托管策略导入 | **未修好。** 第 1 次浏览器启动等满 300 秒 `wait-profile` 仍未导入；第 2 次启动 6 秒导入，与 .34 相同。第 1 次启动的日志里没有 Tampermonkey worker 输出，原因仍未查明。 |
| 常驻页面传输（发信/标记已读页面） | **导致 QQ 发信退化，已在 work2 关闭。** 一个页面用 1 个 CLI + 1 个传输进程跑了 36 条命令（原来 70–85 个进程），但命令变快后，未改动的 QQ `sent_baseline` 点击在“已发送”文件夹渲染前就到达：`click` 失败 `process_exit_target_missing`（`browser_extension_unavailable`），发信以 `email_send_not_dispatched`、`attempted:false` 结束。已通过 Controller drop-in `96-r35-page-transport-off.conf` 设置文档中的开关 `SPARKCLAW_BROWSER_PAGE_TRANSPORT=off`。 |
| QQ 原生发信（35 版） | **有效。** 传输关闭后：DOM 学习发信 API 79.9 秒（执行器 62.1 秒）；随后原生发信 API 18.6 秒（执行器 6.4 秒，请求 566 ms，已发送证明 1.7 秒）；超过 150 秒后（超过旧的 2 分钟模板时限）第三封原生发信 API 19.1 秒（执行器 7.0 秒，请求 518 ms，已发送证明 2.2 秒）。每封都有一条确认的已发送证明。 |
| 登录检查复用（120 秒） | **未生效。** 每封 QQ 发信前仍跑一次 `probe`，包括距第一次 probe 85 秒的第二封。 |
| Outlook 原件抓取 | **有效。** 三封 QQ -> Outlook 邮件都恰好入站一次，`capture_state=complete` 且已解析，最后一封发出后 21 秒内完成。 |
| Outlook 回复单封会话 | **安全失败。** `prepare_draft` 以 `email_reply_editor_unverified` 结束；`attempted:false`、`email_send_not_dispatched`，没有发出。 |
| 通知目标 | Outlook 按 `item_id` 匹配 3/3，但属于 `non_canonical_match`，连续计数仍为 0。测试期间没有 QQ 来信。直取保持关闭。 |
| 1 KiB 以上附件、10 MiB 传输 | 未运行。附件发信从 SparkX 写信界面开始（本机文件、ISCP 对象、审批），不经 Gateway API。 |

每封信都只发一次，使用新的幂等键；没有重试，也没有调用 reconcile 或 resolve。临时 API
客户端均已吊销（之后返回 HTTP 401），凭据文件已删除。

待办：QQ 发信流程的页面就绪修复（之后才能重新打开传输）；发信自身的页面活动为何让登录复用失效；
Outlook 回信编辑器检查；Tampermonkey 首次启动导入。

## 10. 跨项目影响

- App-CLI（SparkClaw 维护的分叉）以配对发行接收 N1–N3 运行时改动；SparkClaw
  通过 `configs/app-cli-release.json` 固定版本。
- ISCP：N4 的 Relay 排空是内部性能改动，无线上协议或契约变化，发往 ISCP inbox
  请求评审。授权复用（4.9）会改变 ISCP–SparkClaw 契约，须先立决策。
- 没有其他项目消费这些邮件操作。
