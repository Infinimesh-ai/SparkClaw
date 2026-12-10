# 客户端内嵌 Browser Controller 经 ISCP 设计

> 语言：简体中文 | [English](../../../docs/designs/desktop-embedded-browser-controller-iscp-design.md)
>
> **2026-11-20** — 本文的工作台反向 RPC 传输已退役。内嵌 Controller、浏览器操作语义和原界面继续使用；Gateway 根据设备身份授权，并通过已建立的连接发送 Controller 操作。[连接协议](../link-contract.md)。
>
> 日期：2026-11-10。状态：工程候选 `1f7f20ee`，所有者已决定接受当前性能并接入新链路。
> 两类 ARM64 的 TEST1 原生链路通过（§15.5），新链路公网性能已实测（§15.6）。
> 所有者已按记录范围签收。源码 `50300074` 完成 D2，并通过隔离成对升级和回滚。
> 生产发布待单独授权。
> §14 是按时间顺序的历史检查点，含 work2 PostgreSQL 磁盘事故及保留的失败；当前状态以
> §10、§15 和验收手册为准。§12 保留所有者决定 D1–D3。
> 已核对源码：`main` 的 `e031a453`（初版提案）；浏览器／ISCP／桌面实现起点为 `b5c21e14`。
> 本次仅涉及 SparkClaw，不执行项目簇协调流程。
> 范围：SparkX 经 ISCP 的通用浏览器自动化。邮件、provider 脚本和 AI 对话导出保持现有路径。

候选路径、摘要、工程前置条件及所有者最终步骤见
[候选验收指南](../reports/desktop-browser-controller-candidate-acceptance.md)。

[执行期间只读与结束后交还设计](desktop-browser-interaction-control-design.md)保留 agent 执行期间的任务页输入锁，
仅在本次浏览器任务结束且执行清理完成后开放保留页的用户操作。本期不做共享交互或新增暂停／继续协议。
源码实现与验证记录见该设计第 11 节，已安装客户端的发布验收仍待完成。本文的传输、授权和回执不变量继续保留。

## 1. 决策

将通用 Browser Controller 和 Playwright MCP 放入每个 SparkX 安装包，使用现有已认证的
ISCP 设备会话承载 Gateway–Controller 边界：

```mermaid
flowchart LR
  G[Gateway 浏览器工具] --> S[ScopedAdapter：可信任务作用域]
  S --> H[ClientControllerHost + PlaywrightExtensionAdapter]
  H --> C[ISCPControllerClient]
  C <-->|browser.controller.*| F[SparkX 主进程：转发器与 journal]
  F -->|私有 Unix socket| B[随包 Controller]
  B --> M[本地 Playwright MCP]
  M --> A[本地 Electron adapter]
  A --> V[任务 WebContentsView debugger]
```

复用 Controller 执行契约、Playwright 操作和 Electron 隔离核心；作用域／呈现边界、进程装配和
生命周期需要明确适配。“复用”不代表相关文件原样不动。后端采集 Controller 及其 Unix socket
保持独立。

每次 **Controller 请求**跨 ISCP 一次，分块读取另计。一个公开浏览器工具可能发起多次 Controller
请求。客户端稳定状态采样已改为本地观察（§4.4），路由修正仍可能需要另一次有界等待。
验收测完整工具延迟，不能假设每次模型工具
只需一次往返。CDP 保持本地：跨网传输会增加大量串行往返，也会暴露更宽的远端执行接口。
不新增远端 JavaScript、CDP、selector 或 Playwright 代码 API。

## 2. 源码基线与缺口

下表记录提案时的源码基线，不代表当前实施状态；实施状态见 §10／§14。

| 边界 | 提案基线事实 | 必需改动 |
|---|---|---|
| 后端采集 | `AcquisitionAdapter` → `BackendHost` → `PlaywrightExtensionAdapter` → `browsercontrol.Service` → Unix socket 上的 `HTTPControllerClient` | 保留角色和路径 |
| 客户端内嵌 | `Broker.ForScope` → `ScopedAdapter` → 反向 `browser.command` → `BrowserHostAgent` → `native-page-commands.mjs` | 更换执行器和传输 |
| 原生执行器 | 八个页面操作；最多 120 个控件；DOM click；缺少等价 frame／弹窗支持；截图上限 39 KiB | 验证共享 MCP 语义，不能假设所有点击行为都会自动改善 |
| Scoped adapter | 裁剪参数、合成单页列表、本地处理 focus，并保留冻结目标的 settle 规则 | 保留公开契约，转发完整且已验证的工具参数（§4.3） |
| Controller | 通用通道只有一个活动会话；允许 `scriptFactory=null`，但 `controller.mjs` 仍导入并构造 `MailObserverFeed` | 分离可选装配，保持后端邮件行为 |
| MCP 模块 | `mcp-client.mjs` 静态导入 AI 登录／导出模块 | 提取／注入可选处理器，使客户端包不依赖这些模块 |
| HTTP 装配 | `http-server.mjs` 静态导入 App-CLI 协议并开放 application／mail 路由 | 共享有界 Unix server 基础能力，仅装配四个客户端路由，不带该导入 |
| Electron adapter | `main.mjs` 仅在 Linux 验收模式启动；任务连接没有工作台会话归属 | 两个平台生产启动，增加可信本地绑定映射 |
| 页面释放 | Host 路径保留会话视图；MCP 清理会关闭持有的标签页 | 正常释放时保留原视图（§5.4） |
| 恢复 | `HostJournal` 和 Gateway fence 只持久化 ID／摘要／状态，不保存结果；`browser.receipt` 读取 Gateway fence | 复用存储并扩展准入／状态处理，不能假设已有结果重放 |
| 传输／安装包 | 操作消息预算 63,488 字节；RPC 30 s；桌面截止 25 s；Electron 固定 44.4.3；Controller 包声明 Node `>=26 <27` | 验证随包 Electron runtime（提案基线 Node 24.21）、有界传输及冷启动 |

角色分工以[客户端／后端 R3 设计](../archive/client-backend-architecture-design.md)为准。
[桌面浏览器设计](desktop-client-embedded-browser-design.md)保留历史设计依据；新客户端控制一跳以本文为准。
§13 列出源码位置。

## 3. 范围

包含：macOS ARM64／x64 和 Linux ARM64／x64 打包、生产 Electron adapter 启动、ISCP 转发器／客户端／
service，以及现有 `browser.status`、`open`、`navigate`、`read`、`snapshot`、`click`、`type`、
`select`、`screenshot`、`wait`、`list_tabs`、`focus`、`close` 工具、客户端任务页呈现与恢复。
work2 同机桌面也属于客户端（D3）。

不包含：`RunScript`、App-CLI、provider 脚本、邮件观察器、QQ／Gmail／Outlook 操作、
`OpenProviderLogin`、`ai_chat.export`、`ai_platform.check`、远端 `tabs.handoff`。
现有个人页脚本／导出功能和后端邮件采集保持原路径。不纳入该包不等于删除已有产品入口。

P3 后删除反向 `browser.command`、原生执行器和 LAN 直连浏览器 host（D2）。仅 LAN 连接时
浏览器自动化不可用；其他 LAN 能力和个人浏览保持原有授权行为。不回退到 work2 的采集浏览器。

## 4. Gateway 集成

### 4.1 `ISCPControllerClient`

为一个确定的 ISCP 会话实现 `browsercontrol.ControllerClient`。`Acquire`、`Execute`、`Release`
映射到同名反向操作，session service 通过 `browser.controller.status` 获取就绪信息。
`Status` 当前不是 `ControllerClient` 方法：探测放在新 service／transport，不给后端接口增加无用方法。
`RunScript`、`OpenProviderLogin`、`ValidateToken` 在本地返回类型化 `browser_operation_unavailable`。
Vault token 不跨网。

扩展 `browserhost.ReverseSession`，使其接受操作名；下层 `iscpworkbench.PeerSession.Command`
已经支持。每次调用固定到原 ISCP 会话，重连不能将进行中的命令改投新会话。
校验外层信封与分块后，按原 Controller 结果 schema 解码，执行响应仍不超过已有 10 MiB 上限。

### 4.2 Session service 与代次

每个 ISCP 会话的 manager 持有传输、就绪状态、租约和串行化控制；每个任务单独持有 Playwright
adapter／snapshot 状态。实现不依赖 Vault `Service` 的 `PlaywrightController.Status/AcquireSession`
及 `browsercontrol.Session`。不能让多个排队任务共享一个可变 Playwright adapter，该 adapter
当前会拒绝与活动任务不同的 scope。

凭据代次取正数且 JavaScript 可安全表示的 `authorization_revision`，超出范围则协商失败。
Controller／session／page 代次来自真实 Controller 返回值，校验后才能更新缓存。
它们与外层 host 的 `runtime_generation=iscp_<会话 ID>`、桌面进程／adapter 启动代次分别管理。
即便 ISCP 仍连接，Controller 重启也必须使旧租约失效。

保留现有已认证 host ID 和授权摘要派生。外层 `Binding` 是不可变归属句柄；Controller 页面代次和
真实 page ID 存在其私有租约映射中。不能用 host 代次覆盖 Controller page generation，重新 acquire
后不能恢复旧 snapshot。Controller TTL 为 10 分钟，与现有 adapter 一致，不延长设备授权。
到期使租约和 ref 失效；后续调用只有在清理完成、检查未知写入后才能重新 acquire，不能重放旧操作。

### 4.3 作用域与工具语义

`Broker.ForScope` 为已认证 installation 解析 `ScopedAdapter(ClientControllerHost)`。
Scoped 边界继续从任务派生身份、拒绝外部页面并检查 fence。扩展内部强类型转发路径，参考后端已有的
`incumbentCall`，让客户端 Playwright adapter 收到原始且已验证的参数。
不能把当前有损的 `ref/value` 原生命令投影直接送入 Playwright，也不能信任模型填写的 scope。

| 公开行为 | 客户端实现要求 |
|---|---|
| status | 本地协商就绪状态加无副作用 status 探测；读取状态不能创建页面、子进程或 acquire |
| open／navigate | 共享 Playwright URL／标签页规则；只映射租约持有页面，包括已接纳任务弹窗 |
| read／snapshot | 保留读取窗口、snapshot 身份、ref 校验、认证证据和代次检查 |
| click／type／select | 保留共享参数语义，包括 fill 与 type／submit 的差异；每个写类 Controller 子调用单独记 journal |
| screenshot | 保留图片 MIME 与内容，使用有界传输，解除原生 39 KiB 上限 |
| wait | 保留冻结目标和有界同源重绑定规则；共享 settle 逻辑，完整保留强类型等待字段 |
| list_tabs | 没有任务租约时不能隐式 acquire；有租约后仅投影其任务页，排除连接／引导页 |
| focus | 保留当前客户端逻辑 focus 和用户显式呈现，不能走共享 adapter 的 `tabs.handoff` 或更改选中会话 |
| close | 保留当前客户端 close／release 行为，不引入后端 adapter 的替补空白页处理 |

工作流通过带 `reason=workflow_result_presentation` 的 `browser.open` 展示结果。客户端此时
必须用 `page.info` 观察／选取已有任务页，保留 DOM 和控件状态，不能另开同地址标签页或再次
导航结果 URL。页面缺失或路由变化时明确拒绝。显式新打开和后端采集继续保持原标签页语义；
该适配不改变选中会话或界面。

快照投影保留工作流消费方已支持的有界可见文字、值、选中项和控件状态，禁用控件不作为点击
动作提供，证据截断须明确标记。frame 稳定性将新的自有 frame 语义证据纳入与快照相同的内容
摘要，排除不透明 ref 编号及焦点簿记。下面的客户端观察协议替代有／无 frame 页面的远程轮询；
后端采集继续使用原有轮询实现。

公共 host 接口继续显式区分角色。旧传输删除后，就绪、释放、租约有效性检查和 fence 服务仍须可用。
“界面／工具语义不变”是验收要求，不代表现有 `ScopedAdapter` 已经具备这些适配能力。

### 4.4 客户端稳定性观察——2026-11-12 源码变更

`browser.wait(mode=stable_state)` 发送一次只读 `page.observe`，指定任务页、总时限、静默时间、
本地取样间隔和必要信号（`url`、`ready_state`、`rendered_content`、`frames`）。Gateway 的截止
时间包含传输及冻结路由修正。桌面在排队和授权后缩短本地预算，不能重启外层计时。必要的路由
修正继续受剩余时限和原重绑定次数限制约束，不重试已超时的观察。

Electron main 用 runtime secret、Controller incarnation、任务关联及冻结连接绑定鉴权，
在本机连续观察选中的自有 WebContents 及全部原生 frame。信号包括浏览器实际加载状态、URL、
文档就绪状态、有界可见正文和控件状态。每个 frame 最多观察 120,000 字符正文和 2,048 个控件；
无法读取 frame 或 frame 总数超过 64 时明确失败。相关信号变化会重置单调时钟记录的静默时间。
默认 500 ms 静默／100 ms 间隔通常产生六次本地取样，取样之间没有远程读取。释放任务、改变
选中页面、撤销授权或关闭请求连接后，旧结果不能再作为成功证据返回。

一次精简结果包含状态／原因、逻辑及原生页面标识、原生文档版本、URL／标题、正文及 frame
摘要、就绪状态、frame／样本数量、实际观察时长和静默时长，不传正文或 HTML。原生导航修订
号与 frame 身份可区分同 URL 重载，不由网页脚本变量提供文档权限。Gateway 在原有鉴权请求／
结果封装内验证页面、信号、时间及 before-digest 效果，单独的 `stable: true` 不能通过。

后续 `page.snapshot` 携带成功观察的文档版本。Controller 在本地读取 MCP 快照和内容前后验证
原生身份；期间发生导航或信号变化就拒绝该快照。一次响应返回正文、快照和文档绑定，不重复
传输 HTML，也不额外发起远程 `page.read`。使用快照 ref 的动作在执行前再次校验绑定文档。
原有授权、journal 和写操作 fence 继续生效，后端采集及界面流程保持原有行为。

这是源码／bundle 变更，不是生产发布记录。部署时须配套更新 Gateway 与桌面 Controller；
旧版本遇到不支持的操作应明确拒绝。单元及契约测试不构成 WAN 性能或生产验收证据。

### 4.5 会话结果显示与重启恢复——2026-11-12

打开原有浏览器面板时，优先选择当前会话的任务页，再考虑空白个人标签。新任务可以替换空白
显示区域，但不得覆盖正在编辑的地址或已有个人页面。保留原标签、菜单、布局和只读遮罩。

桌面从经过鉴权及原生文档验证的 `page.snapshot` 中提取有界 URL、标题和文档版本，在
ClientStore metadata 保存绑定原任务及安装身份的页面书签。读取验证部署、所有者、客户端和
会话归属；未完成或取消的任务不能恢复结果。删除会话同时删除其书签。这是本地展示数据，
与执行回执分开保存，不改变回执 schema。

进程或授权会话重置后，选中已交付会话会创建新的只读视图，仅在用户打开浏览器时有界加载。
不恢复旧 Controller 租约、调试连接、ref 或文档版本；后续任务必须在新授权下观察新文档。
原生页面仍存在时保留该页和 DOM 状态，不重新导航。没有经过验证的书签的历史结果，不从
助手文字推断地址，也不重放原任务。

成对安装的 a65eb014 通过了稳定性观察，但暴露了展示缺口：打开面板选中空白页，正常重启
丢失任务页。成功文案及手动选择标签不能证明默认显示体验。后续验收必须覆盖无需手动选标签
即可打开结果、收起重开、会话切换和真实安装配置下的正常重启。

## 5. 桌面打包、进程与页面归属

### 5.1 可复现安装包

用版本化的客户端专用 manifest／lockfile 和显式传递源码列表构建
`apps/desktop/bin/browser-controller/`。固定当前 MCP `0.0.80`、Playwright／playwright-core
`1.63.0-alpha-2026-08-31`，构建时运行现有下载／adapter 补丁并核对补丁后文件哈希。
安装时设 `PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1`；排除下载的浏览器、`@playwright/cli`、App-CLI、
provider 脚本和 userscripts。不能在后端 manifest 上运行 `npm ci` 后临时删依赖来凑客户端包。

复制到 asar 外的 `resources/browser-controller`，同时从通用和 macOS asar 文件列表排除
`bin/browser-controller`，避免双份打包。接入 Mac 打包脚本和 Linux `package:desktop`，审计展开目录。
release manifest 记录源码版本、Electron／Node／MCP／Playwright 版本、补丁哈希、文件哈希和实测体积。
初版的 20 MB 仅为估计；manifest 校验失败则该能力不可用。

### 5.2 装配与 runtime 验证

新增 `tools/browser-controller/src/client-main.mjs`：固定 `client_embedded` profile、MCP factory、
私有 Electron adapter，HTTP 只开放 health／acquire／execute／release。
从核心装配提取可选邮件观察器和 AI 处理器；后端 `main.mjs` 注入原有处理器，客户端入口不导入。
共享通用执行与后端契约继续有测试覆盖，不维护第二份分叉 Controller 操作实现。
现有 HTTP server 也不能原样复制：App-CLI decoder 导入应留在后端路由装配中。
复用有界请求解析／socket 助手，仅安装四个固定客户端路由。

Controller 和 MCP 均以 Electron 的 `process.execPath` 加 `ELECTRON_RUN_AS_NODE=1` 启动。
环境变量采用最小白名单，固定入口／cwd／输出目录，不继承 `NODE_OPTIONS`、loader 或浏览器／profile
覆盖值。构建机 Node 26 通过不代表 Electron 内置 Node 可用。
P0 验证真实 Mac／Linux 安装包，记录 `process.versions`，核对所用 API，确认应用签名／fuse 配置允许
这种启动方式。若不兼容，先停止该阶段并记录修订后的打包决定，再继续实施；不能默默依赖系统 Node
或运行时下载 Node。

### 5.3 进程监管

状态流：`stopped → starting → ready/busy → stopping → stopped`；启动或完整性失败报告 unavailable。
文件已验证且尚未启动的惰性进程可以接受 acquire；status 不代表一次真实业务验证成功。
首次 acquire 合并为一次启动。在已验证属主的私有 `/tmp/sparkx-<uid>` 下创建随机短目录（0700），
拒绝符号链接／错误属主，socket 从创建起即为 0600。按编码后的字节长度检查 macOS socket 路径上限。
每次启动更新 token 和 adapter secret，只存于 main／私有子进程配置，不能进入 renderer、远端页面、
Gateway 或日志。

两个平台均生产启动 adapter，生产环境仍拒绝 qualification 方法。
任务／会话终止顺序：停止准入，取消排队，撤销注册和 debugger 权限，释放活动 Controller session，
有界等待 MCP／Controller 退出，终止剩余的自有子进程，再清理 runtime 文件。socket 关闭不证明清理完成。
清理未经证实时继续阻止准入。Controller／MCP 崩溃使该启动代次及在途写入失效，仅后续 acquire 才重启。
ISCP 丢失、授权变更、锁定或撤销使对应租约失效，正常授权恢复不能复活旧租约。
延迟失败请求的清理必须绑定原授权 generation 和 Controller incarnation；旧写入 journal
仍需落盘，但不得停止替换后的运行时。
不删除个人页／profile 数据。

### 5.4 会话归属与视图保留

转发 acquire 前，main 建立一次性待绑定映射，从本地 Controller task token 指向
`(owner, client, installation, local conversation, local task, host lease, ISCP session,
supervisor incarnation)`。token 是符合 Controller 128 字符限制的不透明 ID，不截断用户 ID。
adapter 的 `registerConnection/openConnection` 必须消费该映射，绑定返回的 Controller session
及本地 connection ID。映射缺失、重复或过期均拒绝。
远端页面和模型参数均不能注册会话归属；超时／取消撤销待绑定项。

`PageRegistry` 增加上述 main 持有的关联。任务弹窗／frame 继承同一连接白名单；真实页面映射到
不透明的公开任务 page ID，引导页隐藏。通过现有 `conversationPages`、页面投影和呈现 hooks 展示。
后台创建任务页不能选中其会话或把窗口切到前台。

正常任务 release 像现有 `releaseHostPage` 一样保留当前会话视图，同时移除全部远端权限：撤销凭据、
解除 debugger／facade、丢弃 lease／ref 映射。实现明确的本地 begin-release／retain 和
acquire／adopt hooks，防止 MCP 原有 `closeTaskPage` 意外销毁保留视图；其余任务标签和连接页仍须清理。
之后的新租约只有为同一会话建立新绑定后才能接管保留视图，并获取全新 snapshot ref。
显式 close 仍关闭指定任务视图。崩溃、撤销和会话丢失保留原有受保护页面的处理行为，不能把任务页
变成可控制的个人页。原生测试分别验证正常完成、显式关闭和异常清理。

### 5.5 转发器职责

反向白名单改为精确注册操作名，不接受通配前缀。转发器校验 schema、scope、摘要、截止时间和当前授权，
写 journal，再映射到固定本地路由。拒绝调用者指定传输路径／host、token、脚本、CDP 和未知字段。
已有 URL 策略下的导航地址仍允许出现在 `page.navigate`／`tabs.new` 强类型参数中；“禁止任意 URL”
指传输目标，不能误禁页面导航。

按租约串行处理改变 Controller 状态的调用；chunk／status 不占该执行槽。
删除 `host-agent.mjs` 前先迁出 journal、fence 刷新和 reconcile 的职责，保留现有 IPC／UI 投影。
release／核对不受 acquire 队列容量阻塞，读取已有 fence 不要求 Controller 正常。

