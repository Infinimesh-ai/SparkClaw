# Browser Runtime

> Language: English | [简体中文](../zh-cn/docs/browser-runtime.md)

> Client control design (2026-11-09): the [client-embedded Controller over ISCP](designs/desktop-embedded-browser-controller-iscp-design.md)
> defines the next generic automation path for Mac and Linux SparkX, including the colocated desktop.
> Its design is complete; implementation and native acceptance remain pending. Backend acquisition
> and mail keep their existing path. Earlier LAN/standalone descriptions below are historical for clients.

> R3 ownership update (2026-09-30): [Client/backend R3](archive/client-backend-architecture-design.md)
> separates the backend acquisition browser from each client's embedded browser.
> Client automation is embedded-only, and profiles/non-mail user data are client-local.
> The single deployed profile below is a current baseline, not a shared-profile rule
> for the new LAN architecture; remote adapters and clean-start cutover remain pending; legacy test-data migration is excluded.

> Architecture decision (2026-09-21): the sole target is Electron's bundled
> Chromium with native browser views and an adapter for the existing Controller /
> Playwright control chain. See the accepted
> [desktop browser design](designs/desktop-client-embedded-browser-design.md).
> This page describes the deployed standalone-browser baseline before cutover;
> it is not an alternative target architecture or a claim that Electron is deployed.

This document describes the current production browser implementation. SparkClaw
uses one persistent owner-session Chromium profile, the checksum-pinned
SparkClaw Browser Bridge, and an owner-scoped Playwright Controller. The old
browserd, Host-CDP, and `agent-browser` paths were removed in the Phase 6
cutover.

## Runtime Topology

```text
Browser or email Workflow
  -> Gateway browserautomation / emailautomation
  -> owner-only Controller Unix socket
  -> fixed Playwright MCP or CLI client
  -> SparkClaw Browser Bridge native connection
  -> task-owned tab in persistent SparkClaw Chromium
```

Chromium and the Controller are systemd user services. Gateway mounts only the
Controller runtime directory at `/run/sparkclaw/browser-controller` as read-only.
It does not receive the browser profile, native-host manifest, display socket,
or browser executable. The Gateway image contains no Chromium, Xvfb, or browser
automation engine.

| Component | Location |
|---|---|
| Browser service | `sparkclaw-browser.service` |
| Controller service | `sparkclaw-browser-controller.service` |
| Browser config | `~/.config/sparkclaw/browser.json` |
| Persistent profile | `~/.local/share/sparkclaw/browser/default/user-data` |
| Controller runtime | `${XDG_RUNTIME_DIR}/sparkclaw/browser-controller` |
| Controller socket | `${XDG_RUNTIME_DIR}/sparkclaw/browser-controller/controller.sock` |
| Desktop launcher | `~/.local/share/applications/sparkclaw-browser.desktop` |

The pinned compatibility set is Browser Bridge `1.0.31`, Playwright MCP
`0.0.85`, Playwright CLI `0.1.23`, Playwright Library
`1.65.1`, and Google Chrome stable `159.0.8154.112`. The Bridge source
closure is recorded in `configs/browser-bridge-artifacts.json`; installation
rejects changed or extra files.

## Browser Process

`sparkclaw-browser.service` is the sole long-lived owner of the default profile.
It starts a normal headed Google Chrome process with the fixed user-data
directory; the profile holds the unpacked Bridge (see "Loading the extensions"). Its command line intentionally contains no browser-wide
remote-debugging endpoint, `--enable-automation`, or headless flag. It does use
Chromium's `--silent-debugger-extension-api` switch so a task-scoped Bridge
attachment does not add the browser-level debugger infobar above the page.

Use **SparkClaw Browser** from the desktop launcher, or run:

```bash
npm run open:browser
```

The desktop entry registers the persistent profile as **SparkClaw Browser** for
HTTP and HTTPS links in the system browser chooser. It does not change the
system default browser. The browser process uses a matching X11 window class, so
manually created windows keep the SparkClaw Browser app identity. The system
launcher and its New Window action create an owner window in this same profile.
`npm run open:browser` still focuses an existing window.

The standalone browser uses `apps/desktop/src/assets/browser-icon.png` for its
desktop launcher and Dock icon. The installer copies this dedicated asset into
the owner's `hicolor/512x512/apps/sparkclaw-browser.png` icon-theme entry.

On GNOME, clicking a running application's Dock icon activates an existing
window. Use Ctrl-click, Shift-click, middle-click, or **New Window** from the
Dock menu to create another window. The desktop entry disables startup
notification because Chromium handles the request in its existing process;
otherwise the pointer can keep showing a launch indicator after the window opens.

