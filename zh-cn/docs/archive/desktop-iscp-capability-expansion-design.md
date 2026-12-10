# SparkX 与 SparkClaw ISCP 能力扩展设计

> 语言：简体中文 | [English](../../../docs/archive/desktop-iscp-capability-expansion-design.md)
>
> **2026-11-20** — 工作台 v1/v2 操作表和各业务域的适配器已退役。本文保留功能需求以及当时的界面和服务商验收记录。现行业务操作与设备条件见[连接协议](../link-contract.md)。
>
> 更新：2026-10-10。状态：P1–P5 适配及按能力开放的桌面界面已实现；四组邮箱验收见 9.10 节，待办见 9.11 节，原邮箱界面恢复与当前安装见 9.12 节。ASR/TTS 继续暂缓。
> 范围：SparkX 经本地 Docker ISCP Relay 连接 SparkClaw，按依赖顺序补齐业务。允许调整本地 Relay，但必须保持与在线 Relay 的协议兼容；本轮不切换在线部署。

## 1. 目标、基线与实施顺序

用户于 2026-10-09 再次确认[客户端与后端关系](../architecture.md)：所有业务逻辑交由
SparkClaw 处理，SparkX 负责本机工作台数据与界面。局域网和 ISCP 是连接同一后端的两种
方式。本机文件校验、传输和浏览器宿主命令属于资源适配，不把业务裁决移到客户端。

现有文本链路和续签证据见[本地 ISCP 联调设计](desktop-iscp-connection-design.md)。当前应用 profile 为 `sparkclaw.workbench.transport.v1`，仅包含 identity、installation bind、三项 presentation 读取以及 execution submit／lookup／cancel／ack 共九个操作。文件、设置、通知、审批、邮件、浏览器和语音不能因 ISCP 已连接就视为可用。此前审计出的文本并发、授权到期恢复和超限结果问题已纳入首批修复，实施记录见 9.1 节。

业务仍使用同一套 Gateway domain service、execution、ToolHub 和 Policy；ISCP 只增加传输和明确的业务适配。桌面非邮件历史、草稿、文件和定时继续由桌面本地保存；邮件以后端为事实来源。不把 WebChat 历史同步到桌面，也不复制一套运行时。

2026-10-09 评审决定：连接／设备的长期授权永久有效，直至用户手动删除；本地 Relay 可以调整，但不得形成与在线 Relay 不兼容的协议分支；等待审批的任务在 Gateway 重启后终结，不恢复等待或自动续跑。这些决定指导实施。现有二十四小时授权及原始 reference Relay 的验收记录仍只描述已实现基线，不能据本文认定运行服务已切换。

| 顺序 | 交付范围 | 前置依赖 | 可开放的界面 |
|---|---|---|---|
| P1 | 能力协商、长期授权及删除、配置、设置、通知基础接口 | 现有身份、绑定、续签和文本链路 | 已验收的授权管理、设置项、通知列表及已读操作 |
| P2 | 文件、图片、附件、生成产物和大消息分块；Relay 容量及兼容性验证 | P1 的能力、权限和请求恢复约定 | 分别验收后的上传、选择附件、预览、下载 |
| P3 | 审批、执行进度、可靠事件同步 | P1 的资源版本；P2 的大快照／产物传输 | 审批卡片、进度与实时状态 |
| P4 | 邮件、浏览器和其他工具业务 | P1–P3，按工具声明完整依赖 | 按邮箱服务商、浏览器宿主、工具逐项开放 |
| P5 | 录音转写、实时 ASR，以及独立验收的实时音频能力 | P1–P4；额外的 ISCP 流式承载实测 | 先录音转写，再实时转写，最后播放／双向音频 |

实施和发布按 `P1 → P2 → P3 → P4 → P5` 推进。前一阶段的公共底座必须通过，后续阶段才能启用；同阶段子能力也各自验收。未接通服务商、只有 mock、只有单测或只有拒绝请求的证据，均不能使对应界面可用。

## 2. 五个阶段共用的约定

### 2.1 应用 profile、操作注册和能力门禁

本文操作名是 **SparkClaw 应用协议草案**，不是上游 ISCP 标准。实施 P1 时冻结 `sparkclaw.workbench.transport.v2` 的消息 schema、错误码和协商测试向量。当前 v1 使用固定操作清单和严格校验，不能直接向 v1 manifest 塞入新增字段或操作；旧版本保留文本模式，新版本显式协商双方支持的 profile，版本不兼容则报错。

v2 使用单一 typed operation registry，定义每个操作的方向、版本、权限、输入／输出 schema、限额、幂等性、恢复方式、依赖能力和事件类别。Gateway dispatch、helper 校验、客户端映射和契约测试由它派生。禁止任意 `method + URL + headers` 隧道，也不接受客户端自报的 Owner 或管理员身份。

认证会话内取得 capability manifest，至少包含 profile／schema 版本、deployment identity、capability revision、支持的操作、授权投影、有效限额、依赖就绪状态和有效期；它必须绑定当前会话与主体。凭据只由 Electron main／helper 持有，renderer 只接收脱敏能力投影。

```text
界面可用 = 客户端已实现 ∩ 服务端已实现 ∩ 当前主体有权限
           ∩ 全部依赖就绪 ∩ 当前版本已通过验收 ∩ 发布开关已开启
```

验收状态属于受控发布配置，不允许服务端自报 `supported=true` 代替验收。manifest 缺失、过期、scope 改变或依赖失败时关闭对应动作并解释原因。设置菜单、文件上传、文件下载、邮件读取、邮件发送、浏览器读取、浏览器写入和实时语音分别设门禁；禁止一次性把 `iscp` 限制或 `TextOnly` 全部移除。

### 2.2 权限与授权续签

每个请求在服务端检查 Grant 与 peer、deployment、Owner、Client、installation、operation 和目标资源；操作涉及 execution、mailbox、browser host 时继续检查其归属及当前授权版本。现有 `sparkclaw.workbench.v1` permission 只代表传输准入，不自动授予设置管理、全部文件或所有工具权限。新增权限必须显式授权；auto-renew 只能延续已获准范围，不能自行扩权。

连接／设备的长期授权没有绝对截止时间，持久有效直至用户手动删除。短期 Grant、Relay access／refresh 凭据和 capability manifest 仍保留协议要求的有限有效期并自动更新；凭据到期不是用户授权失效，也不要求用户按日重新批准。任务 deadline、单次审批有效期及浏览器任务 lease 仍是资源和动作边界，不因长期授权永久有效而取消。使用有明确版本的长期授权记录与续签能力描述，不用远未来日期冒充永久授权，也不删除上游 Grant 的有效期字段。升级须明确迁移原有授权记录和撤销状态，两端及 issuer 完成迁移验收后才能宣称永久授权已生效。

手动删除以服务端权威授权记录提交撤销为生效点，推进授权版本并保留最小防重／撤销记录。Gateway 阻止新请求、后续工具副作用、审批放行、订阅和对象交付，取消仍可取消的工作；issuer 同时停止为旧授权续签。不能仅停止续签、让已签发 Grant 在剩余 TTL 内继续访问。删除响应丢失时按原操作核对；离线删除显示待提交，未获服务端确认不显示已撤销。旧 Grant、缓存 manifest、延迟续签响应及进程重启均不得恢复已删除授权；重新授权须由用户显式发起并使用新授权版本。已发生的外部副作用保留核对记录，不声称已回滚。

删除自身授权后的回执核对不能依赖该授权继续有效。P1 定义独立受限的控制面入口，验证原设备身份、删除操作 ID 和 digest，仅返回该操作的撤销状态；它不得返回业务数据、签发 Grant 或恢复授权。

订阅、分块、断点恢复和下载不是授权豁免：创建时、恢复时和资源交付／变更前复核；长会话通过撤销栅栏阻止后续消息。Owner／Client／deployment 切换后不得沿用旧缓存动作、游标、审批或 transfer。普通 Owner 设置与部署级管理分离；当前主体没有管理员权限模型时，管理操作保持关闭。

授权控制面的临时故障进入有界退避；有效 Grant 可在授权未撤销的范围内继续使用。Grant 到期且尚未取得有效替代时暂停受其约束的访问／新副作用，显示暂时无法续签，不删除长期授权；服务恢复后自动续签、重新校验并核对原任务，不能自动重放未知副作用。手动删除授权则关闭相关能力且不自动恢复。续签、Relay access／refresh 和业务重试分别记录状态，不互相冒充成功。

P1 冻结权威授权记录、逐操作权限及其版本的落点。Gateway 从当前授权和已验收能力生成执行允许清单，传入共享 runtime／Policy；工具发现、实际调用、定时触发和审批续跑使用同一约束，并在副作用前复核撤销。客户端自报能力或仅隐藏按钮均不能代替此检查，不能简单移除 `TextOnly` 总开关。

### 2.3 幂等、持久化与恢复

所有写操作先生成稳定的 `operation_id`，携带资源版本及原始输入 digest；同 ID、同输入返回同一持久结果，同 ID、异输入返回冲突。保留期至少覆盖公开的重试／恢复窗口；过期返回明确终态，不能作为新写入重放。传输 message ID 与业务 operation ID 分开，重连不改变后者。

| 确认层级 | 含义 | 不能替代的证据 |
|---|---|---|
| ISCP 收包确认 | 某加密消息已被接收 | 服务端业务已提交 |
| chunk durable receipt | 对应分块已校验并持久保存 | 完整对象可用、任务已完成 |
| event applied cursor | 事件已与本地投影一起提交 | 用户已读、审批已处理 |
| execution delivery ACK | 最终结果及必需文件已在桌面可靠落盘 | 外部邮件／浏览器写入成功；后者须独立业务回执 |

业务状态与幂等回执原子提交；无法同事务的文件操作使用暂存、日志和恢复整理。事件发布在 P3 接入 durable outbox。桌面 SQLite 的投影与游标在同事务落盘，文件校验和原子移动成功后才能确认交付。新增 repository 接口必须覆盖 memory、file 和 PostgreSQL；memory 只用于进程内语义验证，重启验收必须使用持久后端。

统一可判定的错误至少包括权限拒绝／授权已删除、Grant 到期／暂时无法续签、版本冲突、能力不可用、限流、资源超限、对象过期、游标缺口和未知业务结果。只有明确可重试的错误进入有界退避；未知外部写结果进入核对状态。取消、续签和控制消息保留容量，大文件、轮询和恢复任务共享有界调度，不各自独占当前四个 RPC 槽位。

### 2.4 “没有偷偷回退到 HTTP”的定义与证明

限制的是 **SparkX 到 Gateway 的业务旁路**：选中 ISCP 时，配置、执行、文件、邮件、浏览器控制、事件和语音不得直连 Gateway HTTP／HTTPS／WS／SSE，也不得借预签名下载链接或对象存储 URL 绕开分块链路。主进程、renderer、helper、预览、下载器和子窗口均纳入检查；未知操作必须失败关闭。

Relay 自己的 HTTP／WebSocket 承载、限定的 enrollment／issuer 续签控制面，以及后端调用模型／邮件／ASR 服务或浏览器访问用户指定网站，是分别受控的合法网络用途。测试按进程、目标、路径和用途区分，不能把所有 TCP／HTTP 流量都算成回退，也不能用一个宽泛域名 allowlist 放过业务旁路。同源控制面只能放行其精确路由。

每一阶段都运行两种拓扑：正常 ISCP；从桌面侧阻断全部 Gateway 业务地址及下载地址，仅保留 Relay／必要控制面和受控工具访问的 ISCP。两者必须取得相同业务结果。再中断 Relay，确认没有出现 HTTP“救援”。统一记录各进程的出站尝试与接入端观测；`direct_gateway_business_attempts=0`，即使被拦截的尝试也判失败。HTTP 适配器注入计数只能作为一层证据，不能代替原生应用的网络边界观测。

手动另选 HTTPS 连接属于另一种连接模式，应清楚显示并重新校验身份与数据归属；本设计不在失败时自动切换。所有新增操作都走 ISCP transport；Gateway 内部复用 handler／domain service 不等于发起一次隐藏 HTTP 请求。

### 2.5 本地 Relay 调整与在线兼容

允许调整本地 Docker Relay 的轮询／持续收发、限流、队列、背压、公平调度及状态持久化。必须保留在线 Relay 支持的 ISCP 登记、PoP、加密 envelope、路由和凭据语义；不得要求在线 Relay 识别 SparkClaw 的业务操作，也不得增加客户端必须依赖的本地私有路由或字段。新增优化只能通过兼容的能力协商启用，不支持时沿用标准 ISCP 承载及其有效限额；对应业务若达不到验收要求则保持关闭，不能回退到 Gateway HTTP。

P2 前记录客户端／helper／SDK／本地 Relay 版本、修改差异，以及在线 Relay 对应的可核验版本／协议契约。用同一客户端和应用 profile 对调整后的本地 Relay 与在线兼容基线按阶段验证：P1 验证登记、握手、续签相关访问、重连和错误语义，P2 加入分块，P3 加入事件，P5 再加入音频；不让前序阶段依赖尚未实现的后序操作。在线基线可用匹配实现与契约向量隔离验证；只有实际在线测试才能记为在线部署验收。没有可核验的在线兼容证据时不能宣称兼容。保持本地联调部署，任何涉及其他项目或共享上游契约的实现变更仍须按仓库协调流程处理。

## 3. P1：配置、设置、通知等基础接口

### 3.1 范围与操作

先盘点实际设置组件的全部读取、写入和状态依赖，形成“界面项 → operation → 权限 → 实际生效证据”的清单；未映射的设置项单独保持关闭。