## 6. 传输契约、预算与恢复

### 6.1 请求与响应 schema

下列新增字段是设计契约，尚未上线。各请求体使用 `schema_version: 1`。
任务调用携带 `command_id`、`digest`、`binding`（完整现有 `browserhost.Binding`）、`timeout_ms`
及下表的操作字段。`timeout_ms` 为不超过 25,000 的正数预算，调用方截止时间可以进一步缩短。
`status` 使用已认证 installation／session，不要求任务绑定。`chunk` 使用该 session 和原 binding、
command／result ID，不能触发重新执行。

| 反向操作 | 附加输入 | 成功响应负载 |
|---|---|---|
| status | 无 | 协议 `browser.controller.v1`、available／进程状态、监管启动代次、已启动时的 Controller generation、固定版本及限制 |
| acquire | `wait_timeout_ms`（0–30,000，再受剩余预算约束）、`session_ttl_ms`（1–600,000） | Controller `SessionLease`；profile／lane／token／task token／凭据代次均由转发器固定 |
| execute | `lease`（Controller lease）、`operation`、`arguments` | Controller `ExecutionResult`，内联或结果描述符 |
| release | `lease` | Controller `ReleaseResult`；释放身份取自已验证租约映射 |
| chunk | `command_id`、`result_id`、`offset`、`length` | 匹配的 ID、偏移、总字节数、base64 字节，无可变游标 |

任务响应回显 `command_id`、`digest`、`binding` 和监管启动代次，携带
`outcome: not_dispatched | completed | failed | unknown`、可选类型化 `error_code`；成功时内联
`payload` 与 `result` 描述符恰有一个。描述符为 `{result_id, total_bytes, sha256, expires_at}`，
对应不可变的 Controller 响应 UTF-8 JSON 字节。身份缺失／不匹配、负载格式错误都不能当作成功。
chunk 校验保留结果的 scope，不要求其旧页面代次仍为当前代次。

请求体拒绝未知键。`arguments` 使用共享 MCP 操作 schema，最多 32 KiB；注入本地字段后的 Controller
请求必须满足其 48 KiB 上限，远端消息必须满足协商上限。记 journal／分发前同时检查两项。
公开 ID 保留已有长度限制，仅生成的本地 Controller token 使用更窄的 ID 语法。
token、profile、lane 和传输路由均不能作为调用者自由配置。

摘要对 `{operation: <外层 ISCP 操作>, body: <令 digest="" 的请求体>}` 的规范化字节计算 SHA-256，
沿用递归排序 JSON／Go 兼容转义规则，覆盖 binding、预算以及内层 execute 操作。
增加 Go／JS 共用的 Unicode、转义、数组和安全整数测试向量。RPC ID 仅属于传输；每个写类 Controller
子调用有自己的稳定 command ID，重试层不能换 ID 绕过 fence。同 ID 不同输入必须在执行前拒绝。
在等待 journal I/O 前原子占用每个 ID 的执行槽；`HostJournal` 的文件串行写入本身不能阻止并发重复准入。

### 6.2 截止时间与排队

| 预算 | 规则 |
|---|---|
| RPC | 最多 30 s，同时受 caller context 限制，重连不重置 |
| 桌面调用 | 从接收起最多 25 s，包含排队／启动／执行／序列化 |
| 导航／动作／显式等待 | 上限分别 20 s／10 s／15 s，并受调用剩余时间限制 |
| Acquire | 桌面 FIFO，每客户端最多 32 个等待请求；等待包含冷启动；取得槽位后给本地 Controller 的 `wait_timeout_ms=0` |
| 结果组装 | 从取得描述符起最多 30 s，且不超过原调用方剩余截止时间 |
| 清理 | 独立有界清理预算，强制终止子进程前给予 5 s 宽限；清理期间不允许继续远端输入 |

排队到期／取消必须在 acquire 前移除队列项。分发前再次检查任务、授权、启动代次和剩余预算。
原本地取消动作先原子持久化 `cancel_pending` 及已有 ClientStore metadata 中不含内容的
`execution_cancel:<local-task-id>` 标记，再按 owner／client／installation／conversation／task
精确发出本地取消信号，随后请求 Gateway 取消。中止对应的排队／在途调用，停止对应活动租约；
下一 FIFO 槽位必须等运行时清理完全结束后再授予。取消任务键保留在当前授权 generation 内，
最多 1,024 个；耗尽时禁用 Controller 准入，直至新授权会话。每次后续派发也核对身份隔离的
持久标记，因此服务端投影再次显示 running、重连或 main 重启，都不能清除用户的本地停止意图。
线上操作和数据库 schema 版本保持不变。
Gateway 若在收到 not-dispatched 回复前停止等待，取消仍可能留下 unknown fence；本地取消
不能清除该权威 fence。

保留清理／响应余量；到期不能只是停止等待却让子进程继续执行。迟到 acquire 必须释放并阻断，不能交给
新 ISCP 会话。取得租约期间保留原请求截止时间：现有 Playwright adapter 使用 `context.WithoutCancel`，
客户端集成必须分离 acquire context 和较长寿命的 session context，不能因此丢掉预算。
D1 仍是一客户端一个活动任务；队列满／等待到期在分发前返回已有 `browser_busy`。
已分发调用到期时，取消本地工作并撤销该租约的 adapter 权限；若子进程无法停止操作，在准入新任务前
终止其自有 MCP 执行。只返回超时不够；该清理不能关闭其他健康的 ISCP 调用。

### 6.3 大结果

协商后的操作上限最多 63,488 字节。计量**最终编码的整条消息**，包含外层包装／转义；48 KiB 内联负载
只是初筛阈值。更大的响应使用结果描述符。每个解码后的 Controller 响应最多 **10 MiB**，包含
JSON／base64 开销；每桌面保留结果字节总预算为 **20 MiB**，修正原提案总共 8 MiB 与单结果上限冲突的问题。
分发前预留容量，响应解析和分配计数有界，不能驱逐存活结果来准入新写操作。
容量不足时在分发前返回类型化容量错误；超过 10 MiB 明确失败，不截断或偷偷改变格式。
每次 execute 按最坏情况预留完整 10 MiB。因此，一个最大结果与此前仍存活的结果并存时，即使缓存
尚未达到 20 MiB，也可能无法准入下一次 execute。最大结果传输和容量压力下的工作流成功须分开验收；
不能驱逐存活字节、扩大截止时间，也不能把已经送达的阻塞说明计作任务成功。
大结果预留只针对 execute。status／acquire／release 使用符合消息预算的有界小响应，不预留 blob；
结果缓存满不能阻碍 release 或只读回执／核对。临时解析／base64 缓冲区同样有界，最多一个 execute
和四个 chunk 同时在途。

每块最多 **32 KiB 原始字节**，base64 约 43 KiB；更小协商上限下继续缩小并核对最终信封。
最多四块并行，并进一步受协商容量限制。校验整数范围、边界、ID、每块精确长度、最终大小和 SHA-256。
同偏移重复读取必须得到相同字节，拒绝其他会话的 result ID。只有完整校验后才解析结果，不能发布部分成功。

不可变字节从创建起保留 60 s，ISCP 会话结束／撤销时提前释放；重复读取不延长 TTL。
**不能“读到最后一块即删除”**，否则最后一个响应丢失就无法重取。不新增结果 ACK 操作。
过期返回类型化不可用，重新取结果不能重新执行原写操作。
区分动作结果与负载可用性：拉取分块前先持久化已验证的完成回执，之后负载丢失／哈希失败报告结果不可用，
不能声称动作失败或重放。MCP 现有 8 MiB 输出预算是独立的内层限制。
P0 测量最坏情况传输能否满足 TTL 和调用预算；改 JPEG 等格式需明确修订契约并验收图像质量，不能自动作为
延迟问题的替代方案。

### 6.4 持久化结果与核对

写操作包括 acquire／release、`page.click/fill/navigate/select/type`、`tabs.new/close`。
`page.info/read/snapshot/screenshot/wait` 和 `tabs.list` 在本边界为只读。
因此公开 read／snapshot 若先执行导航，导航仍是独立记 journal 的写操作。
分类放在一份共享操作契约中，测试 Go 与 JS 使用方的一致性。

| 观察结果 | 持久化处理 |
|---|---|
| 证实在向本地 Controller 分发前拒绝 | `not_dispatched`；不声称发生业务效果；只在当前授权有效且无已有 fence 时重试 |
| 可能已分发，响应丢失／格式错／取消／超时 | Gateway fence 与桌面 journal 保留 `unknown`，阻止受影响任务 scope 的后续写入 |
| 有效完成响应 | 回应前持久化 `completed`，释放写操作槽；输出传输仍可能独立失败 |
| 分发后报错 | 只有结构化证据证明未产生效果才能记 `failed`，否则记 `unknown`，HTTP 4xx／5xx 或 Controller retryable 码也不例外 |
| 重复 ID／摘要 | 返回存储状态／仍存活的缓存结果，绝不重新执行；完成结果已丢失则明确报告不可用 |
| 重启发现 `dispatched` 行 | 按 `unknown` 加载，保留原 ID／摘要和 installation scope |
| 所有者核对 | 使用已有 `observed_completed`／`observed_not_applied` 操作并匹配摘要，不自动重放动作 |

发送前持久化 Gateway fence，本地分发前执行 `HostJournal.begin`；磁盘／容量失败阻止准入。
journal 完结持久化失败不能返回成功。保留现有无内容 journal 格式和历史记录，不按 TTL 删除去重历史。
空 receipt 列表、404、缓存到期、socket 写成功均不能证明业务结果。
通用 status 不能解决某个命令的状态。`browser.receipt` 仍是**正向**查询 Gateway fence，不是反向查询
桌面结果。核对保持幂等，原有本地／远端记录均收敛后才重新允许写入。
人工核对使用当前授权下已有的用户可见页面／个人浏览。如果自动观察需要新 acquire 或导航写操作，
仍须等所有者解决 fence，不能新增可绕过 fence 或复活旧写租约的恢复开关。

## 7. 注册表与协商

`services/gateway/internal/iscpworkbench/operations.json` 是注册来源，
`scripts/sync-iscp-operations.mjs` 生成投影。新条目均为 v2、`browser.control`、`business`，
上限 63,488，不映射业务 HTTP：

| 操作 | 方向 | `mutation` | 恢复 |
|---|---|---|---|
| browser.controller.status | reverse | false | read |
| browser.controller.acquire | reverse | true | operation_receipt |
| browser.controller.execute | reverse | true | operation_receipt |
| browser.controller.release | reverse | true | operation_receipt |
| browser.controller.chunk | reverse | false | read |

现有注册表的 `mutation` 是布尔值，execute 必须保守声明 `true`，不能填写“按操作”。
内层操作表决定只读重试及写 journal。注册表 `operation_receipt` 是策略声明，不代表通用反向持久化
重放已经实现；实际行为由 §6.4 提供。保留 `browser.receipt`（forward、`browser.control`）和
`browser.reconcile`（forward、原有 `browser.read` scope），不能顺手扩大或改名。

`browser.controller.v1` 是 status 返回的协议值，不是虚构的 ISCP 操作名或新 Relay 能力。
要求已认证的协商操作集中包含全部五项，且 status schema／限制匹配。
Gateway qualification／能力投影与桌面 surface 依赖同步更新。继续以 `capabilities.browser` 和 Gateway
browser 能力族为开关，连接／使用时检查可用性，不增加常驻轮询。
引导阶段 status 根据已协商会话／操作 scope 授权，在启用浏览器 UI 能力前执行；不能反过来依赖
需要它来确立的进程就绪 browser 标志。
老版本／混合版本仅关闭浏览器自动化，其他能力继续工作。格式错误的应用请求返回类型化拒绝，
不能破坏健康的整个会话。

应用协商 offer 通过 `browser_controller: true` 显式选择 Controller。对端未声明时，新响应端
从表中移除全部五项 Controller 操作。旧响应端的严格解码器拒绝该新字段后，新发起端仅重试
只读协商，先移除 Controller 扩展，再考虑设置、进度或并发扩展。只接受完整的新／旧操作表及
既有扩展组合；部分 Controller 表和未公布却声明合格的 Controller 操作仍无效。双向请求准入
均拒绝未协商的 Controller 操作。领域能力投影接收该对端实际协商的操作集，对旧客户端禁用
浏览器，同时保留独立功能。这不增加 Relay 功能。

## 8. 安全与流量边界

授权复用现有设备会话，不新增设备 grant、心跳、远端调试端口或传输旁路。
每次排队分发／chunk 都检查 owner／client／installation、确定的 ISCP session、授权代次、任务／租约
及相关启动代次。token、本地 socket 路径、连接凭据不能进入远端 schema 或 renderer IPC。

Electron adapter 将 debugger 限制在任务持有的页面／frame／弹窗，阻断个人页／工作台／其他任务目标和
全局 Cookie 访问。本地受审计 MCP 内部可执行固定页面读取逻辑，调用者不能通过通用参数提供代码。
固定源码／导入闭包和可执行文件路径，拒绝 runtime loader 和包路径逃逸；文件哈希证明包完整性，
不构成新的操作系统沙箱。

“零直连业务 HTTP／WS”指 Gateway 到客户端的控制路径及客户端到 Gateway 的业务不能绕过 ISCP。
本地 UDS 上的 Controller HTTP、本地 Playwright extension 回环 WS、浏览器正常访问网站的 HTTPS
均为预期流量。验收记录目标地址和进程归属，避免把正常流量误判为旁路。
封锁 ISCP 后远端控制必须不可用，个人浏览仍按已有策略工作。

## 9. 保留原界面

保留原组件、菜单、布局、样式和交互。在现有浏览器面板／任务标签、显式会话选择、只读任务视图、
隐藏／加宽控件和核对操作下接入适配器。保留任务完成后的会话视图、macOS 关闭／Dock 重开行为。
工作台导航／崩溃时隐藏原生视图，直到新的显式选择和布局边界到达，不能借此给新 Controller 授权旧页。

不支持或暂时不可用的自动化保留原入口并禁用。忙任务使用现有任务活动呈现，不新增常驻技术状态、
传输选择器或简化页面。失败／恢复文案仅在用户需要处理时出现。
同时验收原交互与新链路；功能测试通过不能证明原界面已保留。

远端权限不能单独启用浏览器入口：主进程还必须验证本地 Controller bundle。初始关闭本地门禁，
验证状态变化时重新投影现有连接能力，文件／邮件／设置等独立合格能力保持不变。重新验证失败
必须清除缓存的 bundle 校验证据，后续清理不能让旧证据重新生效。

## 10. 实施阶段与切换

| 阶段 | 工作与完成证据 | 当前状态 |
|---|---|---|
| P0 可行性 | 真实随包 Electron Node／API／fuse 验证；Mac adapter；无可选导入的通用 MCP；frame／弹窗／ref／输入／截图 fixture；Mac ↔ work2 冷启动、完整工具与分块计时 | 源码及 Mac／Linux 随包 runtime 通过；Mac 公网完整工具计时见 §15.6，分块吞吐未计时 |
| P1 本地 runtime | 可复现 manifest、客户端入口、进程监管、归属映射和保留视图生命周期；已安装包离线跑通本地 fixture | 两端当前 ARM64 离线检查通过。Linux 在私有根目录通过 dpkg 安装及卸载 |
| P2 ISCP | 注册／投影、service／client／host、严格转发器、journal／fence、分块；隔离 Relay 故障注入与无业务旁路 | 已接入。两端 ARM64 经 TEST1 通过进程级 Relay 断线和原请求恢复（§15.5） |
| P3 原生验收 | 已安装 Mac ARM64 和 Linux ARM64 桌面经 TEST1 连接真实 work2；满足 [ISCP 扩展设计](../archive/desktop-iscp-capability-expansion-design.md) G1–G4、§11 矩阵，并与旧路径记录比较延迟 | TEST1 链路、Mac Dock 和 Linux 宿主检查在各自范围内通过。所有者已接受实测性能并签收记录范围 |
| P4 切换 | Gateway 与 Mac／Linux 包成对发布，删除旧路径，验证回滚与数据保留 | D2 和隔离成对演练已完成，见 [验收手册](../reports/desktop-browser-controller-candidate-acceptance.md) §9。生产发布待授权 |

删除前记录旧路径性能／UI 基线。P0–P3 可使用隔离候选构建；生产不保留双路径 runtime 选择器。
所有者已要求持续实施并保留最终验收；候选版本准备正在推进，生产发布遵循执行时的所有者授权。

P4 删除活动 `browser.command` 注册／生成项、`Broker` 反向分发、桌面处理器／原生执行器／
`host-socket.mjs`、LAN host grant／connect／revoke／fences 路由及专属 grant／心跳机制。
**保留** broker scope／receipt／fence 服务、`HostJournal`、工作台 IPC／核对 UI、后端 `BackendHost`
和共享页面／隔离助手。先迁移继续使用的助手，以新归属／恢复覆盖替换过时测试。
只有正向 ISCP receipt／reconcile 不再依赖 LAN HTTP handler 后才能删除这些端点。
活动 runtime／构建引用必须清零，历史文档／证据无需抹除。

上线顺序：停止浏览器新准入，等待活动任务结束，保留未决 fence 及原 ClientStore／profile／installation
绑定，安装匹配构件，能力验证完成后启用。
回滚顺序：停止准入和子进程，恢复整套前版 Gateway／客户端／helper 与兼容回执数据，再验证原连接／UI。
旧程序不能把新版本未决写入解释为可重试；若无法证明兼容，浏览器保持禁用，先完成前向修复／核对。
不能用清空数据、新测试身份或单命令回退替代整版回滚。

## 11. 验收矩阵与证据

下列每行都需要完整验收证据；§14 区分当前源码／fixture 覆盖与剩余门槛。记录源码／包哈希、架构、Electron／Node 版本、fixture／provider、
脱敏的精确请求 ID、预期／实际结果、延迟和失败产物。
源码测试、原生 fixture、已安装包、真实 provider 是不同证据范围。报告失败和跳过，不可用平台不能记为通过。

| ID | 场景 | 必须观察到 |
|---|---|---|
| A01 | 新旧 peer／缺能力、仅 LAN、Controller 缺失 | 不可用自动化入口保留并禁用、类型化拒绝、不回退后端；LAN 个人浏览按 §3 保持授权，其他功能不受影响 |
| A02 | 打开／读取／snapshot／fill／type／click／select／wait／截图 | 公开 schema 一致且页面确有对应效果；过期 ref 被拒；重定向／冻结目标规则保留 |
| A03 | iframe、跨域 frame、弹窗、动态控件 | 目标归属正确、ref／效果正确、不枚举个人／其他任务目标；不支持案例明确阻止发布 |
| A04 | 两任务／会话、队列满／到期／取消、冷启动 | 一个活动 Controller session，过期请求不延后启动，不切会话，队列和清理有界 |
| A05 | 同 ID 并发、变摘要、响应丢失、journal 完结失败 | 最多执行一次，持久状态／fence 正确，不重放，换 ID 不能绕过未决任务 fence |
| A06 | Controller／MCP 崩溃、ISCP 重连、Gateway／桌面重启、撤销／锁定 | 拒绝旧代次，未决写为 unknown，无迟到准入／孤儿进程，保留个人数据 |
| A07 | 内联边界、转义 JSON、>39 KiB 截图、10 MiB 上限、缓存满／到期 | 完整消息符合上限，大小／哈希／MIME 正确，写前容量拒绝，不静默截断 |
| A08 | 最后分块丢失／重复／乱序，伪造 scope／偏移／哈希 | 到期前字节稳定可重取，拒绝损坏／跨域访问，结果丢失不重做完成的写入 |
| A09 | 正常完成、显式关闭与异常清理 | 完成后保留会话视图，接管时全新 ref，显式关闭生效，旧 debugger 凭据失效 |
| A10 | 原面板／标签／选择／隐藏／加宽／核对、renderer 崩溃、Mac Dock 重开 | 原视觉、几何与原生交互保留，无新增常驻状态 |
| A11 | 已安装离线包与进程退出 | 不依赖系统 Node／下载，自有子进程和 socket 文件清理，manifest／权限失败关闭能力 |
| A12 | Mac ARM64 与 Linux ARM64 经 TEST1 到真实 work2；封锁 Relay | 正确设备执行，无直连业务 HTTP／WS 回退，后端邮件路径和个人脚本仍正常 |
| A13 | 有未决 fence 时成对升级／回滚 | 原 installation／profile／数据保留，新旧写入不能逃过核对，旧活动源码引用清零 |

随实现改动运行 Go `browsercontrol/browserhost/browserautomation/iscpworkbench/gateway` 定向测试、
Controller Node 测试、桌面 transport／journal／registry／presentation 测试、注册投影检查、包审计及
双语文档检查。可选装配提取需补后端邮件／AI 处理器回归。
实现集成以全仓检查为门槛；初始文档修订不建立原生测试结论，当前实现证据范围见 §14。
P0 计时记录样本数、冷／热启动、完整工具子调用数、负载大小、中位／尾部延迟与分块吞吐；
单次 RPC 成功不是端到端性能结论。

## 12. 已记录的所有者决定

D1–D3 记录于 2026-11-09。2026-11-10 所有者将最终原生验收限定为 Mac ARM64 和
Linux ARM64，提供 Linux ARM64 主机，并明确无需 Intel Mac 验证。已有 x64 制品和证据保留
为历史覆盖，不再作为新增最终门槛。该调整只改变验收目标，D1–D3 及 TEST1/传输要求继续有效。

