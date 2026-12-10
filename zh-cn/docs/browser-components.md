# 受管浏览器组件

[English](../../docs/browser-components.md)

> 架构决策（2026-09-21）：唯一目标为 Electron 自带 Chromium、原生浏览视图，以及
> 现有 Controller / Playwright 控制链的 Electron 适配层。以已确定的
> [桌面浏览器设计](designs/desktop-client-embedded-browser-design.md)为准。
> 本页描述切换前的独立浏览器部署基线，不是另一套目标方案，也不代表 Electron 已部署。

油猴及 `configs/browser-components.json` 中列出的用户脚本是由 SparkClaw 长期管理的产品组件。AI 对话导出使用 SparkClaw RevivalStack 派生版本，包含[时间线批量导出](ai-conversation-batch-export.md)。该派生版本只暴露隐藏的固定命令自动化桥接点，不向服务商页面添加导出按钮、对话大纲或批量控件。所有 Local／Remote 安装使用相同组件清单与统一安装流程；用户无需手工安装这些组件或配置扩展路径。账号登录仍保存在各自专用 Chromium profile。

## 发布职责

`configs/browser-components.json` 固定油猴上游／产品版本、官方 CRX 校验和、用户脚本源码及依赖。`tools/browser-userscripts/` 保存源码与许可证声明。官方专有扩展在安装时下载，不复制入本仓；官方内容变化导致校验失败时必须更新经审阅的 pin，不能直接接受 latest。已校验下载缓存在用户 XDG cache。

产品固定目录 `/opt/sparkclaw/tampermonkey` 对应固定 ID `dlgaaenljmglaedeiniphopajnkeakkf`，升级保持身份。此前用户的解压扩展和数据库保留供回退，其私人路径不用于其他部署。安装备份 profile 偏好与旧油猴数据库；产品数据库只通过原生系统脚本导入初始化，不能复制普通脚本以免重复注入。旧管理器数据保留在原身份下。

## 原生受管下发

安装器在 `/etc/chromium/policies/managed/sparkclaw-userscripts.json` 写入仅针对产品扩展 ID 的第三方策略。`jsonImport` 使用内嵌公开脚本包和油猴的版本化结构摘要，无需另起 HTTP 服务或授予文件访问权限。导入代次由规范化的公开清单、已校验的脚本及依赖包、导入策略选项、已停用的受管 UUID 和版本化代次算法标识计算 SHA-256；不包含时间、暂存／缓存目录或私人 profile 状态。相同发行输入生成完全相同的扩展、策略和回执字节；重复打包、安装及普通重启复用原生已消费代次。每份脚本在产品清单中有固定 UUID；精确匹配的下发补丁使用该 UUID，避免每次生成副本，确保新发行更新同一脚本并保留其存储。产品下发路径还允许同一受管 UUID 的同版本重新同步；上游原本拒绝此情况，该例外仅对显式受管下发开启。油猴以启用的系统脚本安装／替换产品脚本，保留其他 profile 数据。关闭单脚本自动更新，确保所有部署使用同一产品版本；所需 JavaScript 库从固定的随仓字节导入。

明确需要原生重新导入的修复必须递增油猴 productVersion 和 patchRevision，即使脚本源码版本未变。不得通过删除已消费代次记录或原生脚本存储强制重试。同一产物重装可修复公开文件，但不会重跑已消费的原生导入；profile 就绪检查仍核对实际导入的脚本字节及状态。脚本、依赖、策略或组件版本输入变化会生成新代次。安装器在任何公开安装写入之前，拒绝产品版本相同但 Worker 文件名或内容不同的产物；明确执行的另一产品版本配套回退仍受支持。

Chromium148 可能延迟 managed storage 回调，实测约五秒；上游油猴5.5.0 一秒即放弃。产品使用精确匹配补丁，将有界等待延长到二十秒，并等待当前部署哈希，避免空对象或旧策略缓存被判为就绪。补丁后的 Service Worker 使用绑定产品版本及部署哈希的文件名。受管脚本字节变化时，还必须递增油猴 productVersion 和 patchRevision：已有 Chromium148 profile 在扩展版本不变而仅更换文件名时，可能保留旧 Worker 注册。r10 为 App-CLI .13 Reader 触发正常扩展升级。匹配失败则中止构建；产品版本与上游版本区分，记录完整安装文件哈希。该补丁属于受版本控制的部署逻辑，不是机器本地 launcher 改动。