| 操作族草案 | 业务行为 | 权限和结果约束 |
|---|---|---|
| `capabilities.get`、既有 `presentation.*` | 基础配置、Owner、服务就绪与能力读取 | 返回当前主体投影，敏感值不随配置下发 |
| `settings.get/update`、`owner.update` | 语言、Owner 偏好、已支持的运行参数和连接器设置 | 按设置资源授权；写入带 `expected_revision`，返回 stored／effective revision |
| `credentials.status/set/delete` | 凭据状态、写入和移除 | 密钥只写不回显；部署级凭据必须有明确管理权限 |
| `authorizations.list/delete` | 长期授权查看及用户手动删除 | 当前主体权限范围内操作；删除带授权 revision 和幂等 ID，返回权威撤销结果，不能用清除本地凭据代替 |
| `notifications.list/read/read_all` | 分页通知、已读及未读计数 | Owner 隔离；`read_all` 固定到提交时的水位，不吞掉后来通知 |

本地主题、草稿和桌面本地设置继续写本地库，不伪装成 Gateway 远程配置。影响当前连接的设置要先持久保存可恢复状态，再重建连接；不因设置变更丢失原 execution 的跟踪。

P1 通知采用有界分页及低频轮询，明确资源 revision／snapshot token；没有事件流依赖。P3 再以事件唤醒同一读取模型。通知内容的接收、桌面通知是否获 OS 许可、用户是否已读是三个独立状态；审批提醒中的动作在 P3 前禁用。

配置写入后检查真实 runtime 使用新值；如果需要重启，返回 `restart_required` 和尚未生效的 revision，不显示“已生效”。凭据可用性用受控的真实服务请求验证，日志只记录凭据标识和结果。设置了工具策略不等于已开放该工具。

### 3.2 开放前验收

- **权限：**普通 Owner 与管理员边界、跨 Owner 读取、伪造 Client、只读凭据回显、撤销后继续写入均有反例；合法主体必须成功完成对应设置。
- **长期授权：**跨原二十四小时边界、多个 Grant 周期及双方／issuer 重启后仍保留授权；短周期测试与可控时钟证据须分别标注。手动删除后旧 Grant、延迟续签响应、旧缓存和重启均不能恢复访问；删除并发／丢响应、离线待提交及显式重新授权均可核对，原有已撤销记录不能被迁移复活。
- **业务：**设置保存、重启后回读及实际运行行为一致；至少一条真实业务产生的通知可显示、标已读，未读计数和后端一致；新通知不被旧 `read_all` 清掉。
- **恢复：**写入提交前／后丢响应、重复 operation、并发 revision 冲突、客户端和 Gateway 重启，最终只有一次变更；通知分页中断没有遗漏或重复已读副作用。
- **传输：**阻断直连 Gateway 仍能读写设置和通知，Relay 断开只呈现不可用；零 HTTP 旁路尝试后，逐项开启设置和通知 UI。

## 4. P2：文件、图片、附件、生成产物与分块

### 4.1 统一对象与分块协议

增加 `transfer.open/status/chunk/commit/abort`、`object.describe/read/release`；大 context、execution 最终 JSON、普通文件、图片、邮件附件和后续事件快照共享同一有界对象传输层。小控制消息继续 RPC，大内容引用已提交对象。对象用途必须显式声明，禁止任意服务器路径读取。

| 记录 | 最小字段与不变量 |
|---|---|
| 对象 manifest | `object_id`、资源归属、用途、名称、媒体类型、总字节数、完整 SHA-256、版本、保留期限 |
| transfer | 稳定 `transfer_id`、方向、对象版本、授权绑定、分块尺寸、credit window、到期时间；独立于会话 ID |
| chunk | `transfer_id`、index、offset、length、SHA-256、bytes；范围不能重叠或越界，同位置不同内容必须拒绝 |
| checkpoint | 已持久确认的范围／分块集合、已确认字节数、状态；查询分页有界，不回传无限 bitmap |
| commit receipt | 完整对象 hash、size、版本、持久化结果；重复 commit 返回同一结果 |

接收方通过 credit 限制在途数据，发送方不得超过窗口；落盘并校验后才补发 credit。双方限制单对象、单 Owner、总磁盘、并发 transfer 和空闲时间。断线后重新授权并查询 checkpoint，只补缺块；校验失败补传对应块，完整 hash 不一致不得 commit。取消及到期清理临时文件、配额和引用，进程重启后根据日志回收孤儿。

初始候选值为 8 KiB 原始 chunk、每 transfer 最多两个在途 chunk；这些是待实测的传输默认值，不是业务限额。上线前在 SDK 加密、JSON/base64、helper IPC 和真实 Relay envelope 每一层计算最终大小，再测试上界，必要时降低 chunk。不能用现有 64 KiB 明文上限推断 Relay 能接收同等净载荷；禁止把整个文件 base64 塞进单条 RPC。

Relay 容量验证前置到 P2：当前 reference 的每 IP 每分钟 120 次共享请求限额和约一秒轮询会同时消耗文件及控制预算，不能仅以“小文件成功”冻结分块参数。在目标网络测量各用途最大允许文件的吞吐、完成时间，以及传输同时进行的聊天、取消、续签和通知延迟；提前冻结通过阈值并记录限流／重试开销。按第 2.5 节调整本地 Relay 或协商更低有效限额，不把承载改进拖到 P5。

业务预算仍以 [workbench-limits.json](../../../configs/workbench-limits.json) 及目标 domain service 为准：当前通用 `fileBytes` 为 64 MiB，而 execution 输入单文件和结果总预算受 8 MiB `ResultBytes` 约束，结果文件数最多 32；不能把通用文件限额误当 execution 附件限额。context 当前最多 1 MiB。协商返回各用途的有效最小限额，分块不会提高这些限额。超过限制返回可见终态，不无限 lookup。

### 4.2 接入业务与界面

上传必须先完成对象校验／提交，再提交引用该版本与 digest 的 execution；原 request ID 保持不变。大输入先传原始序列化内容，服务端按原字节验 digest，不能重新 JSON 编码改变请求身份。execution lookup 在 v2 返回状态与结果 manifest，大结果及文件分块下载，全部必需结果可靠落入 SQLite／文件目录后才发送原 execution ACK。

桌面持久区分上传中、对象已提交但执行尚未提交、执行提交结果未知和已受理。上传恢复不等于执行重试，不能在上传前就消耗执行提交标记。发送前先完成权限／容量准入，再持久记录可能发送的边界；日志能证明从未尝试执行提交时，可在恢复上传后按原用户意图与原 request ID 继续，定时任务仍遵守到期离线不补跑规则。跨过可能发送边界后只核对原请求，lookup 404 不能证明从未执行，也不能触发自动重发。覆盖对象 commit 后／submit 前和发送边界前后的崩溃用例。

以暂存文件、完整 hash 校验、原子 rename 和本地提交日志解决文件与 SQLite 的跨介质提交。桌面崩溃在 rename 后／ACK 前时能够核对并重发 ACK，不能重跑生成任务。对象在 execution 未完成交付前必须被引用保护；恢复窗口结束后按明确的结果到期策略处理，不静默删除仍承诺可恢复的数据。

预览从受控本地 scheme／缓存读取；校验文件类型、图片尺寸和解码预算，阻止路径穿越、任意 HTML 脚本及远程资源加载。下载选择本地位置不改变远端对象权限。文件接收、图片预览、图片模型理解和生成工具是独立能力；传输图片成功不等于模型已支持图片。

P2 验证真实 execution 产物提交、落盘、下载和 ACK 路径，可用可重复生成样例经过相同产物提交入口；不因传输通过开放全部生成工具。需要审批的文件操作等待 P3，通用文档／图片生成工具的真实调用及其入口等待 P4。已存在产物的交付能力可以独立验收和开放，避免传输底座反向依赖全部工具。

### 4.3 开放前验收

- **权限：**跨 Owner／installation／execution 的对象引用、越权下载、伪造路径、过期 transfer、撤销后 resume／commit 被拒绝；合法上传和下载必须成功。
- **业务：**空文件、多块文件、图片、多个附件及真实落盘产物逐字节／SHA-256 相等；正好等于限额与超限、损坏块、伪造媒体类型、磁盘满均覆盖。生成结果须核对 execution manifest 和本地实际文件，不能只检查文件名。
- **恢复：**缺块、乱序、重复块、提交响应丢失、双方重启、Grant 更新及会话替换后仅补缺块；commit／生成／交付各一次；取消后空间和配额释放，结果过期明确可见。
- **传输：**关闭所有 Gateway 文件／artifact 地址及远端图片 URL，仍可上传、渲染和下载；网络证据零旁路后，分别开放文件选择、图片预览、附件和产物下载。
- **容量与兼容：**各用途上限文件通过预先冻结的完成时间和控制响应阈值；同一客户端通过第 2.5 节的在线兼容基线。只在修改后的本地 Relay 成功不足以开放能力。

## 5. P3：审批、执行进度与事件同步

### 5.1 统一事件模型

新增 `events.subscribe/resume/ack/unsubscribe`、`state.snapshot`、`approvals.list/get/decide`；execution lookup／cancel／ack 保留原业务含义。事件包含 `event_id`、授权范围、stream generation、单流递增 sequence、资源 ID／revision、事件类型及有界内容或对象引用。只承诺同一范围内排序，不虚构跨 Owner 全局顺序。

业务状态提交与 outbox 记录原子持久化，事件至少投递一次；桌面按 event ID／资源 revision 去重。投影和 applied cursor 同事务提交，再确认游标。慢客户端使用 credit／分页与限额，不阻塞 execution；日志保留期和允许的最大断线时间作为公开配置，过期游标返回 `cursor_gap`。

事件订阅不能长期占住普通 RPC 槽位；使用有界的逻辑事件通道及独立控制预算。当前 reference Relay 可继续以队列轮询承载这些可靠事件，验收需记录实际通知延迟，不能据此承诺音频级实时性。即使暂时没有订阅消费者，业务状态仍须正常提交并可经 lookup／快照恢复。

恢复先重新授权，再从最后持久游标续读。出现 gap 时取得带一致水位的快照，原子替换对应远端投影，再消费水位之后的事件；不能用“先读状态再订阅”留下竞态窗口。大快照走 P2。重置只影响对应远端状态，不覆盖桌面本地草稿与历史。通知的 P1 轮询在此改为事件唤醒与周期核对，不能并行启动第二套同步状态机。

### 5.2 审批和执行语义

审批决定绑定原 execution、approval ID、动作／参数 digest、revision、到期时间和决定者身份。按钮显示不代表可提交：服务端复核当前审批仍 pending、内容未变、主体仍有权限，并原子提交一次决定。重复同一决定返回既有结果；不同决定或旧 revision 冲突。过期、撤销、执行取消后不得放行。

等待审批时 Gateway 重启，原任务必须终结，不恢复审批等待或 continuation，不自动重新提交。展示审批前持久记录最小等待阶段／审批身份／digest；重启恢复在接收新审批决定前，先将遗留等待任务持久标为终态，保留可查询的重启终结原因，并使旧审批失效。桌面经 lookup／事件更新卡片，说明任务因 Gateway 重启终结；普通桌面断线或重启而 Gateway 未重启时，仍可重新验证并展示原有效等待。

审批决定与重启／终结竞争时按持久 revision 收敛，拒绝旧按钮与延迟决定。决定已提交但执行结果未知时保留原决定回执和副作用核对记录；终结不能伪装成此前没有副作用，也不能从头重跑。重启续跑不再是本阶段交付项，不为恢复等待而持久保存完整运行上下文。用户另行发起任务使用新 request ID 和新审批；修改参数仍须重新计算 digest。真实副作用继续由共享 Policy／execution service 执行。

进度可包含阶段、工具状态、partial 文本和文件准备状态，但“收到最后一条进度”不等于任务完成。终态以持久 execution 结果为准，最终交付仍按 P2 落盘后 ACK。取消与完成竞争按服务端 revision 收敛，旧事件不得把终态倒退成 running；进度丢失时 lookup 必须能够恢复真相。

### 5.3 开放前验收

- **权限：**跨 Owner 订阅和审批、旧主体游标、过期或内容变化的审批、权限撤销后的继续订阅全部拒绝。
- **业务：**受控的真实需审批操作批准后只执行一次；拒绝／到期后无副作用；执行进度、最终结果及后端状态一致，取消确实停止可取消工作。
- **恢复：**提交决定后丢响应、审批等待时 Gateway 重启及其与决定提交的竞争均收敛；重启终结可查询，旧审批不能执行，不自动续跑或创建替代任务。桌面独立重启不误终结仍有效的等待。事件重排／重复／丢失、ACK 前后崩溃、cursor gap 和快照期间新事件不导致重复审批／执行。
- **传输：**阻断 Gateway SSE／WebSocket 仍能取得审批、进度和补齐事件；零旁路后开放审批动作和实时状态 UI。

## 6. P4：邮件、浏览器及其他工具业务

### 6.1 邮件

操作族为 `mail.mailboxes/sync/message/attachment` 和独立受控的 `mail.send`。复用现有 mail sync projection、同步游标和绑定 generation；邮件以后端为事实来源，桌面只保存本主体的缓存。列表分页、正文按需获取，原始邮件／附件走 P2，新增／变更／删除和绑定撤销通过 P3 同步。同步缺口不能伪装成空收件箱。

沿用[邮件增量同步设计](../designs/email-timeline-incremental-sync-design.md)与[原文存储设计](../designs/email-local-download-storage-design.md)的服务商证据、重试和去重规则；不以更换传输为由重写邮件采集。富排版仍须屏蔽远程图片、追踪资源和脚本。

网络入口清单还要覆盖邮件采集器、浏览器扩展后台、宿主 broker 和下载回调，不能只替换工作台的 fetch。位于桌面侧的这些模块向 Gateway 提交采集结果、附件和回执时也必须经过同一 ISCP 适配；它们访问服务商或受控本地 IPC 的用途另行登记。