| ID | 决定 | 影响 |
|---|---|---|
| D1 并发 | 每客户端同时一个活动浏览器任务，其他在 acquire 排队 | 保持 Controller 单会话模型；桌面有界准入，沿用 busy 失败（§6.2） |
| D2 旧路径 | P3 之后删除 | 反向 `browser.command`、原生执行器和 LAN 直连 host 一并切换删除；保留 journal／receipt／reconcile 与原 UI（§10） |
| D3 Linux 客户端 | work2 同机桌面也经 ISCP 使用随包 Controller | 后端 systemd Controller 仅采集；Linux 客户端包与 Mac 同步验收发布 |

P0 未知项属于验证门槛，不是缺少产品决定：随包 Electron runtime 兼容、导入闭包、任务视图保留和真实
传输／完整工具性能。失败必须记录技术修订，不能用“设计完成”或单元测试通过替代。

## 13. 实施归属与源码索引

以下为仓库相对路径；Controller 客户端、host、监管器与转发器已进入源码，打包和原生验收仍是独立门槛。

| 区域 | 源码归属 |
|---|---|
| 客户端契约 | `services/gateway/internal/browsercontrol/client.go`、`runtime_session.go`；`iscp_client.go` 与 `iscp_session.go` |
| 作用域、代次、fence | `services/gateway/internal/browserhost/adapter.go`、`reverse.go`、`fences.go`；`client_controller_host.go` |
| 共享工具语义 | `services/gateway/internal/browserautomation/playwright_extension_{adapter,session,snapshot,settle}.go` |
| 传输集成 | `services/gateway/internal/gateway/workbench_iscp_browser.go`、`internal/iscpworkbench/{reverse_session.go,operations.json,negotiation.go}` |
| Main 归属 | `apps/desktop/src/main/{main,iscp-transport,iscp-capabilities}.mjs`；`browser/{controller-runtime,controller-forwarder}.mjs` |
| 页面／journal 生命周期 | `apps/desktop/src/browser/{adapter-server,page-registry,host-agent,host-journal}.mjs` |
| Controller 装配 | `tools/browser-controller/src/{controller,mcp-client,http-server,electron-adapter-client}.mjs`；`client-main.mjs` 与客户端包 manifest／lockfile |
| 打包 | `apps/desktop/package.json`、`apps/desktop/scripts/{package-macos,audit-package}.mjs`、根目录桌面构建脚本 |

依赖顺序为 P0 → 本地装配／生命周期 → 传输／回执 → 原生验收 → 删除旧路径。
可选处理器的机械提取与传输／行为改动分开提交，全程保持后端采集测试通过。

## 14. 实施检查点 — 2026-11-10

通用 Controller／MCP 核心和 Unix 服务基础能力已由明确的后端、客户端装配共享；后端继续注入
邮件与 AI 处理器。客户端 lockfile 只锁定 MCP、Playwright 和 Playwright Core。
`build:client-controller` 构建专用载荷；Mac／Linux 打包入口将其放在 ASAR 外，`afterPack`
检查文件清单、执行权限、锁定版本和 manifest 哈希。尚未发布安装包。

`ClientControllerRuntime` 在惰性启动前校验文件，以固定环境使用 Electron 的 Node，检查私有短
socket 路径，通过独立进程组执行有界退出。生产模式 adapter 只接受 main 签发的一次性任务关联。
PageRegistry 支持显式正常释放保留、新 lease 接管，以及不切换前台焦点的逻辑选页。这些组件已由
原生 fixture 验证；该初始检查点早于下文记录的 `main.mjs` 和 Gateway 接入。

Mac ARM64 本地证据使用 Electron 44.4.3／Node 24.21.0／Chromium 152.0.7977.130，隔离 profile，
子进程 PATH 为 `/usr/bin:/bin`。12 项原生检查全部通过：读取／填写／点击／选择／快照／截图、
renderer sandbox、不依赖系统 Node、iframe 引用及效果、归属弹窗、正常释放保留、新 lease 接管、
显式关闭、崩溃撤权与子进程清理、新 incarnation 和正常退出。这是单个源码运行时场景，
不代表安装包或延迟验收完成。

保留初始失败证据：JS 与 Go 均拒绝 `f1e2` 框架引用；macOS 长临时路径被拒绝；非活动弹窗覆盖了
应保留视图；acquire 将接管的视图导航到 `about:blank`。修复保留 frame 命名空间、使用规定短路径、
跟踪逻辑选页而不激活窗口，并只在客户端装配中省略首次导航。后端任务页面创建行为不变。

验证：Controller 358 通过／151 跳过；桌面 632 通过／1 跳过；共享 MCP、relay、关联、包、运行时和
页面生命周期定向检查通过；Go browserautomation 含框架引用覆盖通过。上述为传输接入前的本地装配计数。

源码链路现已使用 `ClientControllerHost` 与保留完整参数的共享 Playwright adapter，经
`ISCPControllerClient`、五个已注册的 `browser.controller.*` 操作和桌面转发器执行。
生产 main 惰性启动随包运行时；就绪探测不获取页面，旧 peer 不回退 LAN host。
旧命令／原生执行实现暂留至 P3 删除门槛；后端采集／邮件装配和原 UI 组件保留。

线协议验证完整可信作用域、代次、incarnation 和规范摘要。写入前持久化 fence，排队与执行共用
截止时间。结果采用 10 MiB／20 MiB 执行／缓存上限，写前预留容量、不可变分块与有界下载并发。
完成回执之后丢失输出仍保持 completed，不能重做；内联重取也共享同一有界字节缓存。
journal 完结落盘失败时保留可见 unknown fence，同时允许 release 清理。

普通 Quit 现在等待自有资源清理；Electron 本身不会等待异步 `before-quit` 回调。
私有父进程存活管道也会在桌面主进程死亡时结束 Controller／MCP。源码原生检查已覆盖普通退出
和强制终止主进程；一次强制终止样本中进程组约 52 ms 消失，不能视为延迟分位数。
本地转发器 fixture 已通过 14 项检查，包括真实大截图的分块重组／哈希及末块重读。

一次性 Docker Relay／Gateway 配合真实桌面 main，以 mock 模型完成经加密 ISCP 的打开和填写。
原有每字段审批约束单次 fill；DOM 输入值和显示文本均变为 `Alice`。释放后保留视图并解绑
调试器，sandbox 保持启用，普通 Quit 结束 Controller。另一个大页面场景成功执行 84 次分块读取，
直连业务 HTTP 尝试为零。fixture 沿用原 installation，保留早期未决 fence；成功运行前后该记录
完全一致，没有新增未知写入。这些证据覆盖传输和原生效果，不代表真实模型质量、已安装包、
远程 TEST1／work2 或完整原 UI 矩阵已经通过。

保留的失败尝试暴露了两个独立的 mock／工作流缺陷：向模型可见参数输出旧运行时字段，以及在
尚未填写时把可见草稿内容未变化当成目标完成。mock 参数现遵循当前短 ref schema；表单草稿
始终先评估可见目标，再选择或完成字段操作。回归保留既有审批和不提交边界。
新建 fixture profile 也曾未能进入工作台；测试继续沿用原身份并保留旧 fence。

当前自动化证据：Linux Go 6270 个测试节点通过／216 跳过，build、vet 通过；浏览器相关包 race
通过；桌面 649 通过／1 跳过；WebChat 596 通过且构建通过；Controller 358 通过／151 跳过。
Controller 重跑使用规范化私有临时目录；WebChat 在 Node 26 禁用原生 Web Storage，使 jsdom
持有 `localStorage`。初始环境失败记录保留。剩余门槛包括完整故障矩阵、Mac／Linux 安装包及
原界面验收、TEST1／work2 计时、成对回滚数据保留，以及 P3 之后删除旧路径。

首次注入 31 秒写入回执延迟失败：长进度流结束后的迟到 cancel 被套用新建订阅时间窗口，导致
会话断开。现按当前认证会话保留已结束订阅的原始开启时间边界；完全匹配的迟到取消可安全结束，
身份变化和未知的过期取消仍被拒绝。完整 `iscpworkbench` race 通过。修正后的原生重跑通过
11 项检查：真实 fill 仅一次、任务进入 `unknown`、不重放、其他加密读取成功；观察到实际效果后，
通过原 IPC 只核对本次注入命令，早期未决 fence 完整保留。fixture 初始错误（等待 delivered 而非
unknown、把无序 fence 集合按数组顺序比较）也保留记录。本次已关闭观察到的延迟缺陷，完整故障
矩阵和安装包／远程验收仍为独立门槛。

Mac 候选打包发现并修复了构建器漏包：必须为 Controller 根目录下的 `node_modules` 单独设置
资源复制规则。回归直接使用实际构建器过滤器；Mac 和 Linux 审计均验证全部 207 个文件、
18,734,326 字节。Linux ARM64 AppImage／deb 已构建，包内 Electron 在断网 Linux 容器通过
Node／Chromium 版本、SQLite、fetch 和 WebSocket 检查；这不代表 Linux GUI 已验收。

Mac 候选包经独立一次性加密 Relay 通过六组原生检查：实际包内 main／资源、运行中的随包
Controller／MCP、一次审批后填写、保留的沙箱任务页、基线 fence、原面板／标签／隐藏／重开／
加宽／恢复，以及 Quit 清理（按组计数）。重载后经原侧栏选择会话；原生 AX 和视觉检查显示
原只读面板中的任务页已填写 `Alice`。保留初始 harness 失败：开发版 profile 凭据解锁、误将
shield target 当作首个窗口、要求正常 release 后 MCP 继续存活、未刷新侧栏、在面板内寻找
已 portal 到标题栏的控件，以及视觉观察等待超时。

原生检查还发现真实选页竞态：待创建的个人空白页会覆盖后续显式任务选择并隐藏它。现有组件
拒绝迟到的选择回调，同时保留已创建标签；新回归在旧源码失败、修复后通过，全部 596 项
WebChat 测试通过。work2 只读预检确认 x86_64 且桌面会话运行，已增加匹配的 x64 打包入口和
分架构清单。远程候选验证继续进行；尚未替换生产服务或已安装 Mac 应用，D2 删除仍受 P3 门槛约束。

源码原生崩溃注入现通过 12 项检查：观察审批后的实际填写，在持久完成前丢弃本地回执并强制终止
真实 Controller，保留未知结果且不重放，只关闭自有任务视图，个人标签和早期 fence 均保留；
经原 IPC 核对观察到的效果后，新 incarnation 可以执行后续任务。首次崩溃运行在远程 fence
同步完成前采集基线，导致基线断言失败；fixture 现明确等待同步，失败证据继续保留。

实际 Mac 包另通过封锁 Relay／重连场景（七组检查）。work2 的 x64 AppImage 经哈希校验后解包，
通过其独立 Relay／Gateway 完成八组检查：随包 Controller／MCP、审批及原生效果、原面板交互、
fence 保留、传输受阻且无业务 HTTP 救援、原 profile 恢复及 Quit 清理。Linux 使用
`gnome_libsecret`；实际任务 renderer 启用 Seccomp filter、NoNewPrivs，且用户命名空间与 main
不同。密钥环、Go 和 buildx 依赖仅解包到私有测试目录；临时 AppArmor 规则只匹配候选程序路径，
未使用 `--no-sandbox` 或明文凭据回退。初始缺少 BuildKit、Go 冷构建超时及沙箱启动失败均保留。
Gateway／WebChat／PostgreSQL 的 ID、镜像、配置、完整挂载记录、网络和启动时间与测试前快照
一致；仅挂载数组顺序不同造成的初始比较失败单独保留。这些场景使用 mock 模型和一次性 Relay，
不代表 TEST1 或真实 provider 已验收。

work2 原有 GNOME 会话持续锁屏，其截图接口无法捕获锁定桌面；主 WebContents 截图也不包含
原生子视图。因此另用私有 X11 显示取得完整窗口视觉证据：原侧栏、会话、浏览器标签、只读标题
和已填写 `Alice` 的原生表单同时可见。同一候选包及 profile 在该显示中通过全部八组检查，
未解锁用户现有桌面。

补充恢复证据：真实 MCP 子进程崩溃通过 12 项原生检查；注入两次终态 journal 写入拒绝通过
13 项，包含磁盘 `dispatched` fence、可见 `unknown`、不重放，以及显式核对后的新 incarnation。
初始注入器错误地同步抛出异常，未保持 journal API 的 Promise 拒绝语义；该失败及其未决 fence
保留，修正后的运行完整保留所有既有 fence。Gateway 分块 race 测试另覆盖末块丢失、伪造命令／
结果 ID、错误偏移和总长、重复内容，以及明确错序的重组；已完成变更仍保持完成且只执行一次。

随后 work2 的同一候选包／profile 使用现有 `sparkclaw-product-v1` 真实 provider（`mock: false`），
仍经一次性加密 Relay 验证。全部八组通过，包括审批填写、原控件和 Relay 封锁恢复。单次完整
流程耗时 32,828 ms，包含模型调用、自动化审批及核对轮询；这不是传输百分位或旧／新路径性能
比较。首次真实 provider 启动因隔离网络无法解析 provider 而失败；仅将自有候选 Gateway 接入
本 lab 的入口网络后重启，未发布业务端口。之后三个生产容器的配置／挂载／网络／启动基线仍
一致。TEST1 认证、Mac 到 work2 的真实 provider 覆盖、完整性能对比、剩余安装／离线与故障
场景，以及成对回滚／切换仍待完成。

两个源码原生会话另通过七组检查：仅一个活动 lease、观察到 FIFO 等待、原定 10 秒 acquire
预算超时后不写 journal 且不迟到执行，以及释放后另行显式提交的任务成功。两个独立沙箱任务页
保留各自会话归属，不改变当前选中会话；个人页面及全部既有 unknown fence 均保留。传输层
`delivered` 的阻塞答复不计为浏览器任务成功。首次 fixture 错误地期望两个初始流程都能在排队
预算内完成，该失败证据保留。

在审批后的原生填写生效、终态 journal 尚未落盘时对真实主进程执行 SIGKILL，暴露了清理缺陷：
子进程组在 watchdog 时限内退出，但私有 socket、adapter 密钥和输出目录残留。客户端专用入口
现于父进程存活管道结束后先终止自有 MCP，再完成退出；核对目录 inode／device 身份后，只删除
原私有目录。普通主进程托管退出及后端装配沿用原清理路径。同 profile 重启场景现通过：自有
进程和文件均无残留、磁盘 `dispatched` 转为 `unknown`、任务历史及早期 fence 保留、fill 不重放，
显式核对观察到的效果后，新 incarnation 可执行后续任务。一次清理样本为 90 ms，不是百分位。
首次失败证据保留。生命周期测试另拒绝共享权限／符号链接／分属不同目录的配置，并保护被替换
的目录。Controller 测试 361 通过／151 跳过；桌面仍为 649 通过／1 跳过。刷新后的安装包证据如下。

Mac ARM64 与 Linux x64 候选已从 `9c7905aa` 重新构建，两者包含相同的已校验 Controller
manifest：207 个文件、18,736,478 字节。在原字段审批等待期间，对实际包的主进程执行 SIGKILL，
两端均清理自有进程组及私有运行文件（单次观测：Mac 161 ms、Linux 157 ms）。该安装包场景未
授予 fill 审批，与前述源码“生效后未知写入”场景分别计证。随后使用原 profile 重启，完整表单／
UI／Relay 封锁组再次通过：Mac 七组、work2 真实 provider Linux 八组。生产容器、配置、挂载、
网络及启动时间仍与初始基线一致；空闲时停止候选 Gateway，卸载临时 AppArmor 规则并清理私有
显示、密钥环子进程。原 GNOME 锁屏状态保持。

work2 上另建并独立注册的 lab，现用于验证更新后的 Mac 包连接真实 provider：六组通过，包含
审批后原生 `Alice` 填写、原控件、fence 保留、普通 Quit 和零业务 HTTP 直连。其加密 ISCP Relay
与 issuer 经本地 SSH 端口转发访问，未复制或重置 Linux lab 的身份／profile。完整流程单次耗时
43,243 ms，刷新后的同机 Linux 场景为 55,193 ms；均包含模型、审批及轮询，不是性能百分位或
旧路径对比。这补齐了该范围内的 Mac 到 work2 候选检查，不代表 TEST1 公网 Relay 门槛通过。
TEST1 认证、验收矩阵其余场景、安装／离线覆盖、完整性能对比及成对回滚／切换仍待完成。

刷新后的 Mac 包另通过工作台 renderer 终止场景，共九组：原生任务视图立即隐藏，main 自动加载
不同 PID 的 renderer；草稿及会话列表恢复后，可显式选择同一已完成任务页，历史、sandbox 及
调试器解绑均正确。关闭仅隐藏现有窗口，触发应用 activation 事件后恢复同一窗口，之后 Relay
封锁恢复仍通过。此项验证 activation 处理器，不计为人工 Dock 点击。保留初始 fixture 失败：
该 Electron 对注入终止报告 `killed`；锁定版本的 Playwright Page 即使 main 已恢复 renderer，
仍将原 target 永久视为崩溃；草稿／列表尚未恢复时的选择不能证明交互已恢复。修正后通过 main
的 WebContents 观察替换 renderer，等待原控件就绪，不主动重载或修复应用；取消观察暂停后，
新运行仍通过。本机锁屏期间无法补做此次恢复的原生目视检查，先前完整窗口证据保持独立范围。

已校验的 Mac DMG 另以只读方式挂载并复制到独立的用户 Applications 位置。实际安装候选使用
原 profile，通过七组普通安装包检查，现有系统应用保持不变。在 `PATH=/usr/bin:/bin` 下，
其 Electron Node 运行时通过 SQLite／fetch／WebSocket 探针；Seatbelt 外层规则仅允许 loopback，
非 loopback 连接返回 `EPERM`。将该规则应用于完整 GUI 时，与 Chromium 的 GPU／network
service 内层 sandbox 初始化冲突，GUI 尝试失败并保留记录，未关闭 Chromium sandbox。
普通安装位置 GUI 与受限 Node 探针分别计证，不合并宣称 Mac 离线 GUI 门槛通过。

work2 将已校验的 Linux deb 载荷解压到私有前缀，实际包的 main 在仅含 loopback、没有外部路由
的网络命名空间中运行，外部连接返回 `ENETUNREACH`。固定私有 Unix socket 桥仅转发 lab 的
Relay／issuer 端口，加密 ISCP 协议保持不变。mock Gateway 场景八组通过，包含审批后的原生填写、
原控件及 Relay 封锁恢复，业务 HTTP 直连为零；renderer 的 Seccomp 2、NoNewPrivs 及独立用户
命名空间仍验证通过。排除系统 Node 的 PATH 下，包内 Node API 探针也通过。该项验证 deb
载荷，不代表包管理器安装或维护脚本已验证。自有桥接进程／socket／显示／密钥环及精确候选
AppArmor 规则均清理；隔离 Gateway 恢复真实 provider 配置后在空闲时停止。生产容器、配置、
挂载、网络及启动时间仍与基线一致。A11 增加了安装／离线覆盖，但尚未跨全部目标环境关闭。

源码 main 的对比现使用两个本地加密 Relay 和 mock Gateway，执行同一项独立审批的表单任务。
旧 native executor 保持在 `e031a453`，仅对两边共同应用相同的 mock 参数及表单完成判定修正，
精确的双文件补丁已归档。未修正版旧链路曾返回成功但没有填写，保留为失败尝试，不计为快速样本。
每个计时样本均检查一次审批、一次原生 `Alice` 填写、sandbox、调试器解绑、fence 保留及退出清理。
计时从 enqueue／submit 到持久交付及观察到页面效果，包含自动审批和核对轮询；首个任务使用
新启动的 main 和 lab 原有已注册 profile，随后九个任务复用同一 main。

| 本地 mock 表单路径 | 样本数 | 首个任务 | 全部十次中位数 | p95（nearest rank） | 后续九次中位数 | 每任务反向调用 |
| --- | --- | --- | --- | --- | --- | --- |
| 应用共同修正的旧 native executor | 10 | 2,747 ms | 2,684 ms | 2,764 ms | 2,667 ms | 11 |
| 等待调整前的 Controller | 10 | 17,865 ms | 16,587 ms | 17,865 ms | 16,562 ms | 36 |
| 客户端 MCP settle 调为零的 Controller | 10 | 5,440 ms | 4,281 ms | 5,440 ms | 4,267 ms | 36 |

主要耗时来自 MCP 对每次观察附加的固定 500 ms 等待：每任务 21 次读取仅本地就耗时约 10.8 秒，
另有共享 Gateway adapter 的 quiet-period 轮询。现仅客户端入口选择零 MCP settle；Gateway 的
ready-state、quiet-period、路由及期限检查保持不变，后端／邮件 factory 仍默认 500 ms。调整后
中位数减少约 74%，仍比修正后的旧链路高约 60%。调整前，解码 JSON 请求／响应总字节的中位数
分别为旧链路 12,364／17,252、Controller 47,999／53,807；各操作 dispatch 耗时和字节均留档，
该局部耗时不包含加密帧及 Gateway 往返。十个样本的 nearest-rank p95 即观测最大值，不代表
生产尾延迟估计。TEST1／广域网计时、分块吞吐及完整操作矩阵仍待验证。已归档的 `9c7905aa`
安装包不包含此次源码等待调整；刷新后的证据如下。