The explicit open command brings the browser forward for owner work such as
login or human verification. It activates an existing browser window without
launching a second `about:blank` window. The first background task opens one dedicated,
unfocused browser window, and every later task reuses that window instead of
adding tabs to an owner window. An explicit owner handoff is the only automation
operation allowed to move a task tab into a focused window.

On X11, the native host records the browser's windows before each task connection.
If exactly one new browser window appears, it lowers that window behind the
current desktop window and restores the prior active window only if Chromium
activated the task window. Existing browser windows are left in place.

Background connection and cleanup preserve the current OS window focus. Restoring
the owner tab must not blur its browser window: a prior switch from another app
does not mean that app should return to the foreground when a login check starts.
The task-tab group remains the owner-visible boundary. Closing a controlled task
tab immediately revokes control of that tab; closing the last task tab also ends
its Bridge connection. Neither action closes Chromium or changes owner tabs.

Authentication remains inside the persistent profile. SparkClaw never copies
cookies, exports storage state, mounts the profile into a container, or attaches
to another browser profile.

## Bridge And Controller

The Browser Bridge is independently packaged from a qualified upstream
Playwright Extension source. SparkClaw adds attachment-time task-tab
allowlisting, native Controller version handshake, stale-session cleanup, and
background-without-focus behavior. The extension ID and complete file hashes
are pinned.

The Controller owns the private Unix socket and supervises bounded MCP and CLI
processes. Each acquisition creates one task page and binds it to controller,
session, page, and credential generations. Every observation and action is
checked against that ownership before execution. Owner tabs are never selected,
read, changed, or closed.

The internal `page.read` operation accepts an optional `ref` from the current
task page's fresh snapshot to read that element's subtree. It uses the same
page/ref ownership checks as `page.click`; detached, stale, unobserved, and
cross-page references are rejected. It accepts no selector, ancestor traversal,
or caller-supplied code. Without `ref`, the existing whole-page behavior remains.
HTML is projected through an inert document without head/script/style and other
non-interface markup; form elements and ancestor attributes are retained. Both
whole-page and subtree reads remain read-only and are truncated at 120,000
characters, then at the caller's `max_chars` limit. This Controller capability
does not change SparkX or Relay transport protocols or broaden authorization.

MCP serves the generic browser adapter. CLI runs only six registered provider
handlers: probe and send revision 1 for QQ Mail, Outlook, and Gmail. Callers
cannot supply Playwright code, selectors, JavaScript, commands, storage access,
network interception, or arbitrary file paths.

MCP and CLI sessions detach without closing Chromium. Cancellation, replacement,
credential removal, browser restart, Controller restart, Gateway shutdown, and
normal completion invalidate their bounded identities and reap subprocesses and
private output. A stale identity is never rebound silently.

### Control swap

The owner and a task never use a task page at the same time. While the task
holds its pages, the Bridge's page input lock (a content script in every frame)
stops the owner's trusted input before the page sees it; the task's own input
passes because the relay opens the lock around each relayed CDP `Input`
command, and synthetic events dispatched in the page are not trusted. On a
task tab the toolbar badge reads `AI` (task), `…` (switching) or `你` (owner),
and the toolbar button opens a popup that says who uses the browser, with one
button: 接管 (take over) or 交还 (hand back). An input attempt on a locked page
blinks the badge and opens that popup.

Taking over refuses the Controller's next operation at once: before every
operation except `control.status` the Controller evaluates the Bridge's control
marker, which the relay refuses while the owner holds the task, and the
operation fails as not applied with `browser_owner_control`. The Bridge waits
until the task has sent no command for 400 ms (at most 30 s), so an operation
in flight finishes, then unlocks the pages as they are and lets the owner stay
on them. Playwright keeps receiving events throughout. When the task's session
ends while the owner holds its pages, they stay open as the owner's own tabs.
Handing back relocks the pages. Gateway checks `control.status` of the backend
session every 2 s for runs that wait on an `owner_takeover` handoff, and when
the same session's pages are the task's again it decides the handoff's approval
as 已完成, so the run continues on a fresh snapshot. A device browser's
handoffs are decided by the device itself. Known gaps: the browser's own
address bar and tab strip are not locked, and IME composition into a field the
task left focused can reach the page.

## Credential Boundary

Browser control uses the `playwright-extension-token-v1` credential. The owner
enters it under `Connections > Browser control`; Gateway validates a
fresh Bridge handshake before persisting encrypted Vault ciphertext. The form
never returns or prefills the token and clears the input after every save
attempt.

The raw token is not stored in Compose files, repository configuration, logs,
traces, artifacts, command arguments, or model context. The Controller service
does not retain it. Replacing or deleting the credential invalidates sessions
from the previous credential generation without changing browser authentication
state.