读邮件、写本地草稿、发送邮件分别授权。发送将收件人、正文及附件 manifest 绑定到审批；审批后改任一项均失效。业务 receipt 保存服务商可核查标识；请求已发但回执丢失时先核对，无法证明未发送则呈现未知结果，禁止自动再发。每个服务商单独验收读取、附件和发送，不共用一个“邮件支持”开关。

### 6.2 浏览器

内置浏览器自带内核，普通浏览完全不与 Gateway 通信：设备已绑定、ISCP 会话已连接时，桌面不为浏览器做任何授权、注册、轮询或心跳。只有 Gateway 执行任务自动化时，才在已认证该设备的 ISCP 会话上发起反向 `browser.command` 调用。每条命令一次往返，没有排队、序号游标或状态轮询。桌面只接受这一个反向操作，其他反向操作一律回 403，会话不断开。正向操作只保留 `browser.receipt`（读取写入 fence）和 `browser.reconcile`（记录已核实的结果）。原轮询宿主操作 `browser.host.grant/revoke/register/poll/reply/heartbeat/close` 已删除。

授权就是 ISCP 会话本身的授权。Endpoint 对每条消息都校验设备凭证、Grant 和 `authorization_revision`，因此没有单独的浏览器授权，也没有 15 分钟过期。设备凭证携带 `sparkclaw.workbench.v1`；操作表中的 `browser.control` 只是分类，不按 peer scope 校验。能否控制沿用现有开关：Gateway 的 `browser` 能力族，以及桌面的 `capabilities.browser`。binding 由两端各自从会话推导：`connection_epoch` 是 ISCP session ID，`runtime_generation` 是 `iscp_<session ID>`，`host_id` 是 Owner、Client、installation 和会话的哈希，`authorization_digest` 是 session ID 与授权修订的哈希。桌面拒绝任何自己推导不出的 binding。吊销设备或授权修订变化会结束会话，随即释放全部租约、取消进行中的调用，不确定的写入留在 fence 中。新会话（包括 Gateway 或 helper 重启后）会关闭旧会话的任务页租约。之后桌面用 `browser.receipt` 读取一次 fence，由事件触发，不定时。原有的“浏览器操作结果不确定”提示交给用户执行 `browser.reconcile`，不自动重放。

控制按需进行。`browser.status` 只检查本地状态：peer 会话已就绪、浏览器能力族已开启；会话恢复中时最多等待 10 秒，不发送任何命令。第一个工具调用才获取任务页，租约跟随任务：任务结束、释放会话或会话变化时释放。ISCP 租约不靠心跳续期。桌面给每条命令设 25 秒截止，保证自己的结果（写入为 `unknown`，读取为 `failed`）先于 30 秒的 ISCP 调用超时返回；稳定等待在页面内 15 秒内判定。结果体按转义后的 JSON 计不超过 56 KiB，使整个反向响应装进一条 64 KiB 消息。快照截掉末尾控件并标明截断，页面读取按编码字节截断，超过 39 KiB 的截图直接失败。反向调用本身返回 `outcome_unknown` 时，读取直接报错，可以重试；写入按原 command ID 和摘要进入 `unknown` fence，绝不重发。只有执行前的拒绝（没有会话，或桌面自己回 403/503）能证明写入未执行。

工具语义与 Controller 适配器一致。`browser.wait mode=stable_state` 在页面内判定：URL 和 `title\ntext` 摘要在静默期内保持不变，摘要算法与快照的 `content_digest` 相同。Gateway 按冻结目标的路由规则校验，必要时同源重绑定路由，最多两次。快照带 `owner_id`、`profile_id`、请求的 `presentation`、`provider_session_ref`、`previous_snapshot_id` 和 `repeated`；宿主用 `surface_visible` 报告页面实际是否可见。任务导航前 `browser.list_tabs` 不列出页面。`browser.focus` 只针对本任务租约内的页面，不改变用户正在查看的会话。

超出结果预算的截图、下载和导出走 P2。LAN 直连保留固定证书的 WebSocket 宿主及其授权、心跳和租约续期，不属于 ISCP 路径。桌面已有的 URL、cookie、登录态不能作为任意任务的默认权限。单纯重载页面不构成核对写入结果。受控页面访问外网是工具业务流量，桌面到 Gateway 的控制和截图上传仍只能走 ISCP。

### 6.3 其他工具

从现有 ToolHub typed registry 派生工具能力清单，逐个声明设置／凭据、对象传输、审批、事件和宿主依赖。适配层调用共享 runtime 与 Policy，不建第二套工具执行器，不单独放开任意 shell／URL／filesystem RPC。文本结果、大文件结果和外部副作用各自采用对应恢复规则。

至少分为纯读取工具、文件／文档工具、外部写工具、宿主工具四类验收。同类通过不代表全类开放：例如一个查询工具通过，不能证明邮件发送和文档生成可用。未配置的 provider 或没有可验证业务结果的工具持续关闭。

### 6.4 开放前验收

- **权限：**跨邮箱、旧 binding、未授权 browser host／tab、被禁止的工具，以及更换内容后的旧审批均拒绝；只读主体不能借工具执行获得写权限。
- **业务：**各声明支持的服务商真实同步一封邮件及附件；发送到受控测试邮箱并核对实际收件；浏览器在实际宿主页完成读取、截图、一次经批准的可逆写操作并核对页面结果；每个工具检查真实输出文件、数据或服务商回执。blocked／mock 不算正向通过。
- **恢复：**同步翻页、附件下载、browser command 回执和外部写响应丢失，客户端／Gateway 重启及授权撤销后均按原业务 ID 核对；明确展示无法判定的外部结果，不重复发送或执行。
- **传输：**在保留服务商／受控网站访问的前提下阻断 Gateway 业务入口；邮件、浏览器宿主连接、截图和工具结果无直连 HTTP／WS。按 provider／host／tool 开放对应入口。

## 7. P5：语音与实时音频

### 7.1 先录音转写，再实时流

P5a 增加 `speech.status/transcribe/cancel`：用户启动录音后，音频经 P2 上传至已授权转写任务，通过 P3 跟踪并返回实际 ASR 文本。麦克风授权同时检查 OS、可信工作台窗口和当前 connection capability；后台页面／普通浏览器 tab 不自动继承权限。转写进入草稿，不自动发送聊天。录音的最长时长、格式、体积和删除策略均明确配置。

P5b 增加 `audio.session.open/control/close`、带序号与时间戳的 audio frame，以及 `speech.partial/final` 事件。协商 codec、采样率、声道、frame duration、窗口、最大缓冲、空闲超时和 session deadline；控制、音频和大文件分别有容量预算。partial 使用 revision 替换，final 是同一 ASR 会话的权威结果，不追加出重复文本。

当前 pinned reference Relay 是队列 drain 后关闭、适配器约一秒后再轮询的实现。P2 的容量改进和既有文本验收均不能自动证明持续低延迟、双向流或公平调度可用。P5b 前必须按第 2.5 节的在线兼容约束，在本地 Docker 中验证或实现持续收发、背压和优先级，记录 SDK／Relay 版本及变更；验证失败则实时入口继续关闭，不能私接 Gateway WebSocket。P5a 不受实时流验收阻塞。

### 7.2 音频中断与恢复

文件传输追求可靠补齐；实时播放帧有时间有效性，迟到帧应丢弃。ASR 输入如果出现不可补齐的缺口，必须明确停止／降级该录音，不能把缺失音频当作完整语句。断线立即停止采集并释放设备，不自动重新打开麦克风；只核对已结束 session 的 final。新录音需要用户重新启动，旧 session ID 和音频帧不能混入新会话。

现有 WebChat 语音的 HTTP batch fallback 不能直接复用到 ISCP 模式。只有 P5a 已验收、完整录音确实保存且用户已知晓该恢复行为时，才可对同一次录音经 ISCP 做一次文件转写；它须标记为录音转写，不能称实时恢复。录音不完整则清楚说明，不生成冒充完整的 final。转写 operation 和草稿插入均幂等，恢复不能再次提交聊天。

P5c 的 TTS 播放／双向音频另设 capability，先确认实际 provider 支持，再验证首包、播放、打断和旧帧清理；不因 ASR 通过就宣称已支持语音对话。业务许可、OS 音频许可和可见的录音／播放状态保持一致。音频内容不进入 Relay 日志，临时音频按披露的保留期清理。

### 7.3 开放前验收

- **权限：**OS 拒绝、非可信窗口、没有 speech scope、撤销中的录音、跨 session 音频注入均拒绝；停止或断线后物理麦克风指示关闭。
- **业务：**真实麦克风与真实 ASR 在停止前产生 partial，停止后得到同会话 final；固定语料记录准确性、长录音、噪声和语言覆盖。P5a 单独验证完整录音实际转写；P5c 单独检查实际扬声器播放与打断，不以收包计数代替听到声音。
- **恢复：**录音／finish／final 丢响应、Grant 续签、抖动、慢消费、网络中断及系统休眠均有明确收敛；不自动重新录音，不播放过期帧，不重复插入 final 或发送聊天。
- **传输：**禁用 Gateway speech HTTP／WS、远端音频 URL 后验证全链路，统计音频各方向字节；零旁路后才分别开启录音、实时 ASR 和播放／双向能力。

实时初始验收目标（待在实施前按目标设备冻结）：录音中首个 partial 的 p95 ≤ 2 秒、finish 到 final 的 p95 ≤ 3 秒、待确认音频目标 ≤ 2 秒且硬上限 5 秒、停止／取消到本地采集与播放停止 ≤ 300 毫秒。必须记录语料、设备、模型、网络和至少 30 次正常样本；超限按失败／显式降级处理，不能扩大无界缓冲。故障样本单独报告恢复时间，不混入正常延迟统计。TTS／双向语音还须单独冻结端到端播放与打断指标。

## 8. 代码落点与交付包

| 位置 | 计划变更 |
|---|---|
| `services/gateway/internal/iscpworkbench` | v2 operation registry、协商、typed 错误、分块／窗口、流复用和会话恢复；保持与业务解耦 |
| `services/gateway/internal/iscpbridge`、`internal/iscplocalissuer`、`cmd/iscp-workbench` | 复用 SDK 身份；实现长期授权、短期 Grant 续签与删除后的撤销一致性；扩展有界 helper IPC 及脱敏诊断 |
| `services/gateway/internal/gateway/workbench_iscp.go` | 显式 operation → 现有 domain service 的适配与逐请求权限；不得成为通用 HTTP proxy |
| `services/gateway/internal/execution` 及各 domain repository | 引用对象、业务幂等、最小审批等待记录及重启终结、outbox／快照和外部结果核对；同步三种 store 实现 |
| `docker/images/iscp-relay-local.Dockerfile`、`scripts/lib/iscp-docker-lab.mjs` 及兼容性夹具 | 固定本地 Relay 改动／版本，验证吞吐和在线协议兼容，不混淆隔离兼容证据与在线部署验收 |
| `apps/desktop/src/main/iscp-transport.mjs`、`desktop-auth.mjs` | 能力投影、调度、恢复状态和严格的 transport 选择 |
| `apps/desktop/src/main/client-store.mjs`、`execution-client.mjs` | transfer checkpoint、文件提交日志、事件投影／游标、原 request 结果恢复 |
| `apps/desktop/src/main/mail-sync-*.mjs`、浏览器宿主与权限模块 | 复用邮件缓存及宿主授权；替换其 Gateway 网络入口并补齐音频权限 |
| `apps/webchat/src/desktop/LocalWorkbench.tsx` 与共享组件 | 从统一 capability 投影逐项开放入口，展示失败／恢复／未知结果，删除已替代的硬编码限制 |

每阶段提交一套 operation／scope／错误清单、版本与存储迁移方案、客户端及服务端实现、正常和故障回放用例、原生 UI 验收记录。迁移需保留既有本地历史和原 request 追踪；回退前关闭新增能力，不让旧代码读取不兼容状态，更不能借回退把连接切成 HTTP。

## 9. 统一验收记录与发布规则

每个 capability 的记录必须列出：客户端源码／包 hash、helper／SDK／Relay／Gateway 版本、profile、脱敏主体与权限、业务 operation／request ID、预期结果与实际结果、持久状态／文件 hash／服务商回执、故障注入点、恢复后状态、业务执行次数、各进程旁路尝试数和 UI 门禁结果。凭据和正文不写入公开验收日志。

| 门禁 | 必须达到的证据 | 未通过时 |
|---|---|---|
| G1 权限 | 合法请求真实成功；长期授权不自动到期；无有效 Grant、授权已删除及越权恢复被拒绝 | 对应能力关闭 |
| G2 实际业务 | 原生 SparkX 经本地 Docker Relay 到真实 Gateway，持久结果／外部实际结果可核查 | mock 或隔离测试只能记为前置证据 |
| G3 断线恢复 | 提交前后、持久化前后、重启／续签／撤销的状态收敛；无重复副作用 | 不开放 UI，保留可诊断状态 |
| G4 无 HTTP 回退 | 业务地址阻断后正向成功；Relay 故障无旁路尝试；所有进程观测为零 | 整个对应能力判失败 |

先进行契约及故障注入测试，再运行独立 Docker Relay 集成，最后完成已安装原生 SparkX 的正向业务验收。default file backend 必测；新增 store 契约覆盖全部后端。测试候选能力可由受控测试配置开启，但面向用户的发布开关只有 G1–G4 全通过才能开启，不能把测试开关随包默认发布。

初始所有 P1–P5 新能力均为 `planned`。后续逐项记录 `implemented → isolated_verified → native_verified → enabled`，回归失败立即降为不可用并保留数据。停用／撤销后的任务按既有业务状态核对，禁止偷偷重发或切换传输。此前文本问题在相关发布门禁中若复现，仍属于未通过，不能被本文的路线规划豁免。

## 9.1 首批实施记录，2026-10-09