另有三个任务将输入后的可见草稿更新延迟 250 ms，全部通过；写后 snapshot 开始前，更新后的
文本均已超过原有 500 ms quiet period。直接原生 forwarder fixture 的 14 组也全部通过，覆盖
frame 实际效果、自有 popup、保留页接管、显式关闭及崩溃清理。完整 Controller 测试 362 通过／
151 跳过，桌面 649 通过／1 跳过。这些源码检查验证本次等待调整，不替代旧安装包中的验证。
普通双任务 FIFO 执行通过六组；另暂缓已完成读取的回复，令另一任务按原有 10 秒 acquire 期限
过期，七组检查确认不写 journal、不延迟派发，另行提交的新任务才能成功。填写生效后的 main
SIGKILL 及同 profile 恢复也再次通过，保留 unknown fence、不重放，并清理自有进程和文件
（一次清理观测为 92 ms）。

两端候选现已从 `4615ad82` 刷新，包含相同的已校验 Controller manifest：207 个文件、
18,737,017 字节。Mac 通过九组安装包 renderer／activation／Relay 检查及主进程终止清理；
从已校验 DMG 复制到用户 Applications 的独立应用，随后通过七组同 profile 重启检查。
该安装副本经 SSH loopback 转发，连接 work2 原有独立注册 lab 的真实 provider，六组也通过。
Linux x64 通过八组真实 provider AppImage 检查、主进程终止清理，再通过网络命名空间内的
八组同 profile 离线 deb 载荷检查。两端受限的包内 Node API 探针也再次通过。Mac 完整离线 GUI
限制及 deb 私有前缀解压范围保持不变，不能据此关闭整个 A11。

先前四个制品已按原摘要归档，新制品摘要、私有证据路径及未关闭门槛集中索引。work2 的两个
候选 Gateway 在空闲时停止，原真实 provider 配置已恢复，临时 AppArmor 规则、私有显示、
密钥环和桥接进程均清理，SSH 转发已关闭。三个生产容器、配置、挂载、网络及启动时间仍与
基线一致，GNOME 保持锁屏。TEST1 公网 Relay／认证、矩阵其余场景、广域网／分块计时、
Mac 恢复及 Dock 原生目视检查、成对回滚与 P3 后旧路径删除仍待完成。

源码 `9e372018` 增加真实 Gateway 强制重启和授权生命周期验证。旧读写请求延迟报错时，
原清理逻辑可能停止替换后的 Controller；四个先红后绿的回归用例覆盖 ISCP 重连和运行时退役。
清理现同时核对原授权 generation 与 Controller incarnation，旧写入仍按原 journal 记录不确定
状态。四个回归均通过，完整桌面测试 653 通过／1 跳过，原生 forwarder 的 14 组通过。

源码原有 profile 对应的精确标记 Gateway 容器经强制重启后，等待中的审批转为终态且不能填写。
另一轮先观察到 `Alice`，但暂缓终态 journal 落盘；重启后，在旧回复仍暂缓时，另一新任务已
打开原生页面。释放旧失败延续不会停止新 Controller 或页面，旧写入持久保持 `unknown`，
旧授权和旧 binding 均被拒绝。只核对解除本次已观察到的 fixture 效果，原有 fence、个人页面
保留，业务 HTTP 直连为零。首轮审批前重启后，新任务虽交付但报告受阻，该失败继续保留；
后续原生运行通过，但独立可复现的清理回归不能确证首轮失败的具体原因。

另一个独立注册的一次性授权 lab 使用原设置／设备控件：审批等待时退出登录，决策被拒且没有
填写；观察到填写后删除授权，取得签名撤销回执，清理任务页面、进程和运行时文件，保留个人
页面、持久 Cookie、不可变本地历史及安装身份，原写入仍为 `unknown` 且不重放。使用同一
profile 新启 main，撤销状态、历史、Cookie 和 unknown journal 均保留，不启动 Controller，
没有安装新授权时检查新授权也被拒绝。该证据属于 local-test profile；退出后再次以 local-test
启动不证明 node-managed 模式的锁定重启语义。最初 lab 配置未开启浏览器工具，作为 fixture
配置失败保留；修正后开启的是工具本身。

以上为源码 main、mock Gateway 和本地加密 Relay 的证据，不代表 TEST1 或安装包 A06 全部
完成。`4615ad82` 的四个制品按原摘要保留，尚不包含本次清理修复；刷新候选的验证另行记录。

刷新后的 `9e372018` Mac ARM64、Linux x64 候选包含相同的 207 文件 Controller 清单
（18,737,017 字节）。Mac 通过九组 renderer／activation／Relay 检查、主进程强制终止清理，
以及用户 Applications 中独立 DMG 安装副本的七组同 profile 检查；受限包内 Node 探针也通过。
Linux AppImage 通过八组 work2 真实 provider 检查及主进程强制终止清理。新 deb 的可执行文件、
ASAR 和 Controller manifest 与该 AppImage 相同，不宣称已验证包管理器安装或再次完整运行
离线 GUI。系统 Mac 应用未更换。新制品和证据摘要已集中索引，先前性能、离线及跨机证据继续
限定于各自原候选。

另一个源码原生 fixture 通过 16 组检查，包含独立 renderer 进程中的跨源 HTTPS iframe。
Controller 点击后异步创建字段，在有期限的 snapshot 轮询中取得 ref，`page.type` 输入后
观察到该 frame 内真实值正确。个人页面不出现在任务 tab 清单，也未附加调试器；自有 popup、
页面保留／接管及清理仍通过。前两次将固定 350 ms 等待视为动态就绪依据，未找到字段而失败，
继续保留记录。该项扩展 A02／A03 源码覆盖，不代表完整安装包站点／操作矩阵通过。work2
候选 Gateway 已再次停止，真实 provider 配置保持完整，临时 AppArmor、显示及密钥环资源
均清理，GNOME 保持锁屏。生产身份、镜像、配置、完整挂载条目、网络及启动时间仍与基线一致。
最初按挂载列表顺序比较失败，按目标路径逐一比较完整条目确认只有顺序变化。TEST1、矩阵
剩余项、原生目视／离线 GUI、广域网／分块及成对回滚与 P3 后旧路径删除仍待完成。

后续 A04 验证在 `9e372018` 之后发现真实缺口：通过原 ClientStore 取消排队任务后，其原生
acquire 仍会随后完成。现本地取消信号会移除等待项，抑制该已取消任务的后续命令，其他任务
仍可执行。另一个先红后绿的回归确认：在 `onStopped` 内立即交接槽位，会碰到 supervisor
尚未结束的 stop promise；现 FIFO 等该 promise 完成后才释放。桌面测试 659 通过／1 跳过；
加密原生排队取消场景九组通过，审批等待期间取消活动任务六组通过，另一排队任务使用新
Controller 完成，未发生字段填写。直接原生 fixture 的 18 组通过，包含 32 个等待 acquire、
第 33 个在 journal／派发前拒绝、取消全部等待项但保留活动租约，以及跨源动态控件效果。

两次取消失败尝试和中间的 fixture 失败继续保留：Gateway 取消可能返回 `unknown`，传输交付
本身不证明新任务取得页面。成功 fixture 在证明没有原生派发后，仅核对解除本次精确的取消
acquire，再检查新任务真实页面；此前所有 unknown fence 保留。本修复在下次刷新候选前仅属于
源码验证，已验证的 `9e372018` 安装包尚不包含它。
原任务的取消标记在 running 核对及存储重开后仍保留，其他身份不能读取，新授权会话仍拒绝
该任务；新的显式任务使用不同本地 ID。成对回滚除既有写入 fence 外，还必须保留停止意图；
忽略取消 metadata 的旧二进制尚未取得回滚资格。

刷新后的 `05fa3c1a` Mac ARM64 和 Linux x64 候选现已包含取消修复，两端六组安装包取消检查
均通过：原待审批请求被拒，自有执行资源清理，从实际包内 SQLite 存储读到持久取消标记，
另一显式任务成功且个人页面、既有 fence 保留。Mac 另通过九组 renderer／activation／Relay
检查，以及用户 Applications 中独立且校验过的 DMG 副本七组同 profile 检查，受限包内 Node
探针也通过。Linux AppImage 通过八组 work2 真实 provider 检查，包含 renderer 沙箱验证；
deb 的可执行文件、ASAR 和 Controller manifest 与 AppImage 相同。四个制品摘要及 17 份证据
已建立私有索引。首轮安装包取消观察器在 Playwright 求值 VM 中使用了不支持的动态 import，
该失败记录保留；修正后直接读取内置 SQLite 模块，未改变产品执行。

系统 Mac 应用及 work2 三个生产容器、配置、挂载、网络、启动时间基线均未变化。候选 Gateway
已停止，临时 AppArmor、显示、密钥环及候选进程均已清理，GNOME 保持锁屏。本轮未重复
当前包的主进程强制终止和完整离线 GUI，先前结果继续限定于其原版本。TEST1、剩余安装包
操作／新旧节点矩阵、原生目视／离线 GUI、广域网／分块及保留取消标记的成对回滚仍待完成；
D2 旧路径删除仍须在 P3 之后。

扩展的真实 provider 安装包操作检查发现另一处 Gateway 展示缺陷：
`workflow_result_presentation` 会另开同地址页面，丢失已验证的 DOM 状态。客户端适配器现观察／
选取已有页面，拒绝缺失或已变路由，显式新打开和后端语义保持不变。回归用例先复现替换问题；
修复后浏览器相关包、race、工作流测试、vet 及 Linux 构建通过。未改动的 `05fa3c1a` Linux
安装包配合该隔离 Gateway 修复，能够保留下拉框和延迟点击的真实效果，但整体运行仍失败：
Controller 原始快照中的段落文字及选中项在公开投影中丢失，iframe 点击改变了 frame，而稳定
等待只观察外层页面。这些缺陷仍在修复，任务交付或成功文案不构成工作流完成证明。首版操作
fixture 还错误要求每次低风险点击都必须审批；另一处错误假设跨源子域必定使用不同 renderer
进程。两项失败观察均保留，跨站 frame 的验证待完成，生产二进制没有变化。

后续 Gateway 修复保留上述快照字段，并将 frame 语义纳入稳定等待。先红后绿的确定性测试覆盖
文字／选中项／禁用状态丢失，以及 frame 真实效果与仅 ref 编号变化的区别。浏览器相关包、race、
所有 browser agent／ToolHub 测试、vet 及 Linux 构建通过。首轮 focused host 测试未设置规范
`TMPDIR`，触发既有私有路径校验；环境修正后通过，两份日志均保留。

实际 `05fa3c1a` Linux AppImage 和独立安装的 Mac ARM64 候选现各通过六组 work2 真实 provider
检查：运行时、下拉框、延迟动态控件、使用独立 renderer 的跨站 iframe、自有弹窗生命周期、
正常退出。四种操作均检查原生效果及工作流完成，个人页／此前 fence 保留，业务 HTTP 直连尝试
为零。最终运行未开启 Controller 诊断观察器；两端使用同一隔离 Gateway 修复，其 SHA-256
单独记录，桌面制品未变化。Mac 使用独立注册 lab 和 SSH 本地转发，不代表 TEST1；各任务耗时
只是单次观察，不能当作分位数性能测试。

中间的弹窗检查错误要求所有自有标签页都在正常释放后保留；§5.4 规定保留当前会话视图并清理
其他标签页。修正后在运行期间观察到属于任务且有沙箱的弹窗，再检查弹窗清理和父页面保留。
此前失败尝试均已归档。两个候选 Gateway 已停止，SSH 转发及临时 AppArmor／显示／密钥环／
进程资源均清理；work2 三个生产基线仍完全一致，GNOME 保持锁屏。TEST1、其余操作／新旧节点／
安装矩阵、广域网／分块计时及成对回滚／P3 切换仍待完成。

现已从干净的 detached 源码 `d4eae4c6` 组装匹配的 Mac ARM64 DMG／ZIP、Linux x64
AppImage／deb 与 Gateway 二进制。Controller 仍为 207 文件／18,737,017 字节，manifest 为
`2f7d00277cda633773229752661989942cffcead15997c2ed11ea5d6e4dc048a`。独立安装的 Mac 副本
与 `05fa3c1a` 的 ASAR、WebChat、local-preview 和 Controller 文件哈希完全相同；变化为 helper
及 manifest 的源码版本。系统应用未替换。Mac 安装后通过 7 组验证，覆盖原面板／标签／隐藏／
加宽交互与 Relay 阻断恢复。

实际新旧候选已完成同一 profile 的成对升级回退：Mac 经过本地加密 Relay、使用 mock provider；
同机 Linux 经过 work2 隔离实验环境、使用真实 provider。旧桌面版本为 `05fa3c1a`，回退时恢复
各实验环境原 Gateway。新 Gateway 哈希分别为
`383a7fedbe8a58d467a301ca792f8418dee93a016cec85f5f2ef91d22f9e0b27`（Mac 实验环境的 Linux ARM64）
和 `25edecb42da4885fdfaf3d509c7cc2d365f5c43d1582b27e6a12eed6e4d89124`（Linux x64）。替换前先
停止写入方，没有用旧副本覆盖身份、数据库、凭据或回执状态。两端各准备阶段通过 4 组、升级和
回退各通过 7 组。已实际填写的字段因本地响应丢失形成 unknown，并贯穿整个过程保留。冷态及
重启检查保留 installation、包含升级后新增消息的历史、未发送草稿、个人 Cookie、
journal 行与取消标记；本轮原有文件清单为空，不据此声称附件内容已验收。不同的新显式任务仍可完成。在实际安装包 forwarder 上构造新 acquire
命令 ID，仍无法绕过原 unknown 或取消任务，原生调用增量为零。这只覆盖所测版本组合，早于
取消修复的桌面版本仍不具备回退资格；完整 A13／P4 切换仍依赖 P3 和 D2 删除。

保留干净组装时遗漏 workspace 依赖副本、夹具草稿 scope 字段错误、过早读取观察器以及 Linux
在 Controller 就绪前采样 fences 的失败。另一次真实 provider 的打开网页任务返回工作流准备
失败，未发出原生调用；确切原因尚未建立，独立诊断 Gateway 尝试及随后未改动的干净候选均
成功。诊断产物单独归档，最终升级／回退使用干净发布二进制。已送达的失败消息不计为浏览器
动作成功，也未为让比较通过而核销 unknown。TEST1、其余矩阵／原生界面／离线／WAN 门禁及
生产验收仍保持未完成。

刷新后的 Linux AppImage 另通过 8 组常规真实 provider 验证，覆盖 renderer 的 Seccomp／
NoNewPrivs／用户命名空间隔离、实际审批填写、原界面与 Relay 恢复。首次常规运行在 Controller
加载前取到了空 fence 基线；夹具改为等待 Controller 就绪后通过，原 unknown 始终保留。deb
私有解包后的可执行文件、ASAR、helper、manifest 与 AppImage 相同，不等同于包管理器安装
验收。work2 两个候选 Gateway 与本地 Mac 候选 Gateway 已停止；候选／X11／keyring 进程及
两个精确的临时 AppArmor profile 均已清理。生产容器 ID／镜像／配置／HostConfig／完整挂载／
网络／启动时间及真实 provider 配置均与原始基线一致，原 GNOME 会话仍锁定。四份产物哈希与
分范围的成功／失败证据记录于私有 `candidate-d4eae4c6-index.json`；未部署、未替换系统应用，
也未删除旧路径。

随后在实际 Mac 安装包私有副本上仅移除 Controller manifest，发现 `d4eae4c6` 在本地 Controller
不可用时仍依据远端资格报告启用浏览器入口，保留这份 A01 失败证据。源码已把本地 bundle
校验接入现有能力投影及原入口的禁用状态，保留独立的文件／邮件／设置资格，也不能恢复已
过期的远端授权。另一项红测发现，校验失败后的清理会重新暴露旧 manifest 缓存；失败时清空
缓存后修复。3 项红测转绿，Desktop 661 通过／1 跳过，原 LocalWorkbench 38 项通过。此修复
尚待刷新安装包及原生缺失／损坏／恢复验证，旧 `d4eae4c6` 包的结论不包含该修复。未改动 UI
组件、传输 schema 或数据库 schema。

重新从干净源码构建的 `a9dcbb98` Mac／Linux 包均通过实际缺失 manifest、文件损坏和恢复包
验证（每平台分别 5／5／4 项）。原浏览器入口保留并正确禁用，原文件／草稿 IPC 保存的新附件
SHA-256 为 `11b27d84cdd6cb110272d2e7143d7e1ef2bf6c7d633919325e362bd0c11fa663`。Mac
成对回退至 `05fa3c1a` 与旧 Gateway 后，附件字节及原未决写入／取消记录均保留。Linux 同样成对
回退至旧客户端与原 Gateway，4 项检查通过。

`a9dcbb98` 仍不可标记为可验收：Mac 渲染崩溃／重载和关闭／激活检查通过，但后续 Relay
中断触发能力通知反馈循环，并导致渲染进程内存耗尽。本地能力重投影调用了连接生命周期处理，
该处理再次暂停 Controller 并重新投影能力。有限回归测试复现了 20 次多余生命周期调用。源码
已分开本地能力通知与连接生命周期事件；28 项专项测试及 Desktop 662 项通过／1 跳过。此修复
仍须重新构建干净安装包，并重复组合的渲染恢复／Relay 检查；保留失败包、日志和证据。

干净源码 `81f796f4` 已重建四份产物。独立安装的 Mac DMG 通过相同的渲染恢复、关闭／激活、
Relay 阻断恢复及原面板组合场景（9 组）；work2 x64 通过真实 provider 普通任务／Relay／沙箱
场景（8 组）。两平台均基于同一附件检查点重跑实际缺失／损坏／恢复副本（5／5／4 项），原
入口、草稿、附件字节及持久化 fence 均保留。测试现在可显式复用该检查点，在后续候选间验证
而不替换数据。新 deb 私有解包后的可执行文件、ASAR、helper 和 Controller manifest 与 AppImage
一致；这不等于系统 dpkg 安装验证。干净构建的 Gateway 与 `d4eae4c6` 二进制仍逐字节一致。

`candidate-81f796f4-index.json` 记录四份包哈希、干净源码版本、Gateway 哈希及分范围证据。
Controller manifest SHA-256 为
`cf2ff9f9fc8b9bdc4c78abbf1c4edffec21b264129d035929dc7dcf7512d4e7b`。测试专属 Gateway 已
停止，候选进程、私有 X107 显示及精确临时 AppArmor 规则均已清理。work2 三个生产容器的 ID、
镜像、配置、HostConfig、完整挂载、网络和启动时间均与原始基线一致，真实 provider 配置及
锁定的 GNOME 会话保留。TEST1、旧／混合 peer／LAN 矩阵、剩余原生／离线及计时门禁、完整
P3 和 D2 删除仍未完成。未安装到生产环境，也未推送。

实际 `81f796f4` 客户端连接干净构建的 Controller 引入前 `b5c21e14` Gateway 时，A01 失败：新
helper 拒绝完整的旧操作表，导致始终未连接。私有响应端配置仅去掉旧二进制不认识的五项操作；
测试后已恢复新 Gateway／helper 文件并停止测试 Gateway。该失败与上述同代检查成功分别保留。
源码现已加入 §7 的 Controller 显式协商，三项红测转绿，完整操作表、双向准入、独立文件能力、
完整 `iscpworkbench`、专项 race、vet 及 Gateway ISCP 测试通过。首轮 Gateway 测试中已有的有界
回执清理测试停在 274／276；未修改回执代码，单项及整个 ISCP 组复跑通过，首轮失败原因仍未
确认。新的干净安装包及原生混合 peer 复验待完成。

干净 `ac57fa8b` 包及 Gateway 已通过同代 Mac 渲染恢复／Relay 场景（9 组）和 Linux 真实 provider／
沙箱／Relay 场景（8 组）。原生跨版本检查使用实际的 Controller 引入前 `b5c21e14` 客户端与 Gateway
二进制：新客户端／旧 Gateway、旧客户端／新 Gateway 在两平台各通过 5 项。仅禁用浏览器，
保留原入口与拒绝操作；文件／设置、附件字节、草稿及原持久化 fence 均保留，未发生业务 HTTP。
恢复为新版本组合后，入口重新启用，两平台均通过 4 项附件与数据保留检查。

每个二进制须使用它支持的资格操作清单。Mac 旧客户端首轮用了新的私有 helper 配置，五个未知
操作名触发旧版严格配置校验失败；保留该夹具失败。修正后的旧 peer 启动配置只去掉这五项，身份、
授权和数据不变，测试后恢复原 helper 文件；未放宽校验。上述结果明确以冻结的 `b5c21e14` 为
兼容基线，不声称任意中间开发包均可相互兼容。

四份产物哈希及分范围测试／配置恢复／清理证据收录于 `candidate-ac57fa8b-index.json`；Controller
manifest SHA-256 为 `f8e7eac1ae2aa805c5b70a015723d231f77e5bc8b5838329ef021a1e9b18fd4f`。
ASAR 与 `81f796f4` 逐字节一致，helper 和 Gateway 包含协商修复。Linux deb 仅完成私有解包后的
payload 一致性检查。测试 Gateway 已停止，候选／X107／keyring 进程及精确临时 AppArmor 规则
已清理，三个生产容器基线、provider 配置及锁定的 GNOME 会话保持一致。TEST1、LAN-only、剩余
故障／原生／离线／计时门禁及 P3／D2 切换仍未完成。