已停用的 ChatGPT Exporter 仅在精确旧 UUID 且属于系统脚本时，通过油猴原生导入队列移除；普通用户副本保留。r8 兼容补丁还处理原生首次安装检查晚于受管导入的时序：仅当 UUID、system 标记及源码 UTF-8 SHA-256 均与清单匹配时，才认定为产品下发来源。未知身份和被改动源码继续接受原生拒绝检查，升级会重新同步此前被阻止的固定脚本。

仅为专用 profile 中的产品扩展开启已有 userScripts 能力；停止浏览器后才写 profile。就绪检查读取扩展 LevelDB 的临时私有快照，不直接修改数据库；核对已消费代次、精确脚本 UUID、版本、enabled/system 标记、原生 `evilness` 为零、旧受管脚本已移除、独立更新关闭、源码／依赖哈希及权限。快照竞争失败会有界重试。安装后的执行另行验证；[验收报告](reports/ai-conversation-live-eval-20260910.md)区分原生安装与 Bridge 夹具证据，以及真实平台覆盖范围。

## 操作

`npm run deploy:local` 和 `npm run deploy:remote` 都进入共享浏览器安装流程。在已有 Remote 部署中仅同步浏览器组件：

```bash
SPARKCLAW_BROWSER_ENV_FILE="$PWD/.env.remote" bash scripts/setup-browser.sh
npm run start:remote -- --check
```

start／预检验证已安装版本，deploy 安装并同步。升级必须同步清单、已审阅兼容补丁与源码，再执行组件测试、全新 profile 实机安装、重复安装与真实就绪检查。不要绕过脚本回执不匹配；旧 `browser-extensions.json` 个性化方案不再属于产品契约。

## 邮件用户脚本与 Automation Script

邮件不再经由 Tampermonkey 或 App-CLI 运行。QQ 邮箱、Gmail 和 Outlook 的 Network Reader 及其操作处理器在 `tools/mail-userscripts` 中生成，安装到 Automation Script 扩展（SparkClaw 维护的 Violentmonkey 分支，带受管 MCP 模式）。Gateway 通过扩展的 MCP 服务调用这些处理器；见[处理器契约](mail-userscripts-contract.md)和[迁移记录](app-cli-retirement-automation-script-migration.md)。

`configs/browser-components.json` 固定该分支的扩展与 MCP 服务构件（`automationScript`，由 `scripts/build-automation-script-artifacts.sh` 构建，按 SHA-256 校验）。`scripts/mail_mcp.py` 以 root 所有的方式把扩展安装到 `/opt/sparkclaw/automation-script`（按路径派生的 ID 为 `nkbkcnihlnceikdcjefecgbkcaojjped`），并写入 `sparkclaw-managed.json`，其中给出本机 MCP 服务、令牌和邮件源。扩展随后无需批准即可连接，在邮件文档的 MCP 通道建立前完成授权，并为每个邮件提供商保持一个标签页：每分钟一次的定时器以及标签页关闭或替换事件会重新授权邮件标签页，并重新打开缺失的标签页；如果某个邮件标签页加载的文档始终没有连上扩展的注入程序（曾出现在恢复的 QQ 邮箱标签页上，刷新无法恢复），会用新标签页替换它，每个来源十分钟内最多一次。每个邮件标签页都保持为独占一个最大化窗口的活动标签页（默认大小的窗口中 Outlook 会收起带有邮箱地址的文件夹窗格），因为后台标签页是隐藏文档，不会运行动画帧（QQ 邮箱因此会还原回复主题的修改）；启动器还关闭了后台计时器节流和渲染进程后台降级。对于未打包扩展，即使版本号改变，Chrome 仍会保留已注册的 service worker 脚本，因此构件脚本把 `sw.js` 重命名为 `sw-<commit>.js`，`install-system` 会拒绝在已安装的脚本名下改动 worker 代码的构件。该脚本同时把 MCP 服务安装到 `/opt/sparkclaw/automation-script-mcp`，安装用户单元 `sparkclaw-mail-mcp.service` 和 `sparkclaw-mail-bridge.service`（后者在容器内的 Gateway 与宿主机回环地址之间转发），并在配置文件中为该扩展启用用户脚本。`scripts/install-mail-userscripts.mjs` 通过 MCP 写入并校验 6 个生成的脚本。

Tampermonkey 只继续管理 AI 对话导出器。其固定版本为 5.5.1，三个 App-CLI Reader 的 UUID 已从受管集合中退役。