本批实现前置修复和部分 P1，不代表 P1 完成，也不开放新的业务界面。

| 范围 | 已实现及隔离证据 | 发布前仍需完成 |
|---|---|---|
| 长期授权 | Issuer 状态 v2、明确永久策略、helper profile 固定策略、签名且绑定设备证明的状态、有限 Grant 和撤销栅栏；控制时钟跨两年、重启及截短 Grant 迁移测试通过 | 产品授权管理、删除操作回执／离线核对、显式重新授权、已安装两端迁移 |
| 文本恢复 | 明确未发出的准入保留原草稿；上传暂存先于提交；短 Grant 到期重试；lookup 413 持久为 `delivery_too_large` 并显示说明 | 原生回归验收；未启用分块或新增文件操作 |
| 审批关闭 | 最小审批记录持久化、决定落盘后才继续、`gateway_restarted_awaiting_approval` 终态；先前已批准操作的副作用保留 `unknown` 和回执 | P3 传输操作、事件、审批界面继续关闭 |
| 撤销 | 分发／交付前验证最新 issuer 状态、取消执行中请求、同锁 Client 准入栅栏、持久保留原请求终态 | 通用工具副作用、订阅和对象交付随各阶段分别验收 |

新建 lab 使用 `-authorize-renewal -authorization-hours 0`，两端 helper profile 固定 `authorization_lifetime: until_revoked`。旧 v1 有限期授权仍可读取，服务启动不会静默迁移。显式迁移保留当前已签名 Grant 的 TTL，包括旧授权末期被截短的 Grant；已撤销记录拒绝迁移。续签回执保留到对应 Grant 到期后七天，清理后过期证明不能再次签发 Grant。Issuer CLI 的 `-revoke-renewal` 保留持久撤销标记，且只推进一次版本。

私有 issuer 路由 `/v1/authorization-status` 绑定新设备证明、请求摘要及固定 issuer 签名；包括撤销后也只返回授权状态，不是设计中的删除操作回执 API。未签名错误不能永久撤销授权。续签与状态请求分别退避。当前状态验证失败时暂停新业务分发／交付；后台长期授权检查的间隔至多十秒，另加请求耗时或状态端点退避。这是保守的本地文本实现，不声称已实现所有未来工具的原子撤销。

Execution 控制存储从 v2 迁移到 v3。**旧二进制不能读取 v3。** 回退不能丢弃账本或恢复旧请求栅栏，须使用兼容读取器／迁移方案。Issuer 状态 v2 同样要求新版 issuer。这两项存储变化不修改上游 Grant、Relay envelope 或严格的 v1 操作 manifest；本批未修改本地 Relay 源码或 SDK 依赖。

验证：授权／execution／Gateway 定向 race；桌面 158 项；WebChat 220 项及生产构建；本地 lab 六项，包含真实固定版本 Docker Relay、实际 Gateway 执行、helper 重连和零 Gateway 直连 HTTP 调用。Docker 模型明确为 mock。控制时钟的永久授权及注入网络的撤销测试不是真实两年持续运行、原生应用验收或在线 Relay 验收。隔离 Linux 全量 Go 检查及 Go build/vet 通过；macOS 基线中缺少 `/dev/shm` 和路径符号链接导致的失败由 Linux 环境验证覆盖。

以上是首批检查点，9.2 节取代其待实现清单。未升级已安装 SparkX 或运行中的部署。配置及祖先锚点均未找到 InfiniCenter，因此未修改跨项目契约或中枢状态。

## 9.2 全阶段实现与验收，2026-10-09

本节为首个全阶段实现检查点。浏览器、授权删除与附件发送的后续验收状态以 9.3 节为准。

P1–P5 复用既有领域服务，没有另造执行器，也没有任意 HTTP 隧道。唯一操作清单为 `services/gateway/internal/iscpworkbench/operations.json`，用 `node scripts/sync-iscp-operations.mjs --check` 检查桌面投影。两端私有 helper 配置必须明确选择 `["sparkclaw.workbench.transport.v2", "sparkclaw.workbench.transport.v1"]`。已认证的 v2 ISCP 会话与正常连接同等可信：协商档位内的全部操作均可使用，签名授权 scopes 和 `qualified_capabilities` 都不再收窄权限；运行时只检查认证、授权有效及版本未变。`qualified_capabilities` 现在仅用于与旧节点协商 `execution.progress`。旧配置、原 Grant 接入新 responder 时仍严格保留 v1 九操作。

| 阶段 | 已实现 | 证据及仍需区分的验收 |
|---|---|---|
| P1 | 绑定会话且有到期时间的能力清单、签名精确权限、当前设备永久授权、设备证明绑定的删除与回执查询、显式重新授权、Owner／连接器／凭证 CAS、加密修改回执、通知水位 | 真实 issuer／加密链路／默认 file Gateway 测试；原生设置界面保存与读回、Keychain；未配置真实 provider 的凭证不声称可用性验收 |
| P2 | 共用私有对象存储、8 KiB 分块与两份额度、hash、持久检查点续传、配额与清理、执行输入输出、大型 typed JSON | 真实 Docker Relay 8／64 MiB 容量实测；半途签名 Grant 到期并续期后继续原传输；原生文件上传／执行结果／ACK；修改版与未修改参考 Relay 兼容 |
| P3 | 持久审批版本／摘要／决策回执、重启终结、持久有界事件窗口、加密游标与 outbox、SQLite 投影和游标提交后 ACK、缺口重建 | 审批／拒绝／重放／重启／丢响应测试；真实受控文档读写及产物；三后端事件窗口、epoch、丢 ACK 与保留期缺口 |
| P4 | 后端权威邮件缓存／附件读取／版本化草稿、明确发送确认与结果核对；既有 Browser Broker 的 ISCP poll；已认证会话可使用文件和全部已注册 ToolHub 工具（不再看授权 scopes；需审批的工具只要求协商档位包含 `approvals.decide` 操作），传入共用 ToolHub／Policy | 真实文档工具、受控邮件接收端与持久回执、原生 Chromium 读取／填写／点击／截图与丢失写回执栅栏。真实邮件 provider 和浏览器展示配置分别验收。现有邮件 provider 不支持发送附件清单，因此附件发送明确保持不可用 |
| P5 | 录音 WAV 对象、持久请求回执与取消；有界 PCM 帧、provider ACK、partial／final／cancel 与撤销取消 | 受控 provider 协议测试；真实麦克风／语料／延迟依赖该部署配置 ASR。现有系统无回放／双向 provider，明确返回 `provider_unsupported` 并保持关闭 |

删除永久授权走 helper `authorization_delete`／`authorization_delete_receipt` 控制 IPC，用原设备 PoP 访问固定 issuer；Relay／Grant 不可用后仍可核对。`authorizations.list` 只返回当前设备的新鲜签名授权，Gateway 无权冒充设备删除；通用 `authorizations.delete` 返回 `device_authorization_control_required`。桌面先持久化原删除 ID 与预期 revision。重新授权需要 issuer 操作员明确执行 `-reauthorize-permanent -expected-revision … -operation-id … -authorization-scopes … -grant-file …`，两端导入新 Grant，再由用户点击“检查新安装的授权”。续期和重启均不能扩大 scopes 或恢复删除的授权。

本机 Docker Relay 实测（每个尺寸各上传／下载一次，控制请求全程采样）：

| 内容大小 | 上传 | 下载 | 控制请求 p95 |
|---|---:|---:|---:|
| 8 MiB | 38.63 秒 | 44.57 秒 | 两种尺寸全程 41.49 毫秒 |
| 64 MiB | 353.40 秒 | 403.58 秒 | 同一控制请求样本序列 |

两个下载文件的 SHA-256 均与输入相同。事先固定门槛为 8 MiB 每方向 90 秒、64 MiB 每方向 600 秒、控制 p95 2,000 毫秒。首轮 64 MiB 暴露五分钟后未派发能力刷新 worker 的缺陷；已补真实经过到期时间的回归测试并完整重跑通过，没有放宽门槛。原生设置／文件／事件／重连 fixture 的 Chromium NetLog 与 HTTP／WS 阻断记录中，直连业务尝试数均为 0。

验证：Linux Go 65 个有测试的包通过（另六个包无测试），Go build／vet、针对性 race、真实 PostgreSQL 18 CAS／事件窗口／重新连接测试、Desktop 186 项、WebChat 227 项与构建、两个生成契约检查、110 份双语文档镜像检查通过。原生应用使用 Electron 44.4.3／Chromium 152.0.7977.130。Mac arm64 未签名候选 ZIP 已构建，未覆盖现有安装，SHA-256 为 `f9de06ab7f5b8bfa4d272b27feb8ba795d407f61127dfdbdb046f337b974aff1`。原生业务测试仍受其明确标注的受控模型／provider 范围限制。

独立 Browser Host 原生 fixture 使用真实 `WebContentsView`、生产 Broker 和适配器，通过固定 issuer／本地 Relay 加密轮询宿主。受控页面读取、填写和截图成功，PNG 为 18,609 字节；实际点击生效后丢失回执，两端账本各保留一条 `unknown`，重复该命令被拒绝，点击计数仍为一。Gateway HTTP 直连和 Host WebSocket 尝试均为零。macOS fixture 明确激活应用／Dock，并关闭窗口遮挡和 renderer 后台节流，使合成器能产生帧。这只验证该前台 fixture 配置，不代表生产应用默认后台设置的截图行为已经验收。[机器可读验收摘要](../../../docs/reports/evidence/iscp-expansion-2026-10-09.json) 同时保留这些限制与源码／产物 hash。

存储与恢复：执行控制 v3、issuer 状态 v2、桌面 SQLite v8（v6／v7 迁移保留本机历史）。旧程序不得打开新版账本。对象和执行结果保留 24 小时，未完成上传一小时过期。领域回执使用加密有界账本（65,536 条／512 MiB），在产生副作用前预留结果空间。普通文件／邮件附件最大 64 MiB，执行输入／结果 8 MiB，执行上下文 1 MiB，单任务暂存 32 MiB。录音受实际 ASR 上传配置与 25 MiB 上限共同约束。原生截图保留 64 KiB capture、96 KiB reply JSON 限制。能力清单公布实际业务上限，不把普通文件容量当成所有领域容量。撤销后后续交付在授权检查处被拒绝；磁盘对象按有界清理器的 TTL 清除。

本地 Relay 优化通过 `prepare-expansion --capacity-relay` 明确启用。构建器复制 checksum 锁定的 ISCP `v0.2.0-rc.1` 到私有 lab，记录修改前后源码及二进制 hash，只调整 local-lab 调度与速率；不修改模块缓存、SDK、PoP、注册、envelope、路由或 message／drained 帧。流连接检测关闭的 peer，避免废弃连接吃掉后续消息。未修改的参考 Relay 已通过 v2 设置／分块／重连和严格 v1 检查。这是隔离协议兼容证据，未测试或改动在线部署。

复现命令（路径必须为独立的私有测试目录，不得指向现有部署）：

```sh
node scripts/build-iscp-helper.mjs
node scripts/iscp-local-lab.mjs prepare-expansion --input /private/path/input.json --directory /private/path/lab --capacity-relay
node scripts/iscp-local-lab.mjs up --directory /private/path/lab
node scripts/iscp-expansion-capacity.mjs /private/path/lab
node scripts/iscp-expansion-compatibility.mjs /private/path/reference-lab
SPARKCLAW_ISCP_NATIVE_LAB=/private/tmp/native-lab node_modules/.bin/electron scripts/iscp-native-expansion-fixture.mjs
node apps/desktop/test/run-host-iscp-native-qualification.mjs /private/tmp/browser-host-lab
```

兼容测试单独准备不带优化的 `prepare-expansion` lab；原生界面另用全新 capacity lab。Browser Host runner 需要自己的已准备 capacity lab，且 lab Gateway 处于停止状态；它自行启动真实 Gateway 测试进程，固定证书的 HTTPS 监听只提供受控页面与测试驱动路由。一个 Client 绑定一个持久 installation，不得让互不相关的桌面 Store 并发共用 lab。原生工作台 fixture 导入真实应用入口，操作设置界面和沙盒 IPC，保存截图与 Chromium NetLog，在 Gateway 业务端口不发布的条件下检查执行交付；还会阻断原生直连 HTTP／WS，暂停 Relay 后验证重连不会重新提交。该 fixture 明确使用 mock 模型，不代表真实模型语义、邮件 provider 或麦克风识别验收。测试候选开关不是生产发布开关。

发布状态：实现代码与隔离候选可用于最后验收。真实邮件／ASR provider、部署实际使用的浏览器展示配置及逐个受控工具必须有各自正向业务证据才能在生产开放。不支持的邮件附件发送及 TTS／双向语音保持关闭，音频不会冒充 ASR 或回退 HTTP。现有安装、远端部署与在线 Relay 保持原状。配置锚点仍无 InfiniCenter，因此不声称中枢批准，也未改动共用上游协议。

## 9.3 非语音补充验收与仅限 workspace 的附件，2026-10-09

用户明确暂缓 ASR 与 TTS 验收，其既有 provider 开放条件保持不变；普通回归测试通过不代表麦克风识别、播放或双向语音验收。其余非语音实现与本地验收补充结果见[机器可读证据](../../../docs/reports/evidence/iscp-workspace-mail-2026-10-09.json)。

**数据边界纠正：**workspace 指发起请求的 SparkX 安装在桌面宿主机上的工作台数据，沿用[收敛设计](workbench-runtime-convergence-design.md)的既有定义，并非 Gateway Owner workspace。此前基于 Gateway 路径的实现及其附件验收证据已被替代；这是实现理解错误，不是用户新提出的数据边界。