未改动的 `ac57fa8b` 包新增通过 Mac（mock provider）和 work2 Linux（真实 provider）各四种
加密 ISCP 场景：乱序分块、将末块响应延迟 31 秒使其超过 Gateway 期限、返回错误 offset，以及
篡改分块字节使结果哈希校验失败。显式启用的 `run-client-controller-chunk-qualification.mjs`
在实际包主进程中注入响应故障，未替换 ASAR、Controller 或 Gateway 文件。合成页面在审批后
实际填入时改变标题，使真实写操作返回 79,434–79,436 字节、包含 JSON 转义字符的结果。正常
乱序传输完成工作流；三种失败均仅发生一次实际 fill／input 事件，保留沙箱页面并释放 lease，
原请求持久化为 `unknown`，没有助手成功答复，也没有自动重放写入。reconcile 读取同一请求，
没有提交新任务。其他 ISCP 读取成功，业务 HTTP 尝试为零。

`verify-client-controller-chunk-receipts.py` 在两端程序停止后独立读取保留文件。回执核对确认：
Gateway 与桌面写操作记录仍为 `completed`，原任务／digest 一致，
Gateway 完成时间早于首次 chunk 请求。这一已完成动作与保守的工作流 unknown 结果分别记录。
通过实际包 forwarder 的本地探针另验证了重复命令复用 descriptor、不同 digest 被 fence 拒绝、
末块可重复读取，以及其他任务／命令／结果或越界 offset 被拒绝；明确不把这些本地探针计为
额外的加密传输请求。源码检查中 16 项 forwarder 测试及 Gateway `TestISCPController` 组通过。

保留首轮夹具失败：已有执行路径返回持久化 unknown，夹具却要求失败文本，后续又错误等待
另一种终态；Linux 首轮还在认证连接完成前读取桌面状态。修正后的断言核对实际持久化任务及
写操作回执，启动时等待原连接状态。独立回执读取脚本另适配了 Python 3.9 对 Go 纳秒时间戳的
解析限制。八份最终原生结果、两份持久化回执比较及清理／保留证明已索引到
`candidate-ac57fa8b-index.json`。两个测试 Gateway 均停止，候选／X107／keyring 及临时 AppArmor
资源已清理；生产容器、provider 配置和锁定的 GNOME 会话保持原始基线。本轮只补充 A07／A08
中的转义大写操作结果范围，不代表截图、10 MiB、容量、过期、所有故障组合、TEST1、离线／原生
安装或公网 WAN 时延门禁已完成。


安装包截图验收暴露了独立的视觉流程缺陷：进入 `browser.visual_inspect` 参数绑定之前，展示阶段
丢掉了可信的页面与快照引用。现在仅在请求视觉检查时保留这两个引用；检查结束后及普通展示仍然
只保留结果 URL。三类流程的回归验证冻结的阶段转换，并证明伪造的页面、代次和摘要参数会被当前
可信值替换。工作区修复版 Gateway 配合未改动的 Mac 安装包，已通过 16 个加密分块交付
391,703 字节 PNG，图片和文件哈希一致；这不是干净源码发布候选的结果。

work2 Linux 在修复参数绑定后进入截图执行，但隐藏页面的 CDP 截图会等待到 10 秒后 MCP 关闭目标。
仅修改 `captureBeyondViewport` 仍然失败。诊断中使用 `stayHidden`/`stayAwake` 的本地
`capturePage` 请求，将范围缩小到 1×1 像素后，原始 CDP 截图在 80 毫秒内返回 412,276 字节 PNG
（单次样本），交付文件哈希一致；本地提示请求的图片被丢弃。源码现仅在任务和会话校验后的隐藏
截图中加入该提示，原 CDP 参数、图片、错误和截止时间仍是最终依据，没有增加面板、焦点或窗口
可见性操作。可选安装包截图验收记录采集元数据、MIME/尺寸、分块重组与文件哈希，以及展示状态
保持情况。失败尝试和诊断参数覆盖须单独保留，待干净源码配对候选复验后才能计入验收。


干净源码 `d5fb3d80` 的 Mac DMG 独立安装通过全部 7 项截图检查，包括隐藏视图、面板、窗口与焦点
保持，以及原始 PNG 精确交付。Linux 首次干净安装包截图仍超时；第二次增加本地采集观察后通过，
1×1 提示请求在 4 毫秒完成，CDP 在 87 毫秒完成。两次证据均保留：单次提示仍不够可靠。源码进一步
改为在原 CDP 命令完成或失败前，每隔 50 毫秒请求一次不重叠的 1×1 画面；迟到的本地结果不能继续
安排请求。图片、格式、范围和 MCP 截止时间仍由同一条原始命令决定。新增生命周期回归覆盖请求
未完成、成功和失败；该完善版仍待干净安装包复验。

未变更的 Gateway 代码已通过 Linux 全量测试（6,301 个测试节点、216 个跳过）、build 与 vet，
3,409 个冻结源码文件的前后哈希一致。Mac 全量尝试保留环境失败：Unix socket 路径过长、随后
`/tmp` 为符号链接；使用短的真实路径后 `cmd/sparkclaw` 通过。依赖 `/dev/shm` 的测试仍须在 Linux
运行。桌面 663 项通过、1 项跳过，WebChat 构建通过，双语文档检查 145 个文件。Mac 原生视觉观察
被桌面锁屏阻止，其等待超时单独保留。


干净源码 `c6948132` 候选通过 Mac DMG 截图场景（7 项）、work2 Linux AppImage 三次独立启动
（每次 7 项截图检查），以及原流程／Relay／UI 回归（Mac 9 项、Linux 8 项）。Mac 的
391,703 字节 PNG 经 16 个分块交付；Linux 的 412,276 字节 PNG 经 17 个分块交付，三次图片哈希
一致。交付文件均与真实 CDP PNG 一致，采集期间隐藏视图、面板、窗口和焦点不变。原生子进程
清理、任务页面保留、既有未知写入围栏及零业务 HTTP 旁路均通过。最终完善版桌面测试 664 项
通过、1 项跳过；Gateway 源码及两种 Linux Gateway 二进制均与已完成全量测试的 `d5fb3d80`
逐字节一致。四个候选产物、哈希和分项回执记录在 `candidate-c6948132-index.json`。私有 deb
载荷与 AppImage 解包内容一致，这不代表系统安装验收通过。Controller 清单 SHA-256：
`1194ecb3c1ea9fff2fc0afb89b06f21463b578f248f217c22c0719941f3ac31c`。

**环境事故：** work2 共享根文件系统在候选解包期间耗尽空间，测试缓存增长是实质性因素。
PostgreSQL 日志在 11 月 9 日 17:43:14 UTC 报告 ENOSPC，17:44:07 出现 checkpointer PANIC；
Docker 自动重启也因空间不足失败。确认没有运行进程、保留源安装包并记录哈希后，清理了 12 个
本任务可重建的 app／deb 解包目录，释放 8,769,241,088 字节。客户端数据、证据和压缩安装包均
保留。最终环境保持检查发现生产数据库停止；必须保留该失败回执，不能声称生产运行状态未变。

核对原容器 ID、镜像、配置和完整挂载一致后，于 17:49:57 UTC 启动了同一个 PostgreSQL 容器。
数据库恢复健康，只读事务返回 `1` 及 `pg_is_in_recovery() = false`。Gateway／WebChat 运行
基线不变；PostgreSQL 的启动时间、网络端点 ID 和 MAC 已变化。没有重建容器、修改 schema／
数据卷或重放事务。检查证明服务可用，不证明中断业务请求的完整性。恢复日志和前后回执已进入
候选清单。测试 Gateway 均已停止，临时原生进程和 AppArmor 资源已清理，原 GNOME 会话仍锁屏。
共享磁盘发生 ENOSPC 时应立即检查生产健康，并在继续解包前保留至少 4 GiB 空间。TEST1、
10 MiB／容量／过期、其余故障／原生／离线／公网时延验收及 P3／D2 切换仍未完成。

未改动的 `c6948132` Mac 独立安装包与 work2 Linux 私有包新增通过两种结果状态场景：缓存满
（每平台 7 项）及结果过期（每平台 6 项）。显式合成占位将真实缓存填满至 20 MiB，未修改容量
限制。审批后的 fill 在原生执行及本地写日志创建之前被拒绝；Gateway 动作围栏为 `failed`，
外围执行仍保守地保持 `unknown`。释放会话及其他 ISCP 读取仍可用。等待原始 60 秒真实时间
到期后，过期缓冲区清零；重新提交、单独审批的新任务正常完成，恰好执行一次 fill，原任务没有
被重放。

结果过期场景先完成真实审批写入及日志持久化，再仅将结果缓存时钟推进 60,001 毫秒，并立即
恢复时钟。加密 chunk 读取返回不可用，工作流变为 unknown，两端持久化写记录仍为 completed。
再等原内存命令记录按真实时间到期，本地重复命令探针仍返回 completed／结果不可用，没有再次
执行；该最后探针不计为额外加密传输请求。两平台程序停止后，独立读取器核对保留的 Gateway
与桌面文件，并确认容量拒绝对应的本地写日志不存在。

另用合成 UDS 响应验证实际安装包 Electron／ASAR 解析器：10,485,760 字节 UTF-8 JSON 正常
接收，多一个流式字节即拒绝，不会截断后报成功，后续健康读取仍成功。这不代表浏览器／MCP
产生或 ISCP 传输了 10 MiB 结果；MCP 的 8 MiB 内层限制不变。新增两项源码回归覆盖该边界及
固定到期缓存计数，桌面全量 666 项通过、1 项跳过。产品二进制及原 UI 未变，分项回执与夹具
哈希已补入同一候选索引。测试 Gateway 已停止，临时原生进程及 AppArmor 资源已清理。新的
work2 检查验证恢复后的运行稳定性及原配置／挂载，同时明确保留此前 PostgreSQL 启动时间／网络
变化和失败的环境保持回执；可用磁盘为 8,281,169,920 字节。TEST1、其余故障／原生／离线／公网
时延证据及 P3／D2 切换仍未完成。

同一组包另通过 Mac 和 work2 的最终日志保存失败验收（各 7 项）。故障仅让一条审批后 fill 的
日志最终保存方法报错，包括随后尝试保存 unknown 的调用，不填满文件系统。页面恰好发生一次
input 事件，此时持久化行仍为 dispatched。本地并发重复命令共享未知结果，不同 digest 被围栏
拒绝，没有第二次原生写入。加密传输的原请求不能报告成功，所属执行进程停止；同一会话即使
换新命令 ID，也在原生准入前被拒绝。

正常关闭后，磁盘仍保留原 dispatched 行。使用同一安装包及数据目录重启后，该行转为持久化
unknown，命令／digest／所有者／任务身份均不变。重启没有触发原生调用，新命令仍被拒绝，
此前未知写入围栏保留，其他 ISCP 读取可用。停机后的独立读取器确认 Gateway 动作围栏、桌面
日志及外围执行均为 unknown。重复／新 ID 探针明确属于本地调用，只有原工作流经过加密传输。
两个测试 Gateway 均停止并还原，临时原生进程／AppArmor 资源已清理；work2 恢复后的健康与
配置检查通过，可用空间为 8,298,221,568 字节。上述可选夹具未改变产品二进制或 UI，其余验收
及切换门禁仍未完成。

未改动的 `c6948132` 包现已在两平台各通过 5 组仅 LAN 验收。隔离的证书固定 HTTPS 身份服务与
独立保留的 LAN 数据目录驱动真实 main／preload／UI。原个人标签页、地址导航、隐藏／重开及
宽度控件正常，页面保持沙箱且未附加 debugger。本地 Controller status 与旧反向命令探针分别
得到类型化 503／403 拒绝，没有启动 Controller 或创建适配器；合成后端未收到浏览器主机授权
或执行派发。以同一数据目录重启后，安装身份、加密登录、附件字节及未发送草稿均保留，普通
LAN owner 读取成功。这是客户端 LAN 准入／个人浏览证据，不是真实 Gateway 工作流或 TEST1
结果；既有 ISCP 数据目录未改动。A01 现明确区分 §3 已规定的个人浏览授权例外，不能因 LAN
不支持自动化而禁用个人浏览入口。

保留首次 Mac／Linux 导航超时：打开面板本身会创建空白页，夹具在随后单独请求的标签页仍在
被选中时提交了地址；等待新标签页在渲染器中完成选择后，未改动的包通过。Linux 另一次启动
脚本的版本替换留下错误夹具文件名，在应用启动前失败。两类失败与成功原生证据分别保留。
私有 TLS 监听器、候选进程及临时 AppArmor／X11 资源均已清理，生产恢复后状态检查通过。

独立的 work2 只读观察确认后端浏览器、Controller 与 App-CLI executor 服务仍运行。此前
30 分钟的保留执行台账记录 Gmail 29 次、Outlook 25 次、QQ 29 次 `collect_page` 完成，待释放
项为零。进程／聚合台账只证明恢复后的采集仍有进展，不证明入站消息完整性、邮件交付或中断
任务已补回；该检查没有派发邮件操作。

最大结果的加密传输现在与此前 UDS／解析器验证分开测量。显式启用的夹具在真实审批填写及
completed journal 之后，为结果缓存中的 title 加入合成填充，使完整 JSON 恰好为 10,485,760
字节。这是合成缓存数据，不是 10 MiB 原生浏览器／MCP 输出。未改动的 `c6948132` Mac 安装包与
work2 Linux 包各通过 6 项检查：320 个真实加密的 32 KiB 分块回复、完整大小／哈希校验、一次
原生填写、保留写入记录、释放及普通 ISCP 读取。由于此前的存活结果与最大结果并存，剩余空间
不足下一次 10 MiB 预留，后续页面读取在原生执行前被拒绝。送达阻塞说明不代表工作流成功。
首次 Mac 夹具错误要求整条工作流成功，其失败证据继续保留。

两次 Mac 样本为 12,893／12,827 ms，work2 同机样本为 9,717 ms，测量从桌面结果描述符就绪到
收到同任务下一次 execute，包含 Gateway 校验及后续调度，不是纯网络耗时。测得的最大编码信封
为 44,008 字节。这些样本不构成 WAN 分位数或 TEST1 结果。独立停机读取器确认两端 completed
写入记录及后续请求在派发前被拒绝；6 个源码边界／协议测试与 145 文件文档检查通过。
产品二进制、预算及原界面未变更。

同一最大结果夹具在已有 Mac→work2 隔离路径经 SSH 本地转发时**失败**：原有约 30 秒预算结束前，
只观察到 194 个分块回复／6,356,992 个原始字节，没有完整哈希验证结果或后续 execute。实际填写
仍只发生一次，两端持久化写入记录保持 completed，整条执行为 unknown，释放完成。独立停机检查
确认上述状态，不跨主机比较墙钟先后。这是保留的传输验收失败，不能记为大结果成功，也尚未证明
延迟来自哪个网络或传输组件；最大结果的跨机器耗时门槛仍未通过。

本轮使用的隔离 Gateway 均已停止并恢复原二进制，SSH 转发已关闭，新增 unknown 执行保持原样。
work2 恢复后的配置、挂载及健康检查通过，可用空间为 8,240,865,280 字节；此前生产 PostgreSQL
事故及运行时变化继续保留。TEST1、其余故障／原生／离线／WAN、成对切换和 D2 删除仍未完成验收。

第二次跨机器失败启用了安装包内 helper 已有的私有延迟记录，并采集有界、无业务内容的桌面分块
计时。观察到的 195 个分块 RPC ID 均匹配 helper 的四个阶段；原预算结束前返回 6,389,760 个原始
字节。实际协商为四块并行、每块 32 KiB。此单次运行中，请求授权阶段平均 230.94 ms，发送前
授权阶段 253.23 ms，helper 的处理阶段 1.94 ms，桌面 forwarder 0.284 ms。授权阶段包含互斥锁
等待、网络与证明校验，各调用会重叠，不能相加或称为网络 RTT；本次未采集 Gateway 阶段。
分析器只确认已观察分块的阶段关联完整，仍明确保留 `native_qualification_passed: false`。

保留的 helper 配置确认该路径为 **local-test／local-lab**。其 `GrantLifecycleClient` 在持锁期间
等待新的授权网络检查，这是本测试路径中已经测得的瓶颈；正式 `node-managed` 客户端另有实现，
会合并同一授权代际中重叠的新鲜检查。本地测试结果既不能证明，也不能否定节点管理路径的最大
结果性能。两次原生失败、全部 unknown 执行与原预算均继续保留；不能为了把该测试变绿而改变
正式授权契约或专门优化旧测试路径。后续性能证据须标明实际授权模式，并覆盖节点管理路径；
TEST1 仍是独立要求。

现有夹具增加显式 `SPARKCLAW_CONTROLLER_CHUNK_TRACE=1` 观察开关，另有
`analyze-client-controller-chunk-trace.py` 可复现分析；读取现存证据不会改动应用或 Gateway 状态。
隔离 Gateway 已恢复并停止，转发已关闭，work2 恢复后检查通过，可用空间 8,194,330,624 字节。
产品二进制、UI、超时及授权校验均未修改。

后续验证在 work2 新建了独立的 **node-managed/production** 部署。独立构建的 ISCP
`f6037224` 公共双工 Relay 使用持久 PostgreSQL、分离的签名身份、固定 TLS 信任、操作员批准的
服务注册、加密 issuer 转发及 ControlV2。issuer、forwarder、Gateway 与已安装客户端仍来自
干净的 `c6948132` 源码/二进制。本轮通过 SSH 回环转发访问 work2，不能视为 TEST1 证据；
没有替换生产软件包或生产授权数据库。

未修改的 Linux 包内 helper 以明确标注的文件密钥完成邀请注册。另行运行的已安装 Mac 使用
原生钥匙串完成注册/对账，并以同一选定配置重新打开原工作台和客户端 Controller；四项原生
就绪/存储检查通过，没有业务 HTTP。初始环境与夹具失败继续保留，包括 PostgreSQL 18 数据挂载
布局、配置编码/字段投影、注册前等待已登录工作台、读取过时能力快照。另有一次原生注册在服务端
注册完成后、连接配置写入前失败，原因尚未分类；随后使用同一邀请、安装身份和设备密钥对账，
没有换身份或授权。重启成功不能证明此前失败的原因。

两轮 Mac → work2 的节点管理最大结果测试各通过六项检查：320 个真实加密的 32 KiB 分块、
10,485,760 字节完整校验、一次实际批准的填入、持久 completed 写入记录、正常 release 与无关
读取。结果仍为**原生填入完成后人工补齐的缓存数据**，不是 10 MiB MCP 输出。下一次读取因容量
不足在原生派发前被拒绝；delivered 的阻塞回答不算工作流成功。从桌面结果描述符就绪至收到
同任务下一次 execute 分别为 25,118、25,394 ms，含 Gateway 校验及后续调度；两轮均在原预算内
完成，但两个样本不能形成 WAN 百分位结论。

私有追踪每轮均关联到全部 320 个分块 RPC，并定位实际节点管理 helper 配置。首轮请求/发送
授权均值为 56.69/82.67 ms，包含本地等待、网络和证明校验，互相重叠，不能相加或称为 RTT。
旧 local-test 失败继续按失败保留。原生验证器新增 `SPARKCLAW_CONTROLLER_NODE_MANAGED=1`，
要求没有 local-test 环境选择，重用原生注册保存的配置，并检查实际协商的 production 模式。
分析器据此读取选定 helper；独立回执读取器新增 `--cross-host`，不比较跨机时钟，也不声称
跨机时间戳能够证明先后顺序。

两轮停止后的 Gateway 记录及 Mac 日志独立验证了原任务、摘要及 completed 写入，外层执行为
delivered。隔离 Gateway、issuer、forwarder 已停止，Mac 候选进程及 SSH 转发已关闭；数据库、
历史与配置保留。生产配置、挂载、健康和启动时间符合**恢复后**基线，可用空间 7,867,572,224 字节，
此前生产 PostgreSQL 事故仍保留在记录中。已安装 Linux 的节点管理 UI、TEST1、其余故障/离线/WAN
门槛、成对切换与 D2 删除仍未关闭。


新的 Mac 安装包诊断复现了首次注册在私有运行时校验处失败：未修改的 helper 于 UTC
19:38:42.009 写入运行配置，早于原签名 Grant 的 NotBefore 19:38:42.038371808；紧接着于
19:38:42.042 发起的只读校验通过。这证明本次新复现存在激活时序问题，不能据此重建此前
已被覆盖的时间戳。原签名结果、原生密钥和待处理身份继续保留。

helper 现会在原注册 context 截止时间内等待已经认证的 Grant 的 NotBefore，再执行原有
严格运行时校验。取消／超时不发布新的连接配置；重试沿用原加密待处理结果、安装标识、
设备与 Grant。不增加时钟偏差豁免、不重新注册、不扩大有效期、不改 UI。两个回归在修复前
复现失败；helper 包、既有过期恢复和定向 race 检查通过，node-client／workbench 包及全量
Go build／vet 通过。初始测试夹具的目录权限和加密存储假设错误另行保留。新候选包及原生
复验仍待完成。

另一次未修改的 Linux 原生 keyring 注册已完成 helper 阶段并写出有效连接配置，但后续
桌面激活失败。保留原邀请／设备及失败证据；此处是不同边界，不能由 Mac 激活修复代替验收。
Linux node-managed 原生验收继续保持开放。


已构建干净 `98cb57a0` Mac DMG／ZIP 与 Linux AppImage／deb。两平台 ASAR 及全部 207 个
Controller 文件哈希均与前候选一致；仅 helper 代码及 manifest 源版本改变。独立安装的 Mac
首次注册、对原失败身份的恢复各通过 4 组；随后真实模型审批填写任务及原面板标签／收起／
重开／宽度恢复、正常退出通过 6 组。原生截图分别核对原工作台与含 Alice 的任务视图。
Linux 首次激活仍失败。