## Configuration

The sole production provider is `playwright-extension`; configuration loading
rejects any other `provider` value. `startupTimeoutMs` bounds how long a task
waits to acquire the browser session from the Controller (500 to 30000 ms):

```json
{
  "tools": {
    "browserAutomation": {
      "enabled": true,
      "provider": "playwright-extension",
      "profile": "default"
    }
  },
  "adapters": {
    "browserAutomation": {
      "timeoutMs": 30000,
      "startupTimeoutMs": 10000,
      "settleTimeoutMs": 15000,
      "settleQuietPeriodMs": 500,
      "settlePollIntervalMs": 100,
      "routeRebindLimit": 2,
      "playwrightExtension": {
        "controllerSocket": "/run/sparkclaw/browser-controller/controller.sock",
        "profileID": "default",
        "connectTimeoutMs": 20000
      }
    }
  }
}
```

Deployment may set these machine-specific values in the selected mode-`0600`
environment file:

| Variable | Purpose |
|---|---|
| `SPARKCLAW_BROWSER_EXTENSION_RUNTIME_DIR_HOST` | Host Controller runtime directory mounted read-only into Gateway |
| `SPARKCLAW_BROWSER_EXTENSION_CONTROLLER_SOCKET` | Controller socket path inside Gateway |
| `SPARKCLAW_BROWSER_EXTENSION_CONTROLLER_SOCKET_HOST` | Direct host socket used by setup, doctor, and qualification |
| `SPARKCLAW_BROWSER_EXTENSION_PROFILE_ID` | Fixed profile identity; must be `default` |
| `SPARKCLAW_BROWSER_EXTENSION_CONNECT_TIMEOUT_MS` | Bounded acquisition/handshake timeout |

Retired browser automation command, transport selector, and CDP variables are
rejected by configuration loading. There is no runtime fallback.

## Installation And Operations

Local and Remote deployment both call the same browser setup before Compose:

```bash
npm run setup:browser
npm run check:browser-controller
systemctl --user status sparkclaw-browser.service
systemctl --user status sparkclaw-browser-controller.service
```

`setup:browser` verifies or installs the pinned Google Chrome and Bridge, writes the
browser service and desktop launcher, installs Controller dependencies with
browser downloads disabled, writes the native-host manifest, starts both user
services, verifies the loaded Bridge version, and checks the private socket.
The Local and Remote startup paths repeat the check and run
`browser_controller_smoke.mjs` from Gateway after readiness.

### Loading the extensions

The browser is the official Google Chrome stable package, unpacked to
`/opt/sparkclaw/google-chrome-<version>`. It is not installed through apt, so it
does not update itself: a new version is a new pin in
`configs/host-browser-artifacts.json`.

Google Chrome ignores `--load-extension`. Load both folders once in the
persistent browser, and again whenever a folder's path changes, as it does with
every Bridge version:

1. Open `chrome://extensions` and turn on **Developer mode**.
2. Use **Load unpacked** for `/opt/sparkclaw/browser-bridge-<version>-<hash>` and,
   where it is installed, `/opt/sparkclaw/automation-script`.
3. For Automation Script, check that **Allow user scripts** is on in its details.
4. Run `npm run setup:browser` again. On a new host the first run stops at the
   Bridge check because nothing is loaded yet.

The extension ids stay the same, so the Browser control token and the scripts'
data survive the change from Chrome for Testing. Sign-ins survive too: setup
copies the profile's cookie key inside the owner's login keyring to the name that
Google Chrome looks for (`scripts/browser_keyring.py`).

To complete or refresh browser logins, open the persistent browser and use the
provider login action in WebChat. Login state persists across Gateway,
Controller, and Chromium restarts because the same owner-only profile remains
in place.

## Verification

Bridge `1.0.21` connects native task-page download events to Playwright's
`Download` artifacts. Controller installation applies a version-checked patch to
the pinned Playwright Core relay; setup verification rejects a missing patch or
upstream drift. The supported configuration is the persistent default context
with `allowAndName`; additional browser contexts and other behaviors are rejected.
The Bridge leaves browser-wide download preferences intact and resolves only a
unique task-interval native download record. The host validates the regular file,
copies it into a private artifact, then releases the native temporary file.
Downloads are bounded at 110 MiB and existing destinations are never overwritten.
Email scripts register `waitForEvent('download')` before export activation, route
export popups within the task page, and call `saveAs()`; MIME bytes never travel through CLI text
output. See [email data design](designs/email-read-design.md) for verification and scope.