邮件编辑器从 `<userData>/workbench/files` 已归属于当前作用域的本地文件中选择文件 ID。主进程经 ClientStore 解析 ID、校验登记的文件名／大小／哈希，再使用既有加密 ISCP 对象传输提交字节。拒绝任意路径、未归属文件、符号链接、硬链接和非常规文件。最多五个文件、合计 10 MiB。保存的草稿包含本地文件 ID、已校验的对象引用、名称、大小与 SHA-256。确认绑定该保存版本及清单，主进程发送前再次核验本机文件；文件变化、删除或不可用时必须显式重新选择、保存并审阅。存在结果未知的发送时，先核对原回执，不再次读取或上传本机文件。

Gateway 只接受当前 deployment、Owner、Client、installation 与授权 revision 绑定且已经完整提交的 `mail_send_attachment` 对象，并要求明确的 `files.read` 权限。元数据以对象存储实际记录为准，绝不按源文件路径读取。对象保留最多 24 小时的绝对到期限制；到期、释放或绑定变化都不能回退读取 Gateway 文件。永久授权不延长临时文件的保留期。

Gateway 将已校验的传输字节冻结到私有发送目录，仅供 provider 运行时使用；此临时副本不授予读取 Gateway workspace 源文件的权限。应用运行时校验冻结副本，使用内存字节、有界且脱敏的分块和浏览器 File／DataTransfer 文件输入路径上传，不把路径交给浏览器重新读取。派发前复核控件归属与哈希，点击发送前再次核对附件清单；缺失、额外、上传中或失败的附件均阻止发送。临时副本有数量限制，完成或重启后清理。结果未知时保留原 invocation 与持久防重发记录，核对不会再次上传或发送。回执身份排除一次性的暂存路径，但保留文件名、大小和哈希。旧的无附件草稿继续兼容。

应用运行时使用基于固定 `.11` bundle 的显式本地 App-CLI `.12` 增量。`vendor/app-cli/workspace-mail-attachments.patch` 可直接评审；`python3 scripts/build-workspace-mail-release.py --check` 可重复构建 runtime、Python wheel 和配套 release 元数据。元数据分别记录上游原始 commit 与本地补丁摘要。Runtime protocol 2.0、Host protocol 1.0 不变；安装器继续拒绝混用版本及文件篡改，整套回滚保留持久账本。这不是上游 App-CLI 发布，也未变更跨项目契约。

最终 10 MiB 上传使用已安装 binding、真实 Controller／CLI 和独立 Electron adapter：228 块、123.24 秒，低于未放宽的 180 秒门槛；接收端 SHA-256 一致，期间完成 12 次正常 lease 续期。每条代码封装小于 64 KiB，45 KiB 数据块执行前登记为需脱敏的内容。此容量 fixture 验证既有应用上传通道，不代表生产 ISCP 路由。macOS 的 legacy 进程回收器仍只支持 Linux；fixture 单独核实 CLI 已退出并清理自己创建的进程。Linux Controller 测试覆盖该平台的归属与进程清理路径。

真实 SparkX renderer／main／preload → 加密 ISCP → Linux Gateway → 受控邮件接收端已通过文件变化拒绝、保存后附件审阅、精确字节接收、丢回执核对和单 invocation 只生效一次。原生直连业务 HTTP／WS 尝试与 Chromium 业务 URL 事件均为零。真实 PostgreSQL 已通过快照持久化、版本冲突和未知发送防重放。独立真实 Chromium 测试覆盖 provider 形态控件、路径替换、哈希期间移动输入控件及发送前附件复核。这些受控页面与接收端**不代表 Gmail、Outlook 或 QQ 邮箱真实页面及投递验收**；最后一项需要已登录的测试账号、收件地址，以及对具体测试邮件的明确发送授权。依赖 provider 的功能在该项通过前仍各自关闭。

生产 Browser Host 入口已在不增加 compositor flags 的条件下通过七种截图状态：从未选中的页面、前台、窗口被遮挡、窗口隐藏、窗口恢复、切换其他会话及恢复原会话。从未呈现的视图使用固定视口、有界 Chromium capture，不改变焦点或会话选择，并保留撤销／期限检查和 debugger 清理。原生读取、填写、点击及点击回执丢失后的防重放通过，实际点击次数为一。

永久授权删除也已走真实设置界面：停止 Relay 并重启 issuer 与桌面应用后，仍恢复同一份签名删除回执，业务请求继续被拒绝。等待审批时重启终结沿用此前真实进程 SIGKILL 与持久账本重开的验收证据。本次未升级现有安装、远端服务或在线 Relay。配置锚点仍无 InfiniCenter，不声称中枢批准。供用户最后验收的候选包、准确检查数量与哈希记录于上述证据文件。

纠正前的历史检查：Go 65 个测试包、build／vet 和定向 race；Desktop 193 项；WebChat 237 项与生产构建；Linux Controller 142 项（一个无关的下载 opt-in fixture 跳过）；附件专项 23 项，其中七项使用真实 Chromium；配套 release 的安装／重复构建／回滚；110 份双语文档镜像。原邮件 fixture 将源文件放在 Gateway，不能据此认定桌面本机数据边界通过。独立容量重现命令为 `SPARKCLAW_MAIL_CAPACITY_TEST=1 node tools/browser-controller/test/qualify-workspace-mail-capacity.mjs`。

## 9.4 桌面本机附件边界纠正，2026-10-09

原生验收 fixture 现在将桌面用户数据建在所有 Gateway Docker 挂载范围之外，同时在 Gateway 放置内容不同的同名干扰文件。测试导入生产 SparkX main／preload／renderer，选择已归属的本地文件 ID，验证加密传输、接收字节一致、本机文件损坏后拒发，以及删除本机源文件后仍可核对原发送回执；另覆盖 10 MiB 对象传输上限。邮件保存／发送在桌面和 ISCP 各层统一使用有界 180 秒期限，其他 RPC 期限不变。此受控验收不包含真实 provider 投递及 ASR／TTS。结果见[纠正后的证据](../../../docs/reports/evidence/iscp-desktop-mail-boundary-2026-10-09.json)。

集成代码通过 Linux Go 65 个测试包、build／vet、定向 race、真实 PostgreSQL 清单／CAS／重启验证、Desktop 216 项、WebChat 239 项与生产构建、Linux 本机文件边界 27 项及 110 份双语镜像检查。原生邮件六项边界与恢复检查通过，受控接收端三次发送各生效一次、一次原回执核对。10 MiB 本机文件传输并保存供审阅耗时 43.727 秒，接收字节与哈希一致。Gateway 未挂载桌面数据目录，原生直连业务 HTTP／WS 尝试和 Chromium 业务 URL 事件均为零。首轮原生测试发现的本机错误码映射缺陷已修正，并通过整轮重跑。

## 9.5 ISCP 邮箱服务商配置，2026-10-09

固定 v2 注册表新增 `mail.providers.list`、`update`、`check` 和 `login`，复用后端既有 provider 业务服务。列表要求 `mail.read`；更新配置和检查登录态要求 `mail.read` 与 `settings.write`；打开登录浏览器另需 `browser.login`。请求准入、能力报告和持久回执读取使用同一权限检查。更新仅接受启用／默认选项与预期版本，收取绑定属于独立领域。

独立的 `mail_settings` 能力仅在当前能力报告通过资格与权限检查时，在“连接”页挂载邮箱控件；无需先绑定邮箱，也不因此开放发送。登录明确打开后端专用浏览器，打开页面不代表登录探测通过。变更复用持久回执，丢失或不确定的登录结果即使重启也不能重复开页，独立的登录态检查仍可使用。桌面收到明确的未知结果响应时也保留原变更 fence。

新增操作要求桌面／helper／后端版本匹配，并逐项配置四个 operation 的资格；Relay 封装及 v1 保持不变。加密 issuer／transport、权限、回执／重启及界面测试属于隔离实现证据，不代表已部署、真实 provider 登录、邮件投递或 ASR／TTS 验收。

## 9.6 已安装桌面端与 work2 联调，2026-10-09

候选包已安装到 Mac，work2 的现有 Gateway、WebChat 和邮箱登录台已升级，
并保留可恢复备份。数据库、模型、TLS、部署、Owner、Client 及桌面安装标识
均保留。参见[已安装环境证据](../../../docs/reports/evidence/iscp-work2-native-2026-10-09.json)
及[邮箱读取证据](../../../docs/reports/evidence/mail-provider-live-read-2026-10-09.json)。
前文的部署状态属于历史检查点。

真实 SparkX 界面分别通过 ISCP 与直连 HTTPS 完成模型任务，并读取同一个桌面
导入文件。三个请求的输入、结果摘要及持久交付 ACK 在桌面与 work2 一致。
切换传输方式后，六个对话、九个已交付任务及本机文件保留。直连使用 work2
现有 HTTPS 入口；本 Mac 无法访问其私网地址，同网段 LAN 连通性仍未实测。

两种连接方式都能保存并审阅 QQ 和 Outlook 草稿，附件从 ClientStore 选择，158 字节大小
和界面指纹均与本机原文件一致。Gateway 没有挂载桌面源目录。邮件草稿和回执
仍以服务端为准。用户已批准四封准备好的合成自投测试邮件。此检查点仍在修复真实附件控件和核实原任务回执；后续真实发送结果见 9.7 节。

原生联调修复了浏览器面板取整越界 1 像素、能力刷新失败丢失未保存编辑，以及
页面导航销毁上下文被误判为租约撤销的问题。已安装浏览器通过默认宽度、加宽
及关闭重开检查。暂停本地 Relay 50 秒后，未保存邮件和附件选择保留，业务操作
禁用；恢复后没有自动保存或发送。撤销、锁定及身份变化仍清空编辑器。浏览器
测试另覆盖 24 种布局、渲染器重载及真实越界拒绝。能力刷新仅对本地明确未发出
的容量不足错误进行四次有界重试，并要求会话及报告仍有效；独立定时器负责到期
关闭能力。新增 12 项回归、桌面全量 236 项通过，原生跨刷新周期观察中邮箱和
草稿操作持续可用。ISCP 模式的 Chromium NetLog 无业务 HTTP/WS URL 事件，该范围不包含独立 Go helper 的套接字。

邮箱运行时已成套升级到 App-CLI `.15`。升级前停止 Gateway，完整备份并验证
PostgreSQL、邮件及执行状态、浏览器配置、版本指针和服务配置。QQ 历史原文
保留已验证的收件时间，在两秒窗口内再次核对精确邮件及账户身份。新增 6 项回归
及 Linux Controller 163 项通过（8 项真实 Chromium opt-in 测试跳过）；可复现
构建、成套安装、篡改及混版本拒绝、回滚、状态与 epoch 保留检查通过。Reader
及 Go 投影字节未变，故沿用 Gateway 镜像及 r10 Reader generation。后端重启
后桌面端自动恢复连接。

已安装的 `.15` 在限定历史日期内分别发现 QQ 11 封、Outlook 7 封候选，并各
下载一封原文（6,374 字节、10,423 字节），实际文件哈希一致，原有已读状态
保留。QQ 首次遇到导航上下文销毁且 effect=0，在常驻采集恢复后仅重试一次，
同 scope 和时间窗口读取通过。两封原文均无附件，收件附件处理仍单列验收。

最后的 Controller 清理修复也已部署。两个邮箱观察器确认就绪后，受控停机在
2.606 秒内退出，所有属主进程和 cgroup 清空，无超时或 SIGKILL；原取消错误
仍以退出码 1 保留，这证明了有界清理，不代表退出码为零。新增 6 项真实监听器
回归及 Linux Controller 169 项通过。修复前的 60 秒超时、旧日志无法证明唯一
执行路径的限制保留在[停机证据](../../../docs/reports/evidence/browser-controller-shutdown-2026-10-09.json)中。

长期授权为 revision 2，永久有效直至手动删除，开放 71 个已验证的非语音操作，
短期 Grant 自动续期。此验收环境需要 Docker Relay/Issuer 和通向 work2 的
SSH 反向桥接持续运行。固定 Issuer 映射端口修复了重启导致的路由失效，授权
未重建。在线 Relay 未修改，ASR/TTS 继续暂缓。配置锚点下未找到 InfiniCenter，
故不声明中枢验收完成。

## 9.7 真实邮件验收，2026-10-10

work2 已部署 `75418c75` 的 Gateway 与成套 App-CLI `.17`；SparkX 已安装
`1b22eddc`，另补齐直连 HTTPS 的发送结果核对时限。只有精确的 POST
draft/reconcile 请求放宽为 180 秒，普通读取仍为 30 秒，调用方提前取消仍有效，
真实 TLS 回归通过。浏览器 Reader 文件和策略未改变。详见
[真实发送证据](../../../docs/reports/evidence/mail-provider-send-2026-10-10.json)。

QQ 已通过直连 HTTPS 与 ISCP 两种方式的完整链路：每次成功尝试仅原生确认一次，
取得服务商发送回执，采集独立的真实收件原文，并通过 SparkX 将附件复制到所选
本机对话。两份收件附件均为 158 字节，批准的 ClientStore 源文件、MIME 解码附件
和实际本机副本的哈希全部一致。本地已发送快照本身不作为送达证据。

Outlook 尚未通过。本次 `.17` 直连尝试停在附件菜单的原生点击步骤。显式核对
保留了原 invocation 和 task，保存绑定的 `not_sent` 回执，并将草稿恢复为
failed／版本 5。第一次核对在 Executor 中完成，但桌面收到结果未知；再次读取
同一任务结果后恢复。仅凭该界面文案不能证明 Controller 传输失败，后续 `.18`
相同序列已复现为入队时返回旧状态（见 9.8 节）。两次核对均没有新增发送。