仅用于诊断的 Gateway（运行后已恢复）确认两次新的 Linux 失败均为
`workbench initiator grant ID mismatch`：持久化 peer registry 选中 NotBefore 为
19:59:35.515992712／19:59:48.171669037 的初始 Grant，而客户端持有后续 ControlV2
代数对应的整秒 Grant（19:59:35／19:59:48）。按 NotBefore 比较错误地将带小数秒的注册
种子当成更新授权。另两次诊断尝试成功，不覆盖失败记录，也不作为诊断二进制的发布验收。

issuer 投影现按已成功完成的最大 ControlV2 凭据代数选择 Grant，不依赖时间戳精度。
待处理／失败结果不替换最后成功 Grant；尚无成功 control 签发时保留 legacy 投影。
签名有效期、身份、权限范围及代数历史不变。整秒／小数秒种子两个回归在修复前失败，修复后
分别验证同一秒内两次真实签名 control 签发与前序 installed 回执。更新的隔离 issuer 及
原生验证在本检查点仍待完成。


干净 `3afcbe68` issuer 已在同一隔离节点完成验证，配合未修改的 `c6948132`
Gateway／forwarder 与安装的 `98cb57a0` 客户端。两次全新 Linux 原生注册均首次成功
（各 4 组）。停止后独立比较确认两次都实际覆盖“小数秒种子／整秒后继”场景：客户端与
registry 持有完全相同的后继 Grant，授权 revision 仍为 1。原失败 Linux 安装标识／
设备也成功恢复（4 组），其真实模型浏览器任务、原面板交互、renderer 隔离及子进程清理
通过 7 组。Mac 对更新 issuer 重开原已选配置通过 4 组，全部保持零直接业务 HTTP。

隔离 Gateway、issuer、forwarder 已停止；SSH 转发、候选进程、私有 X 显示和临时
AppArmor 策略已关闭。保留修复后 issuer 与前版本二进制，以及原节点身份、配置和持久
历史。生产配置、挂载、健康及启动时间符合恢复后基线，剩余空间 6,679,068,672 字节；
此前生产 PostgreSQL 事故仍保留在记录中。两个修复、四个安装产物、失败尝试、诊断及
原生回执纳入部分候选索引。TEST1、剩余原生／故障／离线／WAN 证据、配对切换和 P3
之后的 D2 删除继续开放，尚非发布验收完成。

更新后的 `98cb57a0` 客户端／`3afcbe68` issuer 组合又通过两轮已安装 Mac 的 10 MiB
合成缓存传输（各 6 组），仍经同一 work2 节点管理 SSH 路径。两轮均完整传输 320 个
加密 32 KiB 分块，总体哈希一致。descriptor 就绪至后续 execute 的区间分别为
25,266／25,387 ms，包含 Gateway 校验及后续处理，不是网络 RTT 或 WAN 分位数。
每轮全部 320 个 RPC ID 都与 helper 的四个 trace 阶段匹配。审批填写仅执行一次；
同任务后续 execute 在原生分派前因容量不足被拒绝，正常 release 成功，阻塞说明以
delivered 返回。这是合成缓存／线协议证据，不是原生 MCP 输出 10 MiB 或工作流成功。

同一 Linux AppImage 载荷还在新网络命名空间内通过 7 组原生 GUI 检查：仅有 `lo`、
无路由，外部连接返回 `ENETUNREACH`。一个私有 Unix socket 桥仅将原有固定 TLS
ISCP origin 接至命名空间外的隔离节点，不提供通用外网路由。观察到随包 Electron
运行时、Controller 和 MCP 均处于该命名空间。运行时探针 PATH 为 `/usr/bin:/bin`，
验证 SQLite、fetch 与 WebSocket；独立测试驱动使用明确的宿主 Node 路径。原生
libsecret、真实模型审批填写、原面板标签／收起／重开／宽度、renderer 的 Seccomp／
NoNewPrivs／独立用户命名空间及正常退出均通过，零直接业务 HTTP。已查看原工作台
及含 Alice 的独立任务页截图。此项证明当前 Linux 载荷的离线依赖与 GUI 启动，
不代表 dpkg 安装、Mac 离线 GUI 或 TEST1 连通性。

停止后的独立读取核对了两轮 Mac completed 填写回执，以及 Linux 全部 4 条变更回执，
均匹配原任务与摘要，执行记录为 delivered。首版读取器误认为 Linux 整个任务只有一条
变更回执；保留其失败，修正后的只读核对比较两端包含生命周期命令的完整变更集合，
没有重跑任务。隔离活动容器、SSH 转发、桥接、候选进程、私有显示及临时 AppArmor
策略均已关闭。生产配置、挂载、健康与启动时间符合恢复后基线，可用空间
6,623,543,296 字节；此前 PostgreSQL 事故证据继续保留。本检查点没有修改产品二进制
或 UI。TEST1 认证、其余原生／故障／WAN 与 Mac 离线证据、成对切换、P3 和 D2
仍未关闭。

同一 `98cb57a0` 安装包的后续取消验收在 Mac 和 Linux 均失败：原审批已失效、取消标记
已持久化，但同一会话的新任务无法打开页面。另一次未修改 Mac 包的观察确认，清理回调
`onStopped` 触发时运行时仍为 `stopping`，将浏览器能力投影成 false。随后 release
收到 503，Gateway 留下 unknown fence；之后 status 探测成功，但新的 acquire 未到达
桌面。三次原生失败、原任务及 fence 标识均保留。

运行时停止通知现移至清理、最终状态赋值及停止 Promise 清除之后；启动失败通知也在
状态设为 unavailable 后发出。排队任务因此观察到已经确定的状态，清理失败仍永久关闭
能力。可用性回归在修复前失败；停止完成／失效授权、清理失败、FIFO 和取消定向检查
23 项通过，桌面测试 668 通过／1 跳过。测试构造器／初始投影设置错误及过时的瞬态通知
计数另行保留。此修复仍须干净重建及原生取消复验，成对切换验证在此之前暂缓。

干净 `80563081` Mac DMG／ZIP 与 Linux AppImage／deb 已构建。只读 DMG 独立安装及
Linux 私有 AppImage 载荷的取消恢复均通过 6 组，随后真实模型正常任务及原浏览器面板
检查 Mac 通过 6 组、Linux 通过 7 组。旧审批不可再执行、取消意图持久化、同会话新任务
成功打开页面，个人数据和退出清理均保留。已查看原工作台及含 Alice 的任务页截图。
Mac 6,516／Linux 6,566 个 ASAR 文件中仅 `controller-runtime.mjs` 改变，207 个
Controller 载荷文件哈希全部与前候选一致。

首次新 Mac 包运行已恢复新页面，但在初始认证 fence 读取完成前采样基线，后续比较
因此失败，该结果保留。夹具现等待真实 forwarder 的连接与回执读取完成后再取基线；
首版观察器误取受限 facade，在创建任务前失败，该夹具错误及首次误用工作目录的构建
（已终止、不认定其产物）也保留。通过的复验保留此前 Mac 两条、Linux 一条 unknown
release fence。停止后独立读取证明新取消清理回执为 failed 而非 unknown，新任务回执
为 completed、执行为 delivered；没有为通过验收核销或删除此前 unknown。

保留同一节点 issuer／Gateway 二进制与身份。活动服务、转发、候选进程、临时策略和
私有显示已关闭；生产符合恢复后基线，剩余空间 5,570,560,000 字节，没有替换生产应用。
原生配对切换、更新后的生命周期／故障／离线覆盖、TEST1、剩余 WAN 证据及 P3 后的
D2 删除仍开放。配对夹具已支持节点管理配置和实际保留的附件，但尚未完成新的切换运行。

同一 `80563081` 包又在 Mac／Linux 各通过 3 组主进程强退检查。在填写审批尚未批准时
发送 SIGKILL，自有 Controller／MCP 进程组与运行时目录均清理，单次观察分别为
151／154 ms。同配置重启正常任务通过 6／7 组；只读 SQLite 核对确认原 installation、
任务 ID、请求 ID、输入摘要、上下文及创建时间不变且无重复任务。原任务仍为 running；
此项仅证明审批前强退清理和记录保留，不代表已填写后的崩溃恢复或完整 A06。

两端随后在同一 profile 上执行 `98cb57a0` 准备、`80563081` 升级、`98cb57a0` 回滚，
分别通过 5／8／8 组。准备阶段真实批准填写一次，再注入本地结果丢失并持久化 unknown；
升级与回滚保留该记录、既有历史、取消标记、原身份、Cookie、附件字节和草稿。原文件／
草稿 IPC 仍能读取附件，新会话正常执行，替换命令 ID 不能绕过 unknown 或取消限制。
此轮仅切换桌面候选，Gateway `c6948132` 与 issuer `3afcbe68` 保持不变；这是数据兼容
证据，不关闭 P4，也不抹去旧版取消缺陷。

恢复新版的 Mac 正常任务通过 6 组。Linux 首次恢复在 reconcile 查询时出现
`Backend request is unavailable`，该失败、原任务和有界日志保留，原因尚未分类。
停止后原执行为 delivered，但没有对应浏览器变更回执，不能认定填写成功。随后相同
Linux 载荷及 profile 在无外网路由的网络命名空间中通过 7 组：仅 `lo`、外部连接
ENETUNREACH，随包运行时／Controller／MCP 位于同一命名空间，固定 TLS origin 的
私有桥仅承载 ISCP；运行时 PATH 不含宿主 Node。原生 libsecret、renderer 隔离、
真实模型审批填写、原面板交互和退出清理通过；已查看两端原工作台及含 Alice 的任务页
截图。这是另一个新任务的成功证据，不将此前失败重记为通过，亦不代表 deb 安装或
Mac 离线 GUI。

停止后独立读取确认两端新增 unknown 的原命令／摘要保留，升级、回滚及恢复的 6 个
成功任务共 20 条变更回执在桌面与 Gateway 一致为 completed，执行为 delivered。
隔离活动服务、SSH 转发、桥接、候选进程、私有显示及临时策略均关闭；生产符合恢复后
基线，可用空间 5,639,798,784 字节，此前 PostgreSQL 事故记录仍保留。当前包未改动。
首次 Linux 恢复查询失败、其余故障覆盖、Mac 离线、TEST1、WAN、P3 和 D2 门槛仍开放。

针对首次 Linux 恢复查询失败，冻结的元数据观察器在未改动的 `80563081` 包上完成两轮
Linux 诊断：单独运行及与 Mac 同时运行，各通过 7 组；分别记录 479／542 条事件，
没有观察到 fetch 错误、传输关闭或诊断丢失。同期 Mac 通过 8 组，包括 renderer 崩溃后
隐藏旧视图、恢复原会话与任务，以及关闭窗口后经原 activate 处理器重开；480 条诊断事件
无上述异常。原失败任务最终返回“浏览器环境不可用”的阻塞说明，原失败仍未复现、原因
未定，不因这些新任务成功而改记通过。CUA 检查发现本机锁屏，实际 Dock 点击尚未验证，
已请求用户方便时解锁。

原生夹具现可用显式隔离节点元数据及固定归属 label 验证 node-managed Relay，持续中断
选项仅改变夹具的观察等待，不改产品超时。Linux 同一包的短暂停顿与持续中断各通过 8 组。
短暂停顿使 renderer 的 2 秒请求取消，底层调用在解除暂停后约 2,138 ms 返回 200，没有
发生会话重建。持续中断在 15,027 ms 后观察到 helper disconnected、客户端
service_unavailable，旧传输代次 1／2 关闭，恢复后的读请求使用代次 3。原任务、个人页面、
unknown fence 和原面板交互保留，没有直接业务 HTTP；Relay 最终已解除暂停。
此项发生在填写任务完成之后，不代表写入执行中的断链恢复，也不能确定此前查询失败原因。

停止后独立读取核对上述 5 个成功任务的 20 条变更回执，两端均为 completed、执行为
delivered，既有 unknown 保留。活动服务、候选进程、SSH 转发、私有显示及临时策略已关闭。
生产仍符合恢复后基线，可用空间 5,538,721,792 字节；历史 PostgreSQL 事故继续保留。
包及产品 UI 未修改。TEST1、Mac 离线／实际 Dock 点击、原查询失败诊断、剩余故障和 WAN
证据、P3／D2／P4 及所有者最终验收仍未完成。

未改动的 `80563081` Mac／Linux 包又各通过 6 组写入边界断链检查。真实模型获得一次
填写审批，页面观测为 Alice 且 input 事件仅一次；桌面 completed 回执已经落盘后，
夹具在 reverse 回复交给 helper 前暂停归属明确的隔离 Relay。Linux／Mac 分别在
15,918／15,035 ms 观察到 service_unavailable，自有执行被清理。恢复后才释放旧代次的
迟到回复：原执行为 unknown，无助手成功消息，Gateway 的同命令／摘要为 unknown，
桌面 completed 回执保持原样。不会为了让两端状态相同而覆盖本地事实或自动核销远端记录。

两端换命令 ID 的本地 acquire 探测均被 browser_write_outcome_unknown 拒绝，原生调用
增加为零；个人页面保留。同 profile 重启后仍展示远端 unknown、没有任何原生调用，
原工作台和无关 ISCP 只读请求可用，零直接业务 HTTP。已有 unknown 保留，Mac 从 3 条
增至 4 条，Linux 从 2 条增至 3 条。停止后的独立读取确认两条本地 completed、远端
unknown 及执行 unknown 的命令／摘要／身份完全对应。此项覆盖真实断链，但注入点在
本地 completed 持久化之后，不替代 dispatched 尚未完结时的崩溃／断链覆盖。

保留 Linux 首次启动器文件名错误（未启动原生应用）、Mac 控制 shim 的换行错误
（认证前中止）及 Unix socket 路径过长失败。通过的 Mac 控制通道仅允许同一隔离 Relay
的 inspect／pause／unpause，使用独立私有 socket，并已与 SSH 转发一起关闭。Relay 已
解除暂停；活动服务、候选进程、临时策略和私有显示已停止。生产符合恢复后基线，可用
空间 5,550,161,920 字节，历史事故记录不变。仅新增验收夹具和文档，产品包及 UI 未改动；
TEST1、Mac 离线／Dock、原查询失败原因、剩余故障与 WAN、P3／D2／P4 仍开放。

新增显式启用的 `run-client-controller-write-disconnect.mjs`，要求 node-managed 配置及
`SPARKCLAW_CONTROLLER_RELAY_METADATA` 指定的隔离 Relay 元数据；暂停前验证完整容器
ID 与归属 label。最终夹具还显式核对 userData 路径，并在 Relay 清理失败时继续尝试关闭
原生应用；实际运行的冻结夹具与这两处清理／断言补强分别保留在候选索引中。

新增显式启用的 `run-client-controller-packaged-main-crash.mjs`，在相同 `80563081`
Mac／Linux 包上各通过 7 组，补上更早的崩溃边界。一次审批后的原生填写产生 Alice 和
恰好一次 input 事件；夹具在桌面持久化记录仍为 dispatched 时挂起原生回复，再对实际
安装包的主进程发送 SIGKILL。自有 Controller／MCP 进程组和私有运行目录分别在
148／160 ms 内消失（单次样本）。重启前独立冷读仍与原 dispatched 记录完全相同，
没有提前写入终态回执。

同 profile 重启保留 installation、原任务身份、输入摘要、上下文和创建时间，原任务
仍只有一条且没有助手成功消息。启动将原记录持久化为 unknown，原执行也变为 unknown。
已有 unknown 保留，Mac 从 4 条增至 5 条，Linux 从 3 条增至 4 条。换命令 ID 的本地
acquire 探测被 browser_write_outcome_unknown 拒绝且没有原生派发；两端重启过程的
原生调用均为零。原 ClientStore IPC 能读取相同附件字节和未发送草稿，个人浏览器 Cookie
保留，无关 ISCP 只读请求返回 200，零直接业务 HTTP。本地探测不记作新增加密线调用。

停止后的独立读取确认两端桌面／Gateway 的 unknown 回执及执行 unknown，命令、摘要和
身份完全对应。活动服务、候选进程、SSH 转发、私有显示及临时策略均关闭，隔离 Relay
未暂停。生产符合恢复后基线，可用空间 5,564,301,312 字节；历史 PostgreSQL 事故继续
保留。运行夹具与提交源码一致，产品二进制和 UI 未改动。本项补齐填写已生效时的主进程
崩溃边界，尚不代表整个验收矩阵完成：TEST1、Mac 离线／实际 Dock 点击、原查询失败、
剩余故障与 WAN 证据、P3／D2／P4 仍需验证。

相同包又在两端分别通过 Controller 和 MCP 崩溃各 9 组检查。
`run-client-controller-packaged-child-crash.mjs` 通过
`SPARKCLAW_CONTROLLER_CRASH_TARGET=controller|mcp` 选择自有子进程；发送 SIGKILL 前核对
候选可执行文件、父进程／进程组归属和私有运行目录。夹具观察到 Alice 与一次 input 事件后
挂起真实 Input.insertText CDP 回复，此时原生调用仍在等待，持久化记录为 dispatched。
夹具不人工替换原生结果：Controller 退出实际产生 ECONNRESET，MCP 退出实际返回 503。

两种失败均在重启前持久化为 unknown，清理自有进程组、运行文件和任务视图，保留个人页。
Controller／MCP 的单次清理观测分别为 Mac 117／119 ms、Linux 123／123 ms。同 profile
重启保留原任务身份、Cookie、附件字节、草稿及此前全部 fence，没有自动原生调用或成功
消息。换命令 ID 不能绕过未知结果所在会话。另行提交的新任务在新运行代次中等待填写审批
时，使用当前传输授权但携带旧租约的本地读取被 browser_session_stale 拒绝，原生调用
增加为零。该新任务经独立审批后仅填写一次 Bob，执行 delivered，完成后的原任务视图
保留 sandbox 且 debugger 已分离。

停止后的独立读取核对四个原执行及桌面／Gateway 回执仍为 unknown，并匹配四个恢复任务
共 16 条 completed 变更回执及 delivered 执行。未核销或删除任何 unknown：Mac 从 5 条
增至 7 条，Linux 从 4 条增至 6 条。运行的冻结夹具与源码相同，产品二进制、UI 和超时
未改动。此项在此前源码夹具“进程崩溃加回复丢失”注入之外，补充真实子进程故障传播证据。
剩余授权／Gateway 恢复、TEST1、离线／安装矩阵、实际 Dock 交互、原查询失败诊断、WAN
及 P3／D2／P4 仍开放。

隔离活动服务、候选进程、SSH 转发、私有显示和临时策略均已停止，Relay 未暂停。生产符合
恢复后基线，可用空间 5,545,435,136 字节；历史 PostgreSQL 事故继续保留在证据中。

`run-client-controller-packaged-gateway-crash.mjs` 在未改动的 `80563081` Mac／Linux
包上补充实际 node-managed Gateway 故障验证，各通过 9 组。要求显式指定隔离 Gateway
元数据，核对完整容器 ID／归属 label，并在同一容器 SIGKILL／重启前后比较镜像、配置和
挂载。两端串行测试。一次审批后的 Alice 填写已生效，真实成功原生回复暂存，此时本地
记录仍为 dispatched；Gateway 退出使自有执行、文件和任务视图被清理，个人页保留，
受保护的桌面状态 IPC 被锁定。恢复后建立不同的已认证会话。

另一个任务在新 Controller 运行代次中进入独立审批，再释放真实旧回复。旧调用收束为
unknown／command_fenced，没有改变新 Controller 的 PID、运行代次或当前任务租约。
旧授权和旧绑定的本地探测均返回 503，当前授权下的旧租约被 browser_session_stale
拒绝，原生调用增加均为零。新任务经独立审批后仅填写一次 Bob 并完成。同 profile 重启
保留原未知任务／身份、Cookie、附件字节、草稿和全部旧 fence，没有自动原生调用或直接
业务 HTTP。终止后的观察区间为 Mac 18 ms／Linux 142 ms，不含 kill、inspect 和 SSH
耗时，不作为恢复延迟指标。

保留首次 Linux 观察失败：Gateway 已退出且自有运行时已清理，但会话锁定后，夹具的
renderer 状态 IPC 正确遭到拒绝。修正后显式断言该拒绝，并通过主进程 registry 只读
检查个人页保留，不修改产品授权。该失败的原任务未重提；停止后的独立读取确认它及
两个通过样本的桌面／Gateway／执行 unknown 均保留，同时核对两个恢复任务共 8 条
completed 变更回执及 delivered 执行。两个 profile 现在各有 8 条 unknown，没有核销
或删除。Mac 私有 SSH 控制 socket 仅允许对同一隔离 Gateway 执行 inspect／kill／start，
与固定 TLS ISCP 转发分开；源码、失败尝试、控制脚本和回执均留存。

本项验证填写已生效时的 Gateway 重启及旧调用迟到边界。审批／锁定／撤权变体、TEST1、
离线／安装矩阵、实际 Dock 交互、此前无关的查询失败、WAN 及 P3／D2／P4 仍是独立门槛。
产品二进制、UI 和超时未改动。

活动服务、候选进程、私有显示／策略、控制 socket 和 SSH 转发均已停止或移除，Relay
未暂停。生产符合恢复后基线，可用空间 5,539,479,552 字节，历史 PostgreSQL 事故保留。

`run-client-controller-packaged-preapproval-gateway.mjs` 覆盖原填写审批待处理时的 Gateway
中断。未修改的 Linux `80563081` 包通过八项检查：原页面输入事件和原生填写均为零；Gateway
丢失会清理自有执行并锁定受保护 IPC；原 Gateway 恢复后获得新授权会话，旧审批不再可操作。
旧授权／旧绑定以及新授权下的旧租约探针均为本地调用，新增原生调用为零。单独审批的新任务
仅填写一次 Bob、交付并保留沙箱页面。同一 profile 重启保留身份、原有八条 unknown、cookie、
附件字节和草稿，自动原生调用和直接业务 HTTP 均为零。停机读取匹配原任务两条 completed
回执和恢复任务四条回执；原执行为 failed，恢复执行为 delivered。