```bash
python3 -m unittest scripts/test_browser_bridge.py
npm test --prefix tools/browser-bridge
npm test --prefix tools/browser-controller
npm run test:email-scripts
cd services/gateway && go test ./internal/browserautomation ./internal/browsercontrol ./internal/emailautomation ./internal/gateway ./internal/toolhub
```

The Controller and Gateway parsers for Playwright tab lists, snapshots, and
CLI error output are pinned to
`tools/browser-controller/test/fixtures/playwright-golden.json`, a recording of
the pinned MCP and CLI packages. The offline fakes replay those shapes. After
changing a Playwright pin, re-record it against a local headless browser and
review the diff:

```bash
node tools/browser-controller/test/fixtures/record-playwright-golden.mjs
```

Live acceptance additionally checks startup and restart, Bridge pairing and
detach, profile persistence, no-handoff focus isolation, explicit handoff,
generic adapter interaction, all three signed-in provider probes, process
cleanup, and the absence of forbidden browser flags. Provider qualification is
probe-only:

```bash
npm run qualify:playwright-email -- --profile remote
```

Never use qualification to send a real message. Email send retains exact-content
approval, one-attempt execution, and terminal unknown-outcome handling.

## Managed mail attachment runtime

App-CLI `.17` and its matching Controller hook are one compatibility set. QQ
counts every owned attachment card, excludes only the known mirror proven hidden
through its ancestor chain, and requires canonical success, exact filename and
verified bytes. Outlook waits up to five seconds for its owned Ribbon menu.
After native selection and byte proof, the Controller clears only the unique
same-call chooser whose object and input match the application's acknowledgement;
existing, foreign or ambiguous modals remain closed. This internal cleanup adds
no path upload or public Host operation. Reader assets and installed browser
policy remain unchanged; do not restage browser components for this delta.
Controlled Chromium/MCP fixtures do not establish live provider delivery.

## Security Invariants

- Treat the Bridge as browser-wide privileged code even though SparkClaw limits
  every client to task-owned tabs.
- Keep the browser profile, native host, runtime directories, socket, and Vault
  credential owner-only.
- Keep provider origins and Controller operations allowlisted.
- Reject arbitrary code, selectors, commands, storage export, file URLs, and
  network interception.
- Redact page evidence and diagnostics before they reach traces or model input.
- Do not introduce container Chromium, profile copying, permanent CDP, or a
  compatibility backend.

See [Playwright Extension browser design](designs/playwright-extension-browser-design.md)
for the migration decisions and [Browser email Workflow](designs/browser-email-workflow-design.md)
for provider and approval semantics.

Bridge `1.0.29` serializes creation and reuse of one dedicated, unfocused task window for all Bridge clients, so Task Tabs never enter the owner's active window. Its window ID is kept in extension session storage so a Manifest V3 worker restart reuses the same live window. A removed or empty window, or one containing any personal, released, or handoff tab, is never reused, while explicit handoff still creates a focused owner-visible window. Chromium first creates the empty dedicated window, then the Bridge creates an inactive connection tab inside that exact window and removes the placeholder, avoiding both foreground focus theft and the platform rejection seen when an extension URL was passed directly to window creation. It also serializes task grouping and waits for pending grouping before close. Each task group carries a random ownership token backed by extension-local storage, so a restored group can be verified even when Chromium assigns it a new numeric ID. Every native connection request reconciles verified stale groups before opening another task page. Failed native tab removal preserves ownership for bounded cleanup retries; active connections and tabs explicitly released by the owner are protected, and ordinary groups are never deleted by their human-readable title alone. The Controller service allows 60 seconds for its bounded task-page and CLI cleanup before systemd termination.

Task-group creation explicitly sets `createProperties.windowId` to the task tab's
actual window. Omitting it makes Chrome create the group in its current window,
which can move an otherwise correctly background-created task into the owner's
window. See the [Chrome tabs.group API](https://developer.chrome.com/docs/extensions/reference/api/tabs#method-group).

Connection-page admission is single-use and bound to the exact tab created by the
native broker in the current worker. Restored, copied, or reloaded connection pages
cannot acquire a new task, even if their old URL still has a valid credential.
Unconsumed connection pages expire; authenticated tasks close through their existing
completion/cancellation/disconnect paths. Login probes close their temporary task
pages on both success and failure. Resident mail observers and bounded read leases
remain live work and are not stale merely because several task tabs are visible.
Personal login pages never become task targets.

For a read-only inventory without page URLs, titles, or credentials, run:

```bash
node tools/browser-controller/src/browser-bridge-launcher.mjs --task-status
```

It reports active task, verified stale task, and other tab counts by window. It does
not adopt or close any page; cleanup still requires the Bridge's ownership records.