固定空白撰写窗诊断已复现菜单问题：禁止指针事件的选项在原生点击尝试中被替换，
导致已标记节点脱离页面，未发生可信原生点击或文件选择器事件。菜单最初存在于
透明且不可交互的 Callout 中；有界观察随后看到它在原有五秒菜单期限附近变为
可交互。候选修复必须等待唯一、归属明确、真正可交互且稳定的选项后再绑定。
后续原生选择器及 input 校验见 9.8 节。详见
[诊断证据](../../../docs/reports/evidence/outlook-native-menu-diagnostic-2026-10-10.json)。

较早的 `.16` ISCP 尝试缺少充分的持久负向证明，继续保留为 unknown，不自动
重试。已另存一份补充草稿，但尚未批准或发送。ASR/TTS 与物理同子网局域网
验收仍不计入这些结果。

## 9.8. Outlook 菜单修复已部署（2026-10-10）

SparkX 与 work2 现使用源码 `b14531f7` 和 App-CLI `.18`，运行时摘要为
`7140a8bcc7d7d1d3bf52aa12971d8c4ae0f7db94b0eb07d5e422f8a826d89040`。
仅 Outlook 共享附件菜单的就绪预算调整为十五秒，绑定前必须证明唯一、归属
明确、可交互的选项已稳定 150 毫秒。隐藏祖先、歧义选项、绑定后节点替换以及
外来 input 激活均被拒绝。未引入强制点击或全局浏览器参数；Reader、Bridge、
策略及界面字节保持不变。

work2 最终空白撰写窗检查使用候选 DOM 和真实局部预算，配合已安装 Host／CLI，
没有诊断额外预等待或 hover。一次可信点击打开一个选择器，并绑定精确的原始
input 及父节点；资源清理和预约释放通过。未上传或发送任何邮件。空选择器
刻意未 ACK，因此 Host 后置检查仍按预期拒绝；该结果与选择器观察成功分别保留。
成套构建／安装／回退检查、210 项 Linux Controller 及 46 项相关真实浏览器
测试通过。一个诊断 RPC 超时经调整后单项重跑通过，产品字节未变。

首次升级停机时，生产 QQ 页面已关闭导致 `tab-list` 失败并留下 Host 清理栅栏。
所有原进程均已退出。按文档中的操作者恢复流程重启专用浏览器，原生 Bridge
确认活跃和遗留任务页均为零后，仅归档 Host 栅栏及已退出会话的证据，未改动
持久授权、Executor 账本或发送日志。随后重新完成数据库／浏览器配置成套备份
并部署；Gateway 和三项服务均健康，无清理栅栏。这里记录的是恢复，并未宣称
修复该停机原因。

已批准的 Outlook 直连草稿重新核对为版本 6，并在该版本上提交一次。菜单步骤通过，但附件上传校验失败，
没有取得发送成功回执。原任务已正式核对为 `not_sent`，草稿恢复为 failed／版本 9。
与 `.17` 相同，第一次返回结果未知，第二次读取同一任务后恢复。独立真实 CLI／
socket 测试已复现原因：核对入队时先返回旧的 uncertain 终态，调用方因此在新
结果产生前停止等待。候选在准入时发布 pending，同时保留原尝试以及重启／取消
栅栏；其余回归及附件校验正在完成，发送及入站字节验收仍待完成。旧 `.16` ISCP unknown 记录继续保留，另存的补测草稿
尚未批准或发送。当前明细见
[邮件证据](../../../docs/reports/evidence/mail-provider-send-2026-10-10.json)。

## 9.9. Outlook 上传与真实发送验收（2026-10-10）

已安装 SparkX 与 work2 使用 `6fd124dc`，配套 App-CLI `.19`
（`4731f4c4b164501590b68ca0e6a0a213b36968bc98c6da72749c7c6095ea5e1e`）。
切换前完成 PostgreSQL、浏览器登录态和运行状态的配套备份。Reader、Bridge、
托管策略及桌面 UI 字节保持一致，服务健康。

Outlook 的实际问题是空无障碍提示被误判失败，同时新附件卡片没有旧附件标识。
仅排除实测的完全空提示；文本、子节点、错误类、辅助标签或描述引用仍拒绝。
新卡片必须同时匹配完整文件名、整数字节大小、完整“打开”摘要、原受控输入和
已验证字节清单，且没有进行中状态或额外卡片。最终检查仍执行两次相同 DOM
函数，但只嵌入一次，保留 Host 的 32 KiB 上限。最终候选适配器已在 work2
以同一 158 字节文件完成真实上传和最终复核，未点击发送，临时资源正常清理。
[上传证据](../../../docs/reports/evidence/outlook-native-upload-diagnostic-2026-10-10.json)
分别保留原失败、中间候选和最终字节的结果。

本版本还修复了状态核对入队后先返回旧结果的问题：接纳时先发布 pending，
保留原 invocation、effect、重启和取消保护。复现构建、配套安装/回退及投影
检查通过。Linux Controller 210 项通过，107 项为显式环境门控；相关真实
Chromium/CLI 70 项及 Python/socket/ledger 恢复 38 项全部通过且无跳过。

Outlook 直连 HTTPS 已通过真实发送、独立收件原文及原生 ClientStore 附件回存。
19,138 字节的原始 MIME 包含批准的收件人、正文和唯一附件；解码附件与本机
实际副本均匹配原桌面 158 字节文件哈希。QQ 保留此前双链路完整验收结果。
另行批准的 Outlook ISCP 替代邮件在实际发送前失败，已通过同一原任务及持久化
`not_sent` 证明正式恢复为 failed/版本 5。第一次核对被一个到期的并发 QQ
观察任务留下的 Host 清理围栏阻断。证明全部旧进程退出、浏览器任务页和遗留
任务页均为零后，仅归档并移除 Host 围栏及已退出的会话；恢复后的首次核对成功。
QQ 清理失败与 Outlook 动作超时的关联仍在调查，不能仅凭时间接近断言唯一因果。
旧 `.16` 未知记录继续保留。
各次回执及版本见[邮件证据](../../../docs/reports/evidence/mail-provider-send-2026-10-10.json)。

Controller 改为 `KillMode=mixed`，保留 60 秒停止期限和最终整组 SIGKILL 兜底。
4 项真实隔离 systemd 夹具通过。随后生产停机时，全部受控进程和进程组退出，
没有超时、SIGKILL 或清理围栏。退出码 1 如实保留，与此前资格验证的
“Executor 已停止时取消失败”路径一致；现场未记录精确异常，不能声称唯一原因。
清理脚本起初错误要求退出码必须为零，在独立证明资源释放后修正该验收条件。
临时邮件诊断环境已移除，全部服务恢复且重启计数为零，原生 ISCP 重连后
审核中的草稿内容保持一致。

新 Outlook 卡片目前仅资格验证整数字节显示；KB/MB 等未证明的表示仍默认拒绝。
通用 10 MiB 传输边界不等同于 Outlook 任意尺寸实测通过。直连使用 work2
既有公网固定证书 HTTPS 入口，物理同网段 LAN 仍未验证。ASR/TTS 继续暂缓。

## 9.10. 四组真实邮箱验收完成（2026-10-10）

已安装 SparkX 与 work2 现使用源码 `8045c110` 和配套 App-CLI `.20`
（`5c9876fcfec1b6e6602d01ffaab2ac7780ad7aa644c51ebf5f92e4e733a2a6fd`）。
已保留核验过的 PostgreSQL／浏览器配置／运行状态成对备份和旧桌面包。
桌面 UI、邮箱适配器、Reader 资源、绑定及 Python 业务源码字节与此前验收版本一致。

Host 修复将等待准入与已准入的页面权限分开：等待中的 watch 不会混入其他 Reader 的
租约、不再阻止 Reader 退租后保留有界 idle，也不能在准入失败时撤销其他活动权限。
取消、过期或 epoch 变化后的晚到准入会先收尾，再清理自有资源；原授权期限和清理保护
保持有效。三个基线回归能重现原缺陷；最终包通过 25 项 Host、Linux Controller 221 项
（107 项显式环境门控）、70 项真实 Chromium／CLI 附件和 38 项配对恢复测试，重建、投影、
安装及整套回退也通过。参见 [Host 证据](../../../docs/reports/evidence/browser-host-pending-admission-2026-10-10.json)
和[配套发布资格](../../../docs/reports/evidence/browser-host-pending-release-2026-10-10.json)。
这是对已复现竞态的修复，不据此倒推 `.19` Outlook 超时的唯一原因。

| 邮箱与链路 | 真实发送 | 独立收件原文 | 原生桌面附件落盘 |
| --- | --- | --- | --- |
| QQ 直连 HTTPS | `.17` 通过 | 通过 | 通过 |
| QQ ISCP | `.17` 通过 | 通过 | 通过 |
| Outlook 直连 HTTPS | `.19` 通过 | 通过 | 通过 |
| Outlook ISCP 已批准替代邮件 | `.20` 通过 | 通过 | 通过 |

替代邮件的前次尝试已通过正式流程证明 `not_sent`，本次保持用户批准的收件人、正文及
原桌面文件不变。原生复核版本 6 仅确认一次，同一替代草稿达到 sent／版本 8。
独立收件的 19,317 字节 MIME 匹配批准的收件人与正文，且只有一个附件；随后经原生 ISCP
复制到这台 Mac 的 ClientStore，磁盘实际字节与批准的 158 字节 SHA-256 一致。
旧 `.16` 未知草稿仍为版本 7，没有重发或清除。精确回执及所有历史尝试保留在
[邮箱证据](../../../docs/reports/evidence/mail-provider-send-2026-10-10.json)。

临时邮箱诊断日志已关闭。停止服务时，全部自有进程与 cgroup 在 3.342 秒内清理完成，
没有超时、SIGKILL 或清理保护；Controller 的退出状态 1 如实保留。随后全部服务恢复，
自动重启次数为零，Gateway 健康，两邮箱均报告 ready，原生 ISCP 在重启后同步成功。
桌面原安装标识和作用域保留，现有 6 个会话、9 个已交付任务、5 个已核验文件共 790 字节。
配对运行时及四份托管 Reader 检查通过，没有重新部署 Reader 策略，也没有改在线 Relay。

这些结果验收的是已批准的 158 字节邮件场景。此 Mac 无法路由 work2 私网地址，直连使用
既有固定证书 HTTPS 入口，因此尚未实测物理同网段 LAN。新版 Outlook 附件卡若显示 KB／MB
或其他未证明的大小格式，仍按失败关闭处理，不宣称任意大小真实 Outlook 附件已经通过。
ASR/TTS 继续暂缓；本地 ISCP 测试仍依赖现有本地 Relay 和 SSH 转发。配置的上级路径中仍
找不到 InfiniCenter，因此不宣称中枢验收或状态已更新。

## 9.11. 未完成事项与后续处理交接（2026-10-10）

本节按用户要求归档，作为后续继续处理的入口。本次只更新文档，实施与补验留待后续任务。
9.1–9.9 节是历史检查点，其中已被后续证据关闭的事项不再计入当前待办。
当前技术验收以 9.10 节和其引用的证据为准；以下事项分别标注功能缺口、环境待验收、
用户暂缓或后续跟进，不能统一解释为已完成，也不能把已通过的四组邮件重新列为失败。

### 9.11.1 继续工作时的基线

- 已安装 SparkX 与 work2 后端源码均为 `8045c110`，配套 App-CLI 为 `.20`；包含租约准入修复。
  验收记录提交 `df105cab` 已推送至 `infinimesh/main`。本节新增的文档提交不要求重装运行程序。
- QQ／Outlook 的直连 HTTPS 与 ISCP 四组已批准邮件均通过发送、独立收件原文及桌面附件落盘核验。
  Outlook ISCP 使用已单独批准的替代邮件；四组使用同一个 158 字节合成源文件。
- workspace 指发起请求的 SparkX 宿主机 `<userData>/workbench/files` 及 ClientStore 中登记的数据。
  所有业务逻辑由 SparkClaw 处理；Gateway 暂存目录不是附件源权限的依据，邮件服务数据仍由后端管理。
- 长期授权永久有效直到手动删除；短期 Grant 自动续期。等待审批时 Gateway 重启终结原任务。
  这两项及既有文件边界、恢复、浏览器修复已有证据，不是待重新设计的事项。
- 下次开始先核对实际安装哈希、后端版本、原任务状态和备份，再决定是否需要升级；不要依赖本文中的历史 PID 或临时 SSH 会话。

### 9.11.2 功能缺口、待补验与暂缓项

| 编号 | 状态与未完成范围 | 后续处理 | 完成标准 |
| --- | --- | --- | --- |
| F01 | **功能缺口／待补验：Outlook 非整数字节附件卡。** 当前仅证明整数字节显示的新版卡片；KB／MB 等格式按失败关闭。通用 10 MiB 传输通过不等于真实 Outlook 任意大小附件通过。 | 在后端邮箱适配器中定义可验证的单位、精度和舍入规则，保持原生 input 归属、文件清单、名称、大小与哈希绑定；补单位／边界／多附件／上传中／失败／额外卡片回归。再用本机工作区合成文件做原生补验。 | 被支持的格式在直连与 ISCP 上完成正向上传、发送回执、独立收件 MIME 和本机字节核验；无法证明的卡片继续拒绝。维持最多 5 个附件、合计 10 MiB 及桌面数据边界。新增真实邮件须有对应收件人、正文和附件的发送授权。 |
| F02 | **环境待验收：物理同网段 LAN。** 当前 Mac 无法路由 work2 私网地址，已完成的是现有固定证书公网 HTTPS 直连。 | 待桌面与目标后端处于可达的实际局域网后，记录地址、路由与 TLS／认证条件，经该 LAN 入口完成模型、桌面文件、执行回执／ACK、邮箱草稿与附件及断线恢复补验。 | 保留真实 LAN 路径及正向业务证据；身份和本机数据保留，断线不重复提交或发送。SSH 桥接、ISCP 或公网 HTTPS 的结果不能替代该项。新增真实发送沿用明确授权规则。 |
| F03 | **用户暂缓：ASR／TTS／双向语音。** 现有协议与受控测试不构成真实麦克风、识别、播放和打断验收；不支持的播放／双向 provider 仍关闭。 | 用户恢复该项后，确认目标设备、真实 provider 与语料；补齐缺少的播放／双向能力，并按第 7 节冻结延迟与缓冲指标，测试取消、续签、撤销、断线及权限。 | 每种实际支持的能力分别通过 G1–G4、原生音频正向结果和至少 30 次正常样本的延迟统计；不以普通回归或音频上传成功代替语音验收。 |