Mac 验证仍为失败。首次在触发故障前的执行状态查询失败，原生填写为零，底层查询原因未分类。
保留原执行 unknown，以及一条无本地接纳记录的 Gateway unknown 回执。首次停机验证错误要求
两端回执集合相等而失败；后续验证分别核对两条 completed 回执和新增的精确 unknown，未清理
或重提任何原任务。Mac profile 当前呈现九条 unknown。第二次确认了 Gateway 恢复后旧审批
失效和零填写，但原生日志记录进程组退出检查的 `kill EPERM` 及未处理的暂停 Promise 拒绝。
独立恢复任务未达到审批阶段：交付的是阻断说明，浏览器变更回执为零，不算工作流成功。该次
有界 fixture 观察未记录 transport-fetch 错误或丢弃记录，不构成首次失败的原因解释。两次
失败及原始不可变身份均保留。

源码修复将组信号或存在性检查的 `EPERM` 视为尚不能判定，继续原有有界清理流程。只有
`ESRCH` 才证明进程组消失；持续拒绝仍使清理失败并永久禁用该 runtime，未扩大超时或权限。
后台暂停调用在 runtime 发布不可用后处理拒绝，显式等待的清理继续返回错误。真实子进程回归
覆盖临时拒绝后确认消失，以及信号和存在性检查持续拒绝、子进程仍存活的场景。初始红测和
中间失败记录均保留；最终聚焦测试 22 项通过，Desktop 全套 670 通过／1 跳过，并单独复验
加强后的持续拒绝测试。这仅是源码验证：替换 `80563081` 候选前仍须重打包和 Mac／Linux
原生重复验证。原 UI、存储数据和授权边界保持不变。

隔离活动服务、候选进程、私有显示／策略、SSH 转发和控制 socket 已停止或移除，Relay 未暂停。
生产符合恢复后基线，可用空间 5,529,681,920 字节。历史 PostgreSQL 事故、无关查询失败、
锁定／撤权、TEST1、离线／安装及实际 Dock 覆盖、WAN 与 P3／D2／P4 门槛仍未关闭。

后续从干净 `7c7dd816` 构建了 Mac ARM64 DMG／ZIP 和 Linux x64 AppImage／deb。相较
`80563081`，Mac 6,516、Linux 6,566 个 ASAR 文件中仅 `controller-runtime.mjs` 和 `main.mjs`
变化；Controller 的 207 个 payload 文件及 WebChat 的 24 个资源逐字节相同，Controller
manifest 只更新源码来源。两端 helper 字节相同，Go 源码未变化。保留首次验证器错误假定
helper 含 Git 版本戳的失败：新旧 helper 均无此戳，实际改用字节相等和干净源码树证明来源。
同时保留首次构建缺失嵌套 workspace 依赖的失败；按完整锁文件安装后修复构建环境。

独立用户目录中的 Mac 安装与只读 DMG 全部 8,241 个条目一致；Linux 使用哈希核对的私有
AppImage 解包目录及临时精确路径沙箱策略，均未替换生产安装。新包在原 node-managed
profile 上各通过八项审批前 Gateway 检查：原填写为零、旧审批失效、旧授权／绑定／租约被拒、
单独审批的 Bob 仅填写一次，以及同 profile 重启和原数据保留。Mac 保留九条 unknown，Linux
保留八条。停机读取匹配全部 12 条 completed 回执、两条 failed 原执行和两条 delivered 恢复
执行。此前 Mac 失败任务、四条 completed 回执和 Gateway-only unknown 完整保留，未重提
或确认任何原失败请求。

新包两次原生运行均未记录 `kill EPERM` 或未处理的暂停拒绝。本范围复验结合有界拒绝回归
支持修复，不声称确定了原操作系统拒绝的原因或故障频率。kill 后清理观察为 Mac 1,197 ms、
Linux 764 ms，排除 kill／检查／SSH，不是完整恢复耗时。新包仍需剩余常规／取消及生命周期
矩阵。锁定／撤权、未分类查询失败、TEST1、离线／安装、实际 Dock、WAN、P3／D2／P4 和所有者
最终验收仍未完成。

活动服务、候选进程、控制／转发、私有显示和临时策略均已停止或移除，Relay 未暂停。恢复后
生产检查通过，可用空间 4,701,032,448 字节；继续保持原空间余量检查并保留历史 PostgreSQL 事故。


未改动的 `7c7dd816` 包随后通过常规流程（Mac 六项、Linux 七项，包含 renderer 命名空间
隔离）及取消流程（两端各六项）。原面板、标签页、隐藏/恢复和宽度交互保留；批准后 Alice
仅填入一次，结果页面继续沙箱运行且 debugger 已脱离。保留工作台框架及独立任务页截图；
前者不包含原生 WebContentsView 内容。取消会使原批准失效、回收执行资源、留下持久取消标记，
同会话新任务可以执行。原取消执行仍为 `unknown`，不将此状态表述为已确认取消。

停止服务后的跨端读取匹配 18 条 completed 变更回执，并单独核验两条 Gateway 独有的 failed
回执（本地无准入记录）。首版核验器错误地要求两端集合相等；保留该失败及后续针对确切
command/digest/scope 的核验。回执没有操作名称，不推断这些额外回执对应的操作。
原浏览器 unknown 保持 Mac 九条/Linux 八条。测试新增可选独立证据目录，防止重复运行覆盖旧证据。

首次设置锁定测试在只读凭据预检处停止，尚未提交任务或退出登录。发现原生 helper 将公钥身份
元数据写为 `0644`，桌面恢复却要求 `0600`，导致原过期邀请无法进入同身份恢复流程。
源码修复仅允许该公钥元数据使用 `0600` 或 `0644`；私有绑定仍要求 `0600`，两级私有目录仍要求
`0700`，继续检查所有者、规范路径、符号链接、安装身份、domain 和原生 keyring。
不修改已有字节、权限、凭据有效期或 helper 认证；可写元数据、共享目录、异身份绑定和符号链接仍拒绝。

保留两项初始红测；enrollment/auth 聚焦测试通过 27 项，完整 Desktop 通过 671 项、跳过一项。
只读检查确认原 Mac profile 的原字节及权限现在可通过准入。此处仅是源码验证，不是原生解锁
证据；仍需全新包及真实锁定、重启和原凭据解锁测试。永久撤权只能使用独立一次性设备。
活动服务及数据转发已停止，候选进程、私有显示和临时策略均已清理，Relay 未暂停；生产状态
匹配故障恢复后的基线，可用空间 4,536,299,520 字节，继续保留历史磁盘事故及其余发布门禁。

干净构建的 `b175325b` Mac DMG/ZIP 和 Linux AppImage/deb 已包含公钥身份恢复修复。
相较 `7c7dd816`，6,516/6,566 个 ASAR 文件仅 `iscp-node-enrollment.mjs` 变化；207 个
Controller 负载文件、24 个 WebChat 资源及 helper 字节完全相同。独立 Mac 安装与只读 DMG
的 8,241 项逐一一致；Linux 使用校验过的私有 AppImage 解压及临时精确路径沙箱策略。
继续使用原生原 profile 数据，没有替换生产安装。

两端各通过九项锁定恢复检查，均使用原 Settings/Devices 退出入口、原 profile 及原过期邀请。
待批准 Alice 零填写；锁定回收任务视图、进程、socket 和租约，保留个人页面，并拒绝受保护
IPC、重试和旧授权。重启仍锁定且零 Controller 调用。原登录表单输入同一凭据后，原
backend/client/device/installation 在新的认证会话下恢复，没有修改身份文件权限。

保留首个重建 Mac 失败：恢复登录已经成功，但测试错误地假设退出登录会自动终止远端执行；
原任务实际上仍等待批准。修正后的测试创建独立任务，解锁后只显式提交一次该任务的旧批准。
两端都接受批准回执，但已退役浏览器授权零原生准入，执行变为 `unknown`，没有新增浏览器写
unknown 回执。这不代表自动废除批准，也不是原工作流成功。旧授权、旧绑定返回 503；
当前授权下旧租约返回 `browser_session_stale`、零原生调用，并保留新 Controller 实例。
独立新任务经自己的批准后只填入一次 Bob 并交付，结果视图保持沙箱且 debugger 已脱离。
再次重启保留安装身份、历史、cookie、附件字节、草稿及原 Mac 九条/Linux 八条 unknown，
无自动原生调用及业务 HTTP 旁路。

独立停机读取匹配两次通过运行的全部 12 条 completed 浏览器回执；原执行均 unknown，恢复
执行均 delivered。首个 Mac 测试的不可变原请求及两条 completed 回执保留，没有重提交或
批准决定；分别记录停 Gateway 前的本地缓存 running 及服务停机后的 failed。保留两次原生
失败观察、首个只读核验器误读投影 revision 列的错误，以及已准备但未执行的 Linux v1 测试。
锁定恢复仅在以上范围内通过；独立设备永久撤权、TEST1、剩余原生/离线/安装矩阵、真实 Dock、
WAN 及 P3/D2/P4、所有者最终验收仍未完成。

准备 Linux 新包前，只在验证归档保留且哈希一致后回收自有 `7c7dd816`、`c6948132` 解压应用树；
保留 profile、回执、脚本及生产数据。四 GiB 磁盘预留要求未变。活动服务、数据转发、候选进程、
私有显示及临时沙箱策略均已停止/清理，Relay 未暂停。生产按恢复后的基线单独验证，历史
PostgreSQL 事故继续保留。

未改变的已安装/私有 `b175325b` 两端包各通过六项永久撤权检查。
`run-client-controller-packaged-revocation.mjs` 要求新签发的专用邀请及全新 profile，
校验目标 Client 和包哈希，通过原登录表单及原生 keyring 入网，并拒绝复用已有 profile。
Alice 经独立批准实际填写一次后，在本地持久完成前暂留真实成功回执，没有伪造原生错误。
从原 Settings/Devices 删除入口及确认按钮只撤销该专用设备，已验证删除凭据将授权 revision
从 1 推进到 2；回收任务视图、进程组、运行文件及租约，保留个人页面。

释放真实迟到回执后结果为 unknown/command_fenced，确切 applied command/digest 在磁盘保持
unknown，旧授权返回 503、零新增原生调用。撤权后重启保留删除凭据、安装身份/历史、草稿、
附件字节、cookie 及未知写 journal；业务 IPC/HTTP 和重连仍被拒绝，没有新授权时检查入口
不能恢复原授权。重启零原生 Controller 调用。两端原有撤权界面截图均保留并完成视觉检查。
这覆盖已发生写入时从设置显式删除授权的场景，不代表所有管理端撤权传输故障均已验证。

停机独立读取匹配四条 completed 和两条已发生写入的 unknown；每个任务还各有一条 Gateway
独有的 unknown、本地无准入记录，单独保留且不推断操作名。两条原执行均保持 unknown。
只读解密四条自有隔离 issuer 记录，确认两个新设备 revision 2 已撤权、操作 ID 与原生删除
凭据相符，并记录 Relay 撤权；两个共享验收设备仍为 active/revision 1，原 Mac 九条/Linux
八条浏览器 unknown 完整保留。保留首个只读解码器失败；修正读取器采用 SDK 的
ChaCha20-Poly1305 格式，不导出私有材料。

本步骤没有更换产品二进制、UI、超时或生产安装。专用已撤权 profile 及回执保留；活动服务、
数据转发、候选进程、私有显示及临时策略均已停止/清理，Relay 未暂停，并核验生产恢复基线。
TEST1、剩余原生/离线/安装和真实 Dock 覆盖、WAN、P3/D2/P4、所有者最终验收仍未完成。

## 15. 验收收口清单 — 2026-11-10

本节将 §14 的历史检查点归并到 §11 的固定门槛，不增加故障组合或变更 D1–D3。
产品候选为 `b175325b`，最近的夹具/文档为 `a5a51c49`；撤权检查点保存为
`candidate-b175325b-index-revocation-v1.json`（SHA-256
`04d81c59da5d5fa88fff120190198f02261d4506859895da8f3abcfbb6aeb45f`）。
该检查点含 38 份证据、19 份冻结验证源文件和四份制品；此前 39 份记录重新校验通过。
下表的“已有”只适用于其原版本、平台和拓扑，不能将旧包测试静默改记为当前包测试。

| 门槛 | 已有证据范围 | 收口事项 |
|---|---|---|
| A01 | `81f796f4` 缺失/损坏/恢复；`ac57fa8b` 双向冻结旧 peer；`c6948132` 两端 LAN 个人浏览/自动化拒绝 | R03 核对继承范围；R01 目标拓扑 |
| A02 | 原生读/填写/点击/select/snapshot/截图；真实模型普通表单及四类操作；`c6948132` 两端大截图 | R03 按 §3 的完整公开工具表补齐逐项证据；R02 计时 |
| A03 | 跨域 frame、动态控件、任务弹窗效果及个人页排除 | R03 将源码原生与安装包效果分别关联，缺项才补跑 |
| A04 | 原生 32 等待者/第 33 个拒绝、队列取消；修复后两端实际取消及新任务 | R03 核对两平台冷启动/到期/取消覆盖，保留版本边界 |
| A05 | 两端日志完结失败、同 ID/变摘要探针、响应丢失和重启 unknown；新 ID 无法绕过 fence | R01 的真实链路；本地重复探针不记作额外线上调用 |
| A06 | 两端 Controller/MCP/main/Gateway 故障；Relay 重连；原设置锁定/原凭据恢复及专用设备永久撤权 | R01 的目标拓扑；上述已验证边界不再列为笼统“剩余故障” |
| A07 | 内联/转义边界、大 PNG、缓存满/到期；原生解析器和合成缓存的 10 MiB 边界 | R02 目标链路完整工具/分块统计；不绕过 MCP 的独立 8 MiB 限制制造 10 MiB 原生输出 |
| A08 | 分块丢失/重复/乱序及 scope/偏移/hash 拒绝，已完成写入不会因结果丢失重做 | R03 保留实际线上请求与本地探针的区分；R01 目标链路 |
| A09 | 正常释放保留视图、重新接管、显式关闭及异常清理；旧 lease/授权零新增原生调用 | R03 逐项关联原生/安装包证据，不以普通完成代替显式关闭 |
| A10 | 原面板/标签/隐藏/宽度、renderer 恢复及 activate handler | R04 实际 Mac Dock 点击；handler 触发不替代鼠标交互 |
| A11 | Mac ARM64 独立安装、Linux x64 私有包；Linux 无外网 GUI、随包 Node、退出/manifest 拒绝 | R05 四架构制品与对应安装/离线覆盖；私有 deb 解包不等于 dpkg 安装 |
| A12 | Mac/同机 Linux 经隔离 node-managed Relay 到真实 work2 provider；故障零业务 HTTP 回退 | R01 TEST1、所有相关进程旁路观测及保留的后端采集/个人脚本路径 |
| A13 | 原数据及 unknown 下的客户端升级/回退；Gateway/issuer 固定，原身份未替换 | R07 P3 后整套配对切换/回滚与 D2 活动引用清零 |

剩余工作只按以下编号推进。新发现缺陷可补充具体失败，不以“全部故障组合”无限扩展验收。

| 编号 | 下一步和关闭条件 | 依赖 |
|---|---|---|
| R01 | §15.5 已完成两类 ARM64 在目标链路的原生正向、限定 Relay 阻断/恢复、全部必需进程覆盖及零旁路；保留 G1–G4 的证据范围 | TEST1 访问已恢复，专用验收节点运行中；不因此关闭 R02 或其他 P3 门禁 |
| R02 | §15.6 已实测 Mac 新链路公网 12 样本及逐调用分解；旧路径公网值仅为估算。所有者已接受性能不足，不再作为接入门槛 | Linux 多样本、截图/分块吞吐及旧路径公网实测未做 |
| R03 | 隔离范围内复核完成：§15.2 对应全部 13 个工具，§15 对应 A01–A09；源码继承和缺少的原生语义边界已核对 | TEST1 及未验收平台/UI/安装仍归各自编号，不自动提升为 P3 完成 |
| R04 | 所有者完成实际鼠标关闭和 Dock 重开，确认保留原会话、标签及窗口尺寸 | 当前 Mac 候选和独立 TEST1 档案，见 [验收手册](../reports/desktop-browser-controller-candidate-acceptance.md) §8 |
| R05 | 当前 deb 在实际 GNOME/X11 桌面通过候选任务，并在私有根目录通过安装、离线启动及卸载。当前 Mac 原生离线操作通过（§15.5） | 系统安装随 R07 成对验证，保留渲染沙箱和宿主现有安装 |
| R06 | §15.6 将后续提交失败定位到客户端响应授权检查。源码 `b7551a9a` 为后续复现记录私有错误类别 | 早期读取失败及后续失败的底层原因均未分类，保留原请求及 unknown |
| R07 | 源码 `50300074` 删除 §10 的活动旧路径。匹配的 Gateway、helper 及两端客户端通过原数据和未决 fence 下的隔离升级及回滚 | 演练沿用原 issuer，生产发布待单独授权 |
| R08 | 所有者于 2026-11-10 按记录范围签收，并允许进入隔离演练 | 签收范围与待复核的账号操作见 [验收手册](../reports/desktop-browser-controller-candidate-acceptance.md) §8 |

G1 的原生授权/撤权和 G3 的各写入边界已有隔离证据；G2 的真实模型和持久效果、G4 的零旁路
也有隔离证据。它们不自动关闭本设计另行要求的 TEST1/P3。P0 的剩余项归 R02，P1 归 R05，
P2 按 R03 核对；P3 汇总 R01–R06 的适用门槛，P4 归 R07。历史 PostgreSQL 磁盘事故及
未分类查询失败继续保留，不能因后续成功而删除或改记通过。

R03 首轮源码核对确认：`c6948132` 至 `b175325b` 的 Go browserautomation/browserhost/
browsercontrol 与 Controller 源码无差异；当前 Controller manifest 的 207 份文件摘要分别与
`c6948132`、`ac57fa8b`、`d4eae4c6` 相同。桌面源码只改变 runtime、main 和原生入网模块，
对应生命周期/授权检查仍按其真实版本记录，不把摘要相同解释为重新运行过所有测试。
完整公开工具表共 13 项；优先补证据的边界已具体化为：公开 focus 不切所选会话且不发
`tabs.handoff`；公开 close 不建替补空白页且释放租约；focused typing/submit 与 ref fill 的
实际效果差异；过期 ref/冻结目标重定向；公开 wait 字段与无租约 list_tabs 不隐式 acquire。

同一干净 `b175325b` 另产出 Linux ARM64 AppImage/deb 和 Mac x64 DMG/ZIP，当前共八份制品。
Linux 主程序/helper/AppImage runtime 的 ELF 均为 AArch64，deb 的 7,008 个应用文件/链接与
构建目录一致；ASAR、207 份 Controller、24 份 WebChat 和 224 份预览资源与已验收 x64
载荷相同。新增 `verify-linux-controller-package.py` 只读检查归档和架构，不安装或执行包。
Linux 版本清单由构建宿主的 Electron 探测生成，不冒充目标 runtime 实测。

Mac x64 使用校验官方 SHA-256 的 Node 26.2.0 x64，在 ARM64 宿主的转译环境构建。
主程序/helper/Koffi 为 x86_64；随包 Electron 的 Node 模式实际报告 x64、Electron 44.4.3、
Node 24.21.0。6,516 个 ASAR 文件中 5,715 个跨架构公共文件相同，差异仅允许原生
LibreOffice/Koffi 架构包；Controller 和原 UI 字节相同。ZIP 和只读挂载 DMG 的 7,156 个
文件/链接条目分别与构建应用一致，随后卸载并删除临时挂载点。保留初始比较器漏列 Koffi
以及本机旧 Python 不支持 tar filter 的失败；它们不需要修改产品或安装包。

这些是新增架构的构建/静态审计和 Mac 转译 Node 探测，不代表 Intel Mac/Linux ARM64 原生
GUI、包管理器安装或离线资格。没有写入 work2 新包、替换生产应用、运行新任务或改动既有
profile。原生平台门槛仍属于 R05。

R06 的只读复核已明确证据边界：两次原错误均为 `DesktopAuth` 将底层异常归一化后的
`Backend request is unavailable`，原样本没有保留足够的原始错误、HTTP 状态或 helper
阶段，因此不能据此推断为 HTTP 503、Relay 故障或已定位的产品缺陷。Mac 样本在
`pendingApproval/readTask` 即退出，尚未执行 Gateway SIGKILL；已记录的原生调用无 fill。
Linux 原执行在停机读取得到 delivered、零浏览器 mutation receipt，不能把交付阻塞说明
改记为浏览器业务成功。原 Gateway 日志仅有五条邮件重试警告，issuer/forwarder 日志为空，
这些不足以证明查询失败原因。

之后三个有界观察样本的 479/542/480 条事件未出现 fetch error 或 transport close，但不构成
原失败的诊断或修复。已有冻结 read observer 能观察 execution 读取和 helper 元数据；后续
独立新验收任务若复现，沿用它记录包装前错误和阶段，不只依靠静态启动读取日志。R06 当前为
“已复核、原因未分类”，不是通过；没有重提原请求、修改 profile/账本、吞掉异常或延长预算。

