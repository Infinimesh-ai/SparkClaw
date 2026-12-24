# 受管浏览器组件

[English](../../docs/browser-components.md)

> 架构决策（2026-09-21）：唯一目标为 Electron 自带 Chromium、原生浏览视图，以及
> 现有 Controller / Playwright 控制链的 Electron 适配层。以已确定的
> [桌面浏览器设计](designs/desktop-client-embedded-browser-design.md)为准。
> 本页描述切换前的独立浏览器部署基线，不是另一套目标方案，也不代表 Electron 已部署。

产品浏览器加载两个固定版本的扩展：由 Controller 驱动的 Browser Bridge，以及运行 SparkClaw 全部用户脚本的 Automation Script 扩展（SparkClaw 维护的 Violentmonkey 分支，带受管 MCP 模式）。油猴已于 2026-12-15 退役：任何部署都不再下载、下发或加载它，也不再为它写 Chromium 策略。所有 Local／Remote 安装使用相同的固定版本和统一安装流程；用户无需手工安装这些组件或配置扩展路径。账号登录仍保存在各自专用 Chromium profile。

## 用户脚本

| 脚本 | 源码 | SparkClaw 中的固定副本 | 调用方 |
| --- | --- | --- | --- |
| QQ 邮箱、Gmail、Outlook 的 Reader 与处理器 | `tools/mail-userscripts`（生成） | `tools/mail-userscripts/dist` | Gateway 经 MCP |
| AI 对话导出（RevivalStack 派生版本） | automation-script 仓库 `userscripts/ai-chat-export` | `tools/automation-userscripts` | Controller 任务页经隐藏 DOM 桥接点 |
| X 推荐 | automation-script 仓库 `userscripts/x-for-you` | `services/gateway/internal/xfeed` | Gateway 经 MCP |

`scripts/install-automation-userscripts.mjs` 通过 MCP 服务把 6 个邮件脚本和 `tools/automation-userscripts/manifest.json` 列出的脚本写入扩展；固定副本的 SHA-256 与清单不符时拒绝写入，写入后逐字节读回核对。加 `--check` 只做核对。邮件脚本变化后会刷新已授权的邮件标签页；AI 导出每次在自己的任务页中运行，无需刷新。X 脚本由 Gateway 按版本自行安装。

AI 导出即[时间线批量导出](ai-conversation-batch-export.md)所述的 SparkClaw RevivalStack 派生版本。它不向服务商页面添加导出按钮、对话大纲或批量控件，只暴露隐藏的固定命令桥接点。Automation Script 按脚本的 `@match` 注入；`sparkclaw-managed.json` 中的受管来源只决定哪些标签页可以使用 MCP，因此不加入 AI 服务商来源。桌面客户端内嵌同一固定副本（`npm run build:desktop-managed-scripts` 读取同一清单）。

修改导出脚本时，在 automation-script 仓库中修改并运行其构建和测试，再把 `ai-chat-export.user.js` 与 `timeline-core.mjs` 复制到 `tools/automation-userscripts`，在其 `manifest.json` 中记录新的 SHA-256 和源码提交。`node --test tools/automation-userscripts/test/manifest.test.mjs` 核对副本。

## 安装 Automation Script

邮件不再经由 App-CLI 运行。QQ 邮箱、Gmail 和 Outlook 的 Network Reader 及其操作处理器在 `tools/mail-userscripts` 中生成，安装到 Automation Script 扩展（SparkClaw 维护的 Violentmonkey 分支，带受管 MCP 模式）。Gateway 通过扩展的 MCP 服务调用这些处理器；见[处理器契约](mail-userscripts-contract.md)和[迁移记录](app-cli-retirement-automation-script-migration.md)。