### 9.11.3 保留记录、诊断与发布跟进

| 编号 | 现状 | 后续处理与关闭条件 |
| --- | --- | --- |
| F04 | **保留／待有证据时核对：旧 Outlook `.16` ISCP 结果未知。** 草稿 `05e7cca5-b390-4762-ac1a-5a0430b715b5` 为 unknown／版本 7；原任务 `c654aa0e-e7de-49f7-9114-a702d320874a` 没有足够的持久未发送证明。 | 保留原草稿、账本和回执。仅在取得绑定原请求的可信发送／未发送证据后，走正式核对流程更新状态；查不到收件不是未发送证明。没有新证据就继续保留 unknown，不重发、不清账本。替代邮件已验收，不需要再次发送。 |
| F05 | **后续诊断：`.19` Outlook 超时的具体步骤仍未唯一定位。** 并发 QQ 待准入租约竞态已复现并在 `.20` 修复；时间相邻不足以证明它就是 Outlook 超时原因。Controller 停机保留退出码 1，但全部资源正常清理；历史日志未记录精确异常来源。 | 如继续诊断或问题复现，增加有界、脱敏的 task／lease／阶段与停机错误关联，区分准入、上传、就绪检查、发送前核验和清理。关闭条件为可复现路径、针对性回归及实际清理证据；不得用延长全部超时、吞掉退出错误或放宽清理保护代替定位。该项不撤销 `.20` 已有正向验收。 |
| F06 | **正式运行环境待规划／验收：本地 Relay／Issuer 加 SSH 桥接。** 当前是已验证的联调拓扑，仍依赖本机 Docker 与临时 SSH 转发；已验证未修改参考 Relay 的协议兼容，但未验证在线部署。 | 在后续明确目标部署后，确定常驻托管与连接方式，验证开机／进程／网络恢复、Grant 续签和永久授权不变、长期传输及实际业务。涉及在线 Relay 或跨项目协议变更时先走决策和契约流程。目标拓扑具备独立原生证据后才关闭；临时连接寿命不是授权期限。 |
| F07 | **协调环境待恢复：InfiniCenter 缺失。** 配置及祖先锚点下未找到权威中枢，因此当前没有中枢验收或状态回写。 | 获得有效中枢路径后，先读取 `clusters.yaml`／本簇配置、处理 inbox 与适用 proposed 决策，再补本项目状态和跨项目共识。必须落到真实权威中枢，不以临时副本或本地说明冒充完成。 |
| F08 | **用户最终验收待记录。** 技术验收证据已齐备，尚未记录用户对当前候选及上述边界的最终验收意见。 | 用户后续使用当前安装版本验收，反馈按原请求／场景记录并修复；明确确认哪些范围接收、哪些继续保留待办。不能把技术自动检查通过或一次发送批准等同于整体验收签收。 |

### 9.11.4 建议续接顺序与记录方式

优先处理 F01；F02 在局域网条件具备时补验。F05 随相关复现或可观测性改进处理，
F04 仅按新增证据核对。F06、F07 在目标部署／中枢条件明确后继续；F03 等用户恢复语音范围。
F08 记录用户最后验收结果。这是工作顺序建议，不是自动执行或定时计划。

各项完成时更新本节状态，并追加实现提交、实际安装／部署版本、测试环境、结果文件／回执
和仍存在的限制。新发现的问题另立编号，历史负面证据与旧未知记录继续保留。
此前授权的四封邮件及一封替代邮件不是可无限复用的发送额度；后续新测试应先准备可复核草稿，
再取得对应发送授权。

## 9.12. 恢复原邮箱弹窗（2026-10-10）

9.10 节的四组真实邮件场景验证了送达和文件归属，没有证明原邮箱 UI 得到保留。
此前传输扩展错误地以独立缓存／草稿面板替换了原界面。本次删除这两个替代面板，
直连与 ISCP 均使用原 `EmailPopup` 和 `EmailCompose`，没有修改样式文件或重新设计
界面。除非用户明确要求，传输能力扩展必须保留现有 UI 与交互。

原邮箱入口、弹窗、分类、账号筛选、搜索、分页、会话、发件人规则、归类、重命名／
删除、同步控制、原件下载、草稿、回复／全部回复、润色和发送对账共用后端处理器。
28 个固定 ISCP 操作补齐原 API，未引入任意 HTTP 隧道。弹窗要求完整能力集，登录和
发送分别受控。读取突发通过有界队列为操作保留容量；写入继续遵守原归属和结果不明
隔离规则。

本机附件接回原撰写窗口和下载按钮。发送只能选择发起桌面端 ClientStore 已登记的
文件；主进程核验真实字节和已保存清单，确认发送绑定已复核版本，不再次保存。
收件附件和原件校验后进入同一 ClientStore，再通过原生保存窗口导出。临时断线保留
编辑内容并禁用修改操作，身份切换清空编辑器。邮件业务仍由后端负责，保留 `.20`
Host 修复、重启终结等待审批任务，以及旧发送结果不明记录。

实际联调发现另一个本地 Relay 登记到期缺陷：轮换凭据有效期可能超过未更新的外层
发现信息有效期。续期现按原 signer pin 验证新发现信息，并将受限的新有效期与轮换
凭据一同持久化。这不延长用户授权、不更换设备身份、不扩大权限，也不修改在线
Relay 协议。已经失效的本地测试凭据仅通过原正式协议恢复，并检查身份和授权不变。

当前已安装 SparkX 和 work2 均为源码 `eac29b37`，App-CLI `.20` 保持不变。
已保留数据库／登录配置／运行状态的配套检查点和旧 Mac 安装包。最终 Linux Go
65 包、桌面 245 项、WebChat 249 项测试通过；相关 build／vet／race 及 110 份
双语镜像检查通过。原生验证覆盖两条链路的原弹窗、邮箱视图、下载、跨传输同一
附件草稿、ISCP 回复润色和普通重启。158 字节附件与 19,317 字节 MIME 原件在
两条链路上的落盘字节一致。删除等管理操作通过隔离样例验证接口等价、CAS 和
归属，不对真实邮件执行删除验收。

保留两份未发送合成验证草稿：附件草稿 `39c43997` 为版本 3，润色回复 `d423e2db`
为版本 1。原九个已送达聊天任务和五个本机文件保持不变，新增四份已校验下载。
新增三个本机会话分别对应一次升级前被完整性校验拦截的空下载验证，以及两次成功
下载验证。本次没有新增真实发送。最终应用已按原配置正常启动为 ISCP 模式，并
打开原邮箱弹窗供验收。

部署、安装产物指纹、测试和原生操作记录见[恢复证据](../../../docs/reports/evidence/mail-popup-restoration-2026-10-10.json)。
原四组发送记录和旧 Outlook unknown／版本 7 保持不变；本次恢复不授权新增真实邮件。
9.11 节待办继续保留，包括同子网物理 LAN 和暂缓的 ASR/TTS。实际直连验证仍使用
现有 work2 固定证书 HTTPS 入口。

## 9.13. 恢复原有设置界面（2026-10-10）

用户反馈明确否定 ISCP 接入时引入的简化设置界面。两种连接方式现在共用原有
设置导航和面板：通用、外观、设备与凭据、模型与工具、权限、连接、记忆、审批
和工具记录。恢复原连接目录及详情返回行为，以及主题分段按钮、文字大小、界面
语言和登录启动控件。集成凭据留在原有连接详情中，不再替代模型与工具页面。
本次没有修改样式表。

能力限制只作用于具体操作。已验收的邮箱和集成凭据控件使用现有 typed ISCP
路由，集成状态刷新使用已支持的集合操作；已验收的连接器启停保留在原详情中。
暂不支持的绑定、设备凭据签发、策略修改等操作保持禁用并提示原因。策略只读值
保留后端实际配置。本地偏好页面不会触发远端凭据读取。当前设备授权的查看和删除
保留在设备与凭据页，删除仍须明确确认。

验证：261 项 WebChat 测试、250 项桌面测试、严格前端构建、Mac 打包及源码/UI/helper
校验、Mac 原生 prepare/restore/revoke 均通过。Go 构建和 vet 通过；未修改的 Go
测试中要求真实临时路径或 Linux `/dev/shm` 的套件在隔离 Linux 容器中验证，生产
组装用例使用 Mac 原生 Keychain。已检查安装版的完整菜单、外观和连接目录到邮箱
详情的导航，保留应用/配置配对备份，对话、草稿和文件哈希一致。本次恢复展示，
不代表未支持的传输操作已验收，也不代表用户最终接受。InfiniCenter 在配置路径
及上级锚点仍不可用。

## 9.14. 恢复其余工作区界面（2026-10-10）

用户要求修复审计发现的全部界面回归，消息反馈除外。LocalWorkbench 现复用原来的
ScheduleBar、自然语言新建弹窗、编辑/删除弹窗及全局日程列表，不再使用限定当前
会话的替代内联表单。会话重命名接回原来的侧栏内联编辑器。附件回到所属消息的
原卡片与图片预览中，移除额外常驻 Files 区域。邮件和浏览器入口保持原位置，
能力不可用时禁用操作。正常草稿持久化不再常驻提示，保存失败仍可恢复。样式文件
没有修改。AGENTS.md 已明确要求添加功能时保留原组件、菜单、布局和交互。

原生适配器保留本机数据归属、草稿持久化、普通执行核实和能力检查。自然语言日程
识别中英文明确的本地时间指令，包括工作日、日历重复和固定间隔；时间不明确时
在原弹窗中提示补充信息。任务正文保持不透明。未来日程定义不向 Gateway 注册。
日历重复保持时区、月末锚点和夏令时切换后的墙上时间；离线错过的次数继续标记
为 missed，不自动补发。现有“立即执行”仍从错过项创建新请求。编辑绑定精确版本，
原子取消尚未领取的定义并保存不可变替代请求。列表涵盖本用户的全部会话；独立
日程使用隐藏本地上下文。身份切换时清空打开的日程编辑弹窗。

ClientStore schema 9 在原目录升级版本 6/7/8，仅从可明确关联的旧记录回填消息
附件，保留历史、文件字节、草稿和安装身份。附件预览经可信 IPC 读取本用户 UUID
与校验后的字节，不从 Gateway 获取本地文件；下载仍使用原生保存弹窗。HTML/SVG
作为文件下载，不在渲染器导航执行。回退必须成对恢复旧应用及其 schema-8 数据
目录，不能让旧应用直接打开升级后的数据库。

验证通过：WebChat 264、Desktop 257、严格前端构建、契约与托管 preload 检查、
Mac 原生 prepare/restore/revoke，以及 54 个源码文件与 UI/helper 的安装包一致性
和未变 CSS。Go build/vet 通过；既有 Mac 临时路径及 Linux 内存工作区测试限制，
通过隔离 Linux 容器运行三个受影响套件、Mac 运行生产装配测试验证。
/Applications/SparkX.app 已实测原日程布局、新建/取消、重命名/取消及正常草稿无
常驻提示。成对应用/数据/加密凭据/配置备份与一条会话、一条草稿内容未变的升级
重启回执，保存在私有 sparkclaw-upgrades/20261010-ui-restoration 目录。附件展示
及日程写操作使用受控回归样例，不新增生产测试数据。消息反馈按要求未改。
未部署后端，也不宣称最终用户验收。InfiniCenter 在祖先锚点仍不可用。

## 9.15. 本地执行请求排队准入（2026-10-13）

用户反馈：另一台 M1 Pro Mac 连接 work1，每句收到回复后再发送，三句问候后出现
`ISCP request concurrency limit reached`。错误来自桌面适配器，发生在写入 helper
管道前。隔离回归复现了页面读取占满业务槽位时提交失败，以及能力刷新占用控制
槽位时 ACK 失败；另一台设备当时具体重叠了哪些请求，尚未取得现场记录。

首次修复让执行提交、查询、取消、审批及 ACK 等待本地准入，复用已有邮箱队列。执行
优先于邮箱快照，各容量类别独立出队。排队和响应共用一个截止时间。取消、断线、
会话或授权变化及权限丢失均阻止旧排队请求发送。写入管道后不会因排队机制重试；
尚未发送的提交保留本地输入与原请求身份。已有协商工作台容量与 Relay 配置不变。

同时占满业务与控制槽位的回归中，三次顺序问候均只提交并 ACK 一次。Desktop 297、
WebChat 304、Go ISCP 工作台测试、严格 macOS arm64 打包及原生
prepare/restore/revoke 检查通过。包内 58 个源码文件、五个与原版字节一致的 UI
资源及 helper 一致性检查通过。新包连接 work1 后，原有九个设置菜单、设备操作、
日程创建/取消及本地 14 张表和文件哈希均保留。安装包适用于 Apple 芯片 Mac；用户报告的设备
仍待安装复测。本次未更新已安装应用、Gateway 或 Relay 部署。InfiniCenter 在
配置锚点及各级祖先候选目录仍不可用。

## 9.16. 共用平台准入排查（2026-10-13）

并发拒绝没有按系统、CPU 或 work1 分支处理。凡运行受影响 ISCP 适配器的桌面
客户端，连接任意节点时都可能在请求重叠后触发；并非第三条消息本身导致错误。
直接 LAN/HTTPS 使用独立的已认证请求适配器，不经过这项本地 ISCP 限制。这是
共用源码的影响范围结论，并不宣称已在每台用户设备上复现。