### 15.1 公开工具原生语义检查点

新增 `controller_tool_fixture.go` 执行生产 Go scoped adapter，包括单独的 `ReadPage` 入口。
`run-client-controller-public-semantics.mjs` 通过本地 JSON 测试桥和合成授权，将它连接到未改动的
`b175325b` 实际 Electron/Controller 候选包。最终冻结夹具 v7 在 Mac ARM64（运行 v7）和
work2 Linux x64（运行 v3）各通过八项检查，启用 Chromium 沙箱并使用独立临时 profile。
每次覆盖九个公开工具、13 次调用、20 次桥接调用；它们不是加密 ISCP、入网、真实 provider、
TEST1 或原工作台交互证据。

- 无租约 `list_tabs` 不发反向调用，status 不启动 Controller 进程。
- 导航、绑定读取和快照操作真实页面；ref fill 得到 `Alice` 且不提交，focused type 追加
  `Bob` 并只提交一次，实际仅发一次 fill 和一次 type。
- 公开 focus 只发 `page.info`，保留夹具 registry 所选会话和呈现；文本及时间 wait 字段原样
  到达 Controller。
- 已失效快照 ref 在新增反向调用或 DOM 改动前被拒绝。
- 公开 close 执行关闭/释放，不建替补空白页，清除任务租约/页面并保留个人页；自身 runtime
  进程、视图和临时运行目录清理完成。

独立停机文件比对按 command ID、digest、state、scope 核对每个最终运行的六对 completed
mutation receipt。全部保留运行共核对 Mac 26 对、Linux 12 对，其中包括前两次 Mac 的两条
unknown。保留夹具失败：generation 格式错误、遗漏内部协议 handler、读取入口接错，以及
同 URL 双页面时观察错了第一个页面。Mac v5 只计语义预检：Linux 生产启动保护发现夹具遗漏
沙箱启动配置后，两端均启用沙箱重跑；v7 还明确断言无 `--no-sandbox` 且未决 fence 列表为空。

没有修改产品源码、UI、制品或既有设备 profile。R03 仍需完成精确的 13 工具证据表及冻结目标/
重定向边界核对；本检查点不重开已完成的生命周期场景，也不关闭 R01/R02/R04/R05/R07/R08。

### 15.2 冻结目标路由及完整工具表

同一夹具的路由模式在未改动的 Mac ARM64 和 Linux x64 `b175325b` 候选上各通过九项检查。
独立 Electron 协议夹具使用真实原生 HTTP 302 处理，仍保留本地桥接/合成授权的范围限制。
同源重定向只重绑定一次，恢复冻结路径/片段并保留查询参数；显式目标拒绝子域跳转，注册目的地
允许该受限子域但拒绝无关域。绑定读取在 URL 改变时拒绝且不导航；旧会话 wait 在原生下发前
拒绝；反复同源重定向达到现有两次上限即停止。显式关闭释放租约，独立停机比对每端 11 对
completed mutation receipt 一致。产品行为、上限、UI 和制品均未修改。

按摘要记录的 `public-tool-inventory-b175325b-v1.json` 定义以下证据组：E01 为 §15.1 最终
公开语义；E02 为两端路由夹具 v1；E03 为原 `05fa3c1a` 原生客户端配独立 semantic Gateway，
Mac operations v1 和 Linux operations v20；E04 为 `c6948132` 原生 PNG 捕获，Mac v1 和
Linux v3，明确保留其 instrumented observer。E01/E02 是本地桥接，E03/E04 是隔离加密
ISCP 证据，均不是 TEST1 证据。

| 公开工具 | 精确证据组及观察行为 |
|---|---|
| `browser.status` | E01：查询不启动进程、不获取租约 |
| `browser.open` | E02：初始页面打开；E03：结果呈现保留已执行的页面状态 |
| `browser.navigate` | E01/E02：实际导航及重定向路由 |
| `browser.read` | E01/E02：通过 `ReadPage` 绑定读取，目标变化时拒绝 |
| `browser.snapshot` | E01/E03：控件/ref 以及动态、frame 语义证据 |
| `browser.click` | E03：动态字段、跨源 frame 和所属弹窗的实际效果及工作流完成 |
| `browser.type` | E01：fill 与 focused 追加/提交，以及失效 ref 拒绝 |
| `browser.select` | E03：审批选择、实际值及工作流完成 |
| `browser.screenshot` | E04：原生 PNG MIME/摘要/分块及原文件 IPC 交付 |
| `browser.wait` | E01/E02/E03：文本/时长、冻结目标稳定等待及 frame 效果 |
| `browser.list_tabs` | E01：不隐式获取租约，不暴露个人页 |
| `browser.focus` | E01：逻辑 `page.info`，夹具所选会话/呈现不变 |
| `browser.close` | E01/E02：关闭/释放且不建替补空白页，个人页保留 |

E03 记录的六份精确 Go 源码摘要仍与当前候选一致；对原 `05fa3c1a` 安装和当前候选的全部
207 份 Controller 文件分别重新计算摘要，也全部相同。这扩展了此前继承复核，不把历史运行
冒充当前版本重跑。R03 的有限证据复核完成；R01/R02/R04/R05/R06/R07/R08 保留各自状态，
P3、生产上线和所有者最终验收仍未完成。

### 15.3 Linux 包管理器安装及离线运行

未改动的 `b175325b` amd64 deb 在 work2 Ubuntu 26.04 的两个全新独立根目录中由真实 `dpkg`
安装、配置并卸载。独立 mount、PID、network namespace 保证宿主包数据库/桌面入口不变；
测试根目录通过私有写时复制层只读使用宿主 OS 库，并复制 dpkg 数据库。缺少的 `libxss1` 和
`xdg-utils` 经 APT 下载后仅安装于该根目录，没有绕过依赖校验。

最终 v2 通过七项安装检查和八项原生公开工具检查。`dpkg-query` 返回
`sparkclaw|install ok installed|0.1.0|amd64`，alternatives 将 `/usr/bin/sparkx` 指向
`/opt/SparkX/sparkx`，桌面入口/图标存在；包中全部 7,011 个文件/链接与 deb 一致。只读
securityfs 使安装脚本实际进入 AppArmor 配置分支，写入文件与随包源文件一致，chroot 保护
阻止实时修改内核策略。首轮 v1 未暴露 securityfs，按其较窄覆盖保留。

安装后的启动入口以 UID 1000 运行，使用独立 Xvfb、DBus/keyring 和 profile；网络仅有回环，
无路由。实际 Controller/MCP 操作先得到 `Alice`，再得到 `AliceBob` 并只提交一次，原有
focus/ref/wait/close 语义保持。夹具除确认无 `--no-sandbox`，还独立读取渲染进程内核状态
`NoNewPrivs=1`、`Seccomp=2`。安装脚本选择的标准 `chrome-sandbox` 模式为 `4755`，未被
覆盖；临时精确路径 AppArmor 规则只用于验收路径，结束后删除。这是本地合成桥的离线原生
执行，不是加密 ISCP 或 provider 证据。

purge 删除程序、alternatives、桌面/图标入口及私有 AppArmor 文件，关闭后的 profile 共
136 个文件逐字节保留。独立停机比对每次六对 completed mutation receipt 一致。宿主包/
桌面/MIME 指纹及内核 AppArmor 清单恢复，namespace 进程、挂载、临时策略均不存在。
最终磁盘监视采样最低 4,653,088,768 字节，高于未改变的 4 GiB 预留。安装前仅回收可重建的
`squashfs-root`；已验证的 AppImage 归档及解包日志保留，既有设备 profile 从未挂入测试根。

保留首次回收前保护失败（父目录还含 `extract.log`），以及两次清理校验器对原 Linux fence
清单的错误假设。严格历史比对确认 Gateway 八条 unknown 均保留：六条本地 unknown、
一条与历史完全一致的本地 completed、另一条无本地回执，没有清账或重试。生产服务相对事故
恢复后的基线仍健康，历史 PostgreSQL 事故继续保留。Intel Mac/Linux ARM64 原生宿主、
Mac 离线 GUI、宿主桌面集成和最终验收不属于此次独立根目录资格；产品二进制和原 UI 未改动。


### 15.4 所有者范围更新及 Linux ARM64 原生安装

所有者提供已有 Linux ARM64 主机，将最终原生验收限定为 Linux ARM64 和 Mac ARM64。
Intel Mac 明确排除；已有 x64 证据保留原范围，不再增加最终门槛。D1–D3 保持不变。

未改动的 `b175325b` ARM64 deb 在 Ubuntu 24.04.5、`6.17.0-1032-nvidia` 内核的 aarch64
主机上，通过独立 mount/PID/network 根目录完成真实安装、配置及卸载。最终 v5 通过七项
安装检查和八项原生公开工具检查。全部 7,011 个整包文件匹配，其中应用文件 7,008 个，另有
图标、桌面入口和 changelog。已安装 alternatives 指向 `/opt/SparkX/sparkx`；UID 1000
实际运行 ARM64 Electron 44.4.3、Node 24.21.0。宿主已有依赖齐备，没有向宿主安装依赖。

复制的 dpkg 数据库和私有 COW `/usr`/`/etc` 支持执行真实维护脚本。安装候选前仅从独立
根目录移除原 SparkX 包；只读 securityfs 和 chroot 保护使随包 AppArmor 配置分支执行，
但不改动宿主已有的 `sparkx` 策略。唯一临时策略只绑定本次独有的暂存路径，没有替换生产
`/opt/SparkX/sparkx` 路径对应的策略。

网络 namespace 仅有回环且无路由。私有 Xvfb/DBus/keyring 会话通过相同的生产 Go 公开
适配器夹具，运行真实安装入口、随包 Controller 和 MCP。实际 fill 得到 `Alice`，焦点输入
得到 `AliceBob`，仅提交一次。逻辑 focus、wait 字段、失效 ref 拒绝、显式 close 和个人页
保留均通过。独立读取渲染进程确认 `NoNewPrivs=1`、`Seccomp=2`，无 `--no-sandbox`；
安装脚本选择的 SUID helper 模式 `4755` 未被覆盖。

测试驱动也使用随包 Electron Node。仅驱动自身进程关闭 ASAR 拦截以读取原始归档摘要，
另行启动的产品仍采用正常 ASAR 行为。此前 Xvfb 启动崩溃后，最终私有显示关闭 GLX；这是
软件显示环境验证，不代表物理 GNOME/GPU/合成器或完整原 UI 验收。传输和授权仍为本地合成
夹具，不是 TEST1、加密 ISCP 或真实 provider。

purge 删除私有程序、启动入口、桌面/图标及 AppArmor 文件，关闭后的 136 个 profile 文件
逐字节保留。独立停机读取匹配六对 completed broker/桌面回执，无 unknown。五次尝试的
namespace 监管进程均已退出，自有原生进程和宿主私有挂载均不存在。原安装应用的 78 个
文件/链接完全一致，包/桌面指纹不变，全部 206 条内核策略恢复。最终空闲空间超过 165 GB，
高于未改变的 4 GiB 预留。

保留失败尝试：v1 混淆应用文件数与整包文件数；v2 使用 basename 调用 `chroot`，而 Ubuntu
24.04 的净化 PATH 不含其目录；v3 在产品启动前遇到 Electron Node 的 ASAR 拦截；v4 在
产品启动前发生 Xvfb 崩溃。修正仅涉及验收环境。原 Gateway 在候选活动前已处于重启循环，
目前仍如此；其配置及其他原有服务基线均保留，本次不宣称修复该既有服务问题。

60 份证据保存在 `arm64-dpkg-evidence-v1.tar.gz`，35,831 字节，SHA-256 为
`eea73b93aa3969f30ecf454248891fc4d47bc46268d95eb33834d6d1f24c2f04`。Mac 现已解锁，
但 CUA 读取 Dock 可访问性信息超时，真实 Dock 点击仍未验收。TEST1/WAN、其余 ARM64
原 UI/离线集成、P3 门槛后的 R07 以及所有者最终签收仍未完成。


解锁后，CUA 使用已有隔离 profile 检查了已安装 Mac ARM64 候选。原工作台/历史、
`Keep this unsent draft.` 草稿和 `approval-retained.txt` 附件可见；不可用的浏览器/上传/发送
入口仍保留并禁用。原生正常退出后，107 个浏览器回执文件逐字节一致，无候选进程残留。
已点击原关闭按钮，但随后的 CUA 状态读取又显示同一可见窗口，没有独立观察到隐藏过程。
三次 Dock 可访问性读取超时，因此不宣称真实 Dock 重开、物理离线 GUI 或在线浏览器操作
通过。观察器的首窗口 DOM 探针为空，不用它证明 UI 保留；CUA 可访问性树与截图另作目视证据。


### 15.5 TEST1 原生 ARM64 链路及截止时间余量修复

TEST1 已使用用户明确提供的认证恢复访问。新增专用验收节点
`sx-controller-test1-work2-20261110-v1`，复用公网 Relay `https://210.16.177.239:18443`
及其固定签名身份/TLS 证书，使用 work2 独立 issuer、Gateway 和数据库。两端桌面均正常登记到
此节点，未重标记已有设备/配置，也未替换生产应用。业务数据走公网加密链路，不经 SSH 转发。
G1 的当前设备归属/授权、G2 的真实模型/原生效果、G3 的原请求恢复以及 G4 的进程级零旁路
已有目标链路证据；既有撤销和提交边界证据仍保留原隔离范围，不据此关闭全部 P3。

TEST1 原五组 authority 绑定和 34 条归属记录保持不变；新增节点及五个服务/客户端设备后，
分别为六组 authority 和 39 条归属/授权记录。原有 16 条设备记录仅 credential generation 和
state version 单调增长，身份、授权修订及撤销状态不变，不能声称可续期代次逐字节未变。
Relay 原二进制曾重启一次以加载新增路由，其依赖的 forwarder 也随之重启。首次切换 forwarder
配置因新私有状态目录不在服务允许写入范围而失败，自动回退恢复了原配置。仅把新 broker 的
可写文件放入既有允许的 node-state 目录后，原 forwarder 二进制和服务单元成功启动。
原 nginx 和 PostgreSQL 未重启。保留两次激活及最初 bootstrap schema/TTL 验证脚本错误。

Linux ARM64 原生验收反复收到 Relay 的 `deadline_expired`。两端均报告 NTP 已同步，但独立
SSH 测量证明客户端领先 TEST1 32–75 毫秒；脱敏 helper 诊断捕获了 `not_after`/TTL，确定性回归
也复现了原 `now+TTL` 在秒边界超出 Relay 未来上界的问题。源码 `1f7f20ee` 在 TTL 大于 1 秒时
仅给首次入队截止时间预留 1 秒，TTL=1 保留原预算；不延长原截止时间，不改密文，不重建不确定
操作。Relay 校验和宿主时钟均未修改。测试先在领先 32 毫秒时失败，再覆盖每个毫秒相位和 TTL
边界通过。ISCP bridge/duplex/workbench 的竞态测试及 vet 通过。独立提交 `c6e62b2a` 修正了
验证启动器，防止用内嵌 Electron Node 运行脚本时，把 Node 模式带入真正的 GUI 子进程。

四份全新 `1f7f20ee` ARM64 制品已生成。Mac ASAR、6,428 个解包文件、208 个 Controller 文件
（207 个清单条目及清单本身）、24 个 UI 文件和 224 个预览文件均与前包一致；Linux 的
ASAR/Controller/UI/预览也一致，deb 的全部 7,008 个应用文件与组装产物匹配。未变 Controller
清单保留 `b175325b` 源码归属，产品改动仅为 ISCP helper。独立 Mac 应用和私有解包 Linux deb
使用新 helper，专用验收 Gateway 也已更新至 `1f7f20ee`，其容器身份/配置和更新前 27 条浏览器
回执全部保留，新启动时间已记录。没有替换生产 Gateway、issuer 或应用安装包。

最终同代 TEST1 验收通过 Mac 九组、Linux 八组原生检查：真实模型审批、实际填入 `Alice`、
保留沙箱任务视图、原面板/标签/隐藏/宽度交互、既有 unknown 栅栏、定向断线与原请求恢复，
以及原生进程退出。每端均覆盖 14 个必需 PID，包括主进程、helper、Controller/MCP 和 Chromium。
Mac 私有注入观察器覆盖 connect/connectx/sendto/sendmsg，拒绝其他外部地址；Linux 使用临时
内核 nftables 规则匹配原本无人使用的专用 GID，覆盖整个候选进程树的 TCP/UDP。非 Relay
尝试/数据包均为零。故障只影响该候选，不暂停共享 Relay；owner 读取失败后恢复相同身份和
唯一原任务。Linux 临时防火墙表、AppArmor 策略、Xvfb/keyring 和所属进程组均清理完毕。
最终工作流耗时 Mac 27,024 ms、Linux 26,126 ms，仅为单次工作流观测，不是 R02 的分位统计。

保留网络验证脚本的失败：Linux v1 漏采一个短命重连 helper；v2 已覆盖所有必需 PID，但
“整个会话所有 UID 必须为 1000”的断言还匹配到了桌面 portal 的 setuid `fusermount3`。
内核规则依赖其未变的 GID，全部必需产品 PID 仍为 UID 1000。不可变证据复核记录了这一区别，
最终 v3 按正确边界直接通过。Mac 扩展观察器 v2 则出现新的审批前读取失败；只读查询将原请求
保留为 `unknown`，两组已完成回执一致，另有一条 Gateway-only unknown 尚无本地受理。
未重放字段审批或写入。后续诊断 helper 的 90 次 owner 读取未再复现原因，因此原始原因仍未
分类，必须与已证实的 Linux 截止时间缺陷及更早 R06 失败区分。最终 Mac v3 保留该原 unknown
栅栏。诊断 helper 不作为候选包验收。

两端原生客户端退出后，独立元数据比较核对了 Mac 18 条、Linux 16 条完成回执的命令、摘要及
完整归属，另保留一条 Gateway-only unknown。仍运行但无该任务活动的 Gateway 上，35 份回执
两次读取一致，不能声称 Gateway 已停机。Mac 另通过十项离线原生检查：新配置、包内运行时、
实际 `Alice`→`AliceBob`/提交一次、逻辑 focus、wait/过期 ref/close/个人页和清理；11 个必需
原生 PID 全覆盖，外联尝试为零。六组停机后的合成 broker/客户端回执一致。此为仅限候选进程、
使用本地合成授权的离线验收，不是加密 ISCP，也不声称整个 Mac 宿主已断网。

work2 三个生产容器的恢复后 ID/镜像/配置/挂载、健康和启动时间基线均保留，剩余空间超过
5.2 GB，满足 4 GiB 余量；此前生产 PostgreSQL 磁盘事故继续保留为历史记录。新 TEST1 节点及
独立 work2 issuer/Gateway 保持运行以继续验收，旧隔离实验活动仍停用。私有缓存的
`candidate-1f7f20ee-index-test1-v1.json` 索引新证据，以不可变 `b175325b` 索引为父记录，
不得包含密码、令牌或私钥。此检查点后继续执行性能、Dock、宿主集成、D2 和所有者体验验收，
后续结果见 §15.6 和 [验收手册](../reports/desktop-browser-controller-candidate-acceptance.md)。


### 15.6 公网性能实测及提交失败定位

所有者决定接受新链路的性能不足并接入。本节记录实测值，完整表格、复测命令和后续任务见
[验收手册](../reports/desktop-browser-controller-candidate-acceptance.md) §2、§3、§6。

未改动的 `1f7f20ee` Mac ARM64 候选经公网 TEST1 Relay 连接 work2 专用验收 Gateway 和
真实模型，连续 12 个独立审批的表单填写任务全部成功。完整任务中位数 26.3 s，范围
25.5–27.7 s；首个任务 27.7 s，后续 11 个中位数 26.3 s。每任务 35 次反向调用。
中位数分解：提交到首次浏览器调用 8.9 s；审批前 23 次调用约 8 s；等待并批准审批约 3.9 s；
批准后 12 次调用到交付 5.4 s。客户端每次反向调用做两次 issuer 新鲜授权检查，中位数
66 ms 和 70 ms，每任务合计 4.8 s；Controller/MCP/页面实际执行中位数 14 ms，每任务 1.0 s；
调用间隔中位数 170 ms，扣除三次长等待后每任务约 4.3 s。新链路传输开销约 10 s，
约占 38%。旧路径未在公网实测；按相同单次开销和 11 次调用估算约 3 s，即新链路慢约 7 s。
Linux ARM64 多样本、截图及分块吞吐未计时，12 个样本的最大值不代表尾延迟。

前一轮同配置运行在第 4 次提交时出现 `Backend request is unavailable`，两轮 16 次提交
共 1 次。延迟追踪显示 `execution.submit` 的加密响应已到达，客户端 helper 的响应授权检查
47 ms 后返回错误，响应被丢弃。Gateway 已受理该任务，客户端视为失败，原请求未重提。
`authorizeResponse` 只记录成功或失败，根因仍未定。这是一次 node-managed ISCP 正向调用。
Mac 审批前读取另有独立的原请求、证据和结果。源码 `b7551a9a` 为后续复现增加关联原 RPC 的
私有错误类别，在可用时记录 issuer HTTP 状态或传输失败，并保留授权失败即拒绝响应的行为。

证据归档为私有缓存 `test1-native-v1/mac-bench-r02-evidence-v1.tar.gz`，SHA-256
`b631a6ef026fad7b8f8ba07b13f8209aaf81afa61067471a92e65a3724e1da60`。本次未修改产品源码、
制品或生产安装；验收 Gateway 新增 16 条任务记录，其中一条仅存在于 Gateway。