`configs/browser-components.json` 固定该分支的扩展与 MCP 服务构件（`automationScript`，由 `scripts/build-automation-script-artifacts.sh` 构建，按 SHA-256 校验）。`scripts/mail_mcp.py` 以 root 所有的方式把扩展安装到 `/opt/sparkclaw/automation-script`（按路径派生的 ID 为 `nkbkcnihlnceikdcjefecgbkcaojjped`），并写入 `sparkclaw-managed.json`，其中给出本机 MCP 服务、令牌和邮件源。扩展随后无需批准即可连接，在邮件文档的 MCP 通道建立前完成授权，并为每个邮件提供商保持一个标签页：每分钟一次的定时器以及标签页关闭或替换事件会重新授权邮件标签页，并重新打开缺失的标签页；如果某个邮件标签页加载的文档始终没有连上扩展的注入程序（曾出现在恢复的 QQ 邮箱标签页上，刷新无法恢复），会用新标签页替换它，每个来源十分钟内最多一次。每个邮件标签页都保持为独占一个最大化窗口的活动标签页（默认大小的窗口中 Outlook 会收起带有邮箱地址的文件夹窗格），因为后台标签页是隐藏文档，不会运行动画帧（QQ 邮箱因此会还原回复主题的修改）；启动器还关闭了后台计时器节流和渲染进程后台降级。对于未打包扩展，即使版本号改变，Chrome 仍会保留已注册的 service worker 脚本，因此构件脚本把 `sw.js` 重命名为 `sw-<commit>.js`，`install-system` 会拒绝在已安装的脚本名下改动 worker 代码的构件。该脚本同时把 MCP 服务安装到 `/opt/sparkclaw/automation-script-mcp`，安装用户单元 `sparkclaw-mail-mcp.service` 和 `sparkclaw-mail-bridge.service`（后者在容器内的 Gateway 与宿主机回环地址之间转发），并在配置文件中为该扩展启用用户脚本。之后由 `scripts/install-automation-userscripts.mjs` 按上文安装用户脚本。

## 页面按需打开

扩展不随浏览器启动打开任何站点。`sparkclaw-managed.json` 中 `tabs` 的每一项都是 `"open": "on_demand"`，只有用到时 Gateway 才向扩展请求页面（`tab_open`）：邮箱在用户打开其登录页、或已启用的提供方被读取或发信时打开；X 在读取推荐流时打开；京东、淘宝在查询价格时打开。用户不使用的站点不会出现窗口，也不会出现登录页。

不要求用户事先登录。用到的站点需要登录时，请求返回登录状态（商品搜索为 `login_required`，邮箱为 `email_login_required`，X 为 `x_login_required`），其提示让用户在后端浏览器中留下的页面上自行登录。登录由用户自己完成，登录态保存在该用户的浏览器配置中，下一次请求直接使用，无需其他操作。页面打开后，下文的修复（独占最大化窗口、替换没有注入器的文档）照常适用；被关闭的页面由下一次用到它的请求重新打开，而不是由每分钟的定时修复打开。

页面是否保留取决于用法。持续操作的页面保持打开，省去之后每次调用的页面加载和建立连接的时间：邮箱（同步、读取、发信一直在其上进行）和 X（推荐流与回复）。一次性采集不常驻页面：为查价打开的京东、淘宝页面，在三分钟内没有新的搜索使用后被关闭（`tab_close`），所以连续的多次搜索共用已加载的页面，空闲后不留窗口。扩展只关闭它自己按需打开的页面，不关闭用户自己打开的页面；等待用户登录或验证的页面会留给用户。站点登录态保存在浏览器配置里而不在页面里，之后重新打开的页面仍是已登录状态。

这需要带 `tab_open` 和 `tab_close` 的扩展构建（automation-script 2.49.0 beta 14 及以后）。旧的固定构建会忽略 `"open"`，仍然自行打开全部页面，Gateway 照旧找到这些页面。

## 操作

`npm run deploy:local` 和 `npm run deploy:remote` 都进入共享浏览器安装流程，安装固定版本的浏览器和 Bridge。在已有 Remote 部署中：

```bash
SPARKCLAW_BROWSER_ENV_FILE="$PWD/.env.remote" bash scripts/setup-browser.sh
node scripts/install-automation-userscripts.mjs --check
```

运行过已退役油猴组件的主机仍留有 `/opt/sparkclaw/tampermonkey`、`/opt/sparkclaw/browser-components`，以及 `/etc/chromium/policies/managed/`（arm64）或 `/etc/opt/chrome_for_testing/policies/managed/`（x64）下的策略文件 `sparkclaw-userscripts.json`。启动器已不再加载该扩展；删除这些路径，并在浏览器停止时删除 profile 中 `Default/Preferences` 里该扩展的条目及 `Local Extension Settings/dlgaaenljmglaedeiniphopajnkeakkf` 目录。