最初仅修复执行链路，设置、能力刷新、对象传输、事件及音频操作仍会立即拒绝。
通过注册表驱动的回归，在 macOS/arm64 和 Linux/arm64 的五种容量类别均复现了
拒绝。现将所有 114 个已注册前向操作及旧版 v1 读取，统一接入共用传输队列。
队列预算按类别，以及邮箱快照/显式操作分别保留；邮箱队列占满不能拒绝执行，
也不能阻塞独立控制类别。身份、权限、过期、取消及未知结果约束继续保留；排队
刷新不能延长已过期能力报告，也不重放已写入请求。现有 helper/Gateway 协议容量
与 Relay 设置不变。

macOS/arm64 完整 Desktop 304 项通过；Linux/arm64 的相关传输、ClientStore、
执行、日程、对象、事件及音频 146 项通过。114 个操作准入、回复/控制竞争、邮箱
满队列隔离及原截止时间均通过。其他 CPU/系统变体共用源码修复，未新增原生现场
验收。按用户要求，最终验证矩阵不包含 Linux/x64。Apple 芯片安装包只是共用修复
的平台构建，并非针对某款 CPU 改代码。各旧客户端仍需升级到含修复的版本才生效；
本次未更新已安装客户端、后端节点或 Relay 部署。InfiniCenter 在配置锚点及各级
祖先候选目录仍不可用。

## 9.17. 取消人为 RPC 配额（2026-10-14）

用户要求个人测试阶段取消使用约束。业务/控制/批量/事件/音频的 4/1/2/1/2 是
SparkClaw 应用层资源护栏，并非 ISCP 加密或 Relay 通道的技术要求，也不是按
分钟计数的用户限频。仅删除 Desktop 和管道检查，仍会被 Endpoint 和固定协商
校验拒绝。

新 helper 发出 `transport_negotiation.unbounded_rpc=true`，新 Gateway 用原有
能力结构回复 `limits.concurrent=0`，表示无人工 RPC 数量上限。共用 Desktop
适配器据此跳过分类槽位及准入队列配额；helper 管道的第二层 4/1/2/1/2 检查删除；
Endpoint 两个方向按协商策略跳过旧槽位，NodeResponder 未公布的节点合计 64
上限也删除。反向 helper 桥的两个命令窗口同样删除；执行恢复及日程扫描按独立
ID 并行处理，取消固定一条/四条的批次，保留每个 ID 的串行状态及原子日程认领。
所有使用共用代码的平台以及 v1/v2 会话均适用。字节/帧大小、请求
截止时间、加密防重放、身份、权限、撤销、原操作恢复、分块顺序及变更一致性
约束保留。Relay 配置及上游 ISCP 源码不变；取消 RPC 配额不等于取消模型执行预算。

兼容性明确处理：原引导 manifest 不变；旧发起端的原协商请求仍收到
`concurrent=4`。新 helper 遇到旧端的 400/404/501 拒绝，只将安全协商读取用
原请求结构重新发一次，保留 v2 功能。401/403/429/503 和发送后不明失败不重放。
只有连接旧软件时才保留旧端限额；客户端/helper 和 Gateway 均升级后才取消配额。
helper 通过私有 IPC 报告已经认证的准入策略，纯文本 v1 同样适用。
原 v1 凭据允许授权版本为零，仍绑定已校验的原 Grant；v2 继续要求非零授权版本。

Mac Desktop 308、Linux/arm64 相关 Desktop 194 通过。加密 Endpoint 测试允许
80 个并行业务/控制请求并在关闭时清理，40 个原请求结果以原字节各返回一次；
管道允许 80 个并行请求，Desktop 同时发出 288 个业务/控制/批量/事件/音频/邮箱
调用且不进入准入队列。反向管道允许 80 个命令并保留原响应绑定及取消后未知
结果语义；12 个恢复请求及 12 个到期日程同时处理，没有重复提交。旧请求及安全
降级兼容通过，真实 Gateway 加密 ISCP/工作台集成、丢失提交恢复及相关 race
检查通过。受影响 Go build/vet 及 Mac、
Linux/arm64 race 检查通过。严格 arm64 打包、58 个源码/五个未变 UI/helper
一致性及原生九个设置、设备操作、日程创建取消检查通过。原生检查连接保留的
work1 部署，验证的是旧节点兼容，并非已上线无配额验收。Linux/x64 仍不验证。

本次源码/安装包变更未更新已安装客户端或正在运行的 Gateway。不能宣称旧安装
中的固定配额已经消失；上线需要逐个升级节点及客户端，保留数据与授权身份。
InfiniCenter 仍缺失，不宣称已达成中枢接受的跨项目决策。

## 9.18. 授权安装升级（2026-10-14）

用户随后授权在本机及全部五台 Gateway 安装 `9fc956e2`。已配对备份并保留原
界面、业务数据和配置。五个配置冷重连后均协商无人工 RPC 配额，八个并行控制
读取通过；另一次 48 请求真实突发仍有超时。证据及回滚边界见
[部署记录](public-iscp-node-deployment.md)第 9 节。另一台 M1 Pro Mac 交付同版 arm64
安装包；直接安装范围限定为本机。Relay/签发器二进制不变。

## 9.19. 桌面端连接绑定（2026-10-20）

桌面端在局域网 HTTPS 和 ISCP 下继续使用原连接组件。邮箱和 AI 平台登录需要
复用后端浏览器登录态。桌面端不显示邮箱登录按钮（设置页及邮件登录恢复处），
AI 平台登录按钮保留并禁用，两者都提示在后台完成绑定。
邮箱连接检查和后台登录后的恢复继续可用；原生 API 代理也拒绝这些网站登录
路由。后台 WebChat 保留原登录流程。

微信扫码、Telegram Bot Token、浏览器扩展 Token、Info License、LocalMind
凭据和外部 MCP 授权支持客户端配置。ISCP 新增 23 个固定应用操作，以及独立
协商的 `settings_bindings`、`settings_browser_control`、`settings_mcp_access`
能力面；凭据操作继续复用。可选的 `connection_settings` 应用协商为旧端保留
精确原操作表，仅对安全的协商读取降级重试。旧后端保留所有菜单入口，禁用尚不支持的操作。
Relay 和独立控制协议未改动。桌面端微信绑定在原连接详情中自动弹出二维码图片。
通过现有 LAN/ISCP 登录链接读取获取当前 owner/actor 名下的待绑定记录，校验域名
和有效期，在本地将提供方的 `qrcode_img_content` 编码为二维码，无需加载网页。
复用后端轮询：扫码后提示手机确认，只有后端返回 `active` 才按成功关闭弹窗。
过期时即使断线也会移除图片，并允许用户明确重新发起绑定；手动关闭再打开复用
同一绑定，关闭时取消未完成的二维码读取。后台 WebChat 保留原 Chromium 操作。

绑定记录、激活选择、令牌哈希和密封凭据仍保存在原 Gateway 存储中；网站
Cookie 留在后端浏览器配置目录。桌面端加密操作日志可能为重试恢复保留尚未
确认的凭据或返回的一次性票据，它不是绑定记录的事实来源。Gateway 加密回执
在响应丢失后回放原签发结果。绑定轮询属于状态读取，不写操作回执或桌面端
日志，每次都查询服务商，返回 `active` 后关闭二维码弹窗。二维码创建及轮询保留
60 秒截止时间，容纳服务商最多 35 秒的请求，较早的调用方取消仍然生效。浏览器
凭据检查在服务失败已确认后允许用户再次检查，结果未知时继续保留原操作围栏。

验证覆盖原八个连接入口及既有操作、LAN/ISCP 登录限制、类型路由和能力门禁、
用户隔离、绑定进度、加密持久化、丢响应及重启恢复。本次为源码变更，不更新
已安装客户端或正在运行的 Gateway。

## 9.20. 反向浏览器命令验收续接（2026-10-23）

**负责人复核补充：** 固定居中的任务视口、小面板整页消失属于未解决的显示缺陷。
下文的全屏/加宽是临时绕行，不代表正常浏览器体验通过。详见
[原因调查与六项后续问题留存](../reports/desktop-browser-follow-up-2026-10-23.md)。

负责人后续批准推送、部署 work2 和安装 Mac，取代此前“仅源码”的历史检查点。
Mac 保持已安装的配套 `c804402a` 包（296 个文件/链接）；work2 保持 App-CLI `.36`、
TM `5.5.0.19` 和原 WebChat。仅 Gateway 的修复 `85aa9193` 已推送并部署为镜像
`8c1e152aa7b1…`；保留上一镜像及精确重建配方以供回退。本次续接未真实发信。

验收发现最终回复错误：纯打开网页工作流不调用 `assess_goal`，原结果汇总因此选中更早的
空 `list_tabs`，把成功任务说成没有打开浏览器。修复只在最新快照、摘要、owner、页面、
profile、provider session 和来源调用全部匹配时，采用已持久化的成功工作流结果；后续动作
或失败会使该依据失效。措辞以宿主真实 `surface_visible` 为准：隐藏的已完成任务页提示从
原浏览器入口查看。原 UI 和显式选择任务标签的交互保持不变。

| 门禁 | 实际结果 |
| --- | --- |
| 稳定空闲 | 07:35–07:40 UTC 客户端、服务端均零 `browser.*` 调用。较早窗口因重连产生一次 receipt 读取，仍保留为严格零调用失败。 |
| 已安装 Mac + work2 | 修复后“打开苹果官网”成功，最终回复正确，原生 Chromium 显示真实 Apple Store 任务页；每个任务八次反向命令全部成功，零已删除的 `browser.host.*` 调用。 |
| Gateway 重启 | 08:09:14–08:09:29 UTC 独立重启；Mac 随后再次成功执行，无需登录、授权或手动重连。新会话先读取一次 `browser.receipt`，再执行八次任务命令。重启期间旧视图曾显示临时 HTTP 503。 |
| 原 UI | 验证浏览器入口、原面板、个人/任务标签、显式选择、加宽、收起、会话切换和聊天结果保留。固定 640×720 任务视口需要足够空间；全屏配合原有加宽按钮可显示。 |
| 隔离原生传输 | 真实 Electron/Chromium + ISCP：36 次反向命令，读取/填表/点击及七种截图模式通过；故意丢弃写响应后仅一次实际效果、两端 unknown fence，重复执行被拒绝。零业务 HTTP/WS 旁路、零宿主 WebSocket。 |
| 不确定写入控件 | 原 `LocalWorkbench` + 真实 `BrowserHostAgent`/`HostJournal`：四个隔离 fixture 覆盖中英文及两个对账按钮。超时和 ISCP 回执为模拟，与真实原生丢响应测试分开记录。 |
| 回归 | Linux 全部 75 个 Go 测试包及 build/vet；Controller 349 通过/120 个 opt-in 跳过。修复后的完整 agent 包与 Linux amd64 build/vet 通过。Desktop 519/519、WebChat 501/501；可选真实服务商用例另行验收。 |

真实 work2 测试设备已取得 revision=2、complete 的撤销回执。撤销期间活动传输关闭；
正常重启后业务请求返回 401，新 helper 在 483ms 内连接失败，撤销后零命令、零重提、
零 HTTP 回退。四个临时 QA 设备全部撤销，原有四条设备记录精确不变。实际状态为
断开/重连中，界面显示通用不可用，并未收到显式 `authorization_revoked`。撤销时租约
已经释放，因此不把它记作在途命令取消验收。

另一个附加的 Apple 网页读取 QA 任务仍 **blocked**，原因码为 `browser_open_failed`：
原生导航完成，但没有执行 read 或 snapshot；delivered/ACK 仅证明失败消息送达，不是
业务成功。该问题单独保留为后续项，不覆盖已安装 Mac 的两次成功打开网页验收。前面的
临时身份准备失败和 example.com 导航截止失败均保留，未重放原请求。

Mac 已恢复正常启动，无 inspector/CDP 参数，9229/9339 端口关闭。六个 profile、97 表、
20 条原消息、原草稿内容/附件及自有文件保留；仅草稿 revision、实时事件投影与三个协议恢复
缓存前进，因此不声称完整快照完全相同。安装包全部 296 项仍精确匹配。

Gateway 切换的首次严格数据库比对因同步任务运行态前进而失败，原失败保留并经独立审计。
41 表原行均保留，包括 102165 个 email 身份及完全一致的 77 条 draft/send。三个 discover
job、三个 mailbox 和派生 counter 前进，新增 26 条均为同步命令收据；这证明原数据保留，
不等同于事务冻结快照。受保护配置、WebChat、App-CLI 和常驻服务 PID 不变，106 条原
unknown 全保留且零新增。部署脚本最初的解析/包权限失败都发生在切换服务前，证据保留。

见[脱敏验收收据](../../../docs/reports/evidence/desktop-browser-reverse-2026-10-23.json)。私密 trace 和截图
保留在操作员受保护证据目录。InfiniCenter 0035/0049 仍为 proposed；不宣称共享 ISCP
契约变更或跨项目验收。

## 10. 关联设计

- [本地 ISCP 联调及续签验收](desktop-iscp-connection-design.md)：已实现基线和真实测试范围。
- [架构](../architecture.md)、[工作台发布](workbench-release.md)：数据归属与持久交付。
- [浏览器 Runtime](../browser-runtime.md)：Controller、宿主、tab 和外部写约束。
- [邮件增量同步](../designs/email-timeline-incremental-sync-design.md)、[原文存储](../designs/email-local-download-storage-design.md)：复用的邮件业务语义。
- [WebChat 语音第二阶段](../designs/webchat-voice-phase2-design.md)：现有 ASR 的 partial／final 语义；其 HTTP fallback 不适用于 ISCP 模式。
