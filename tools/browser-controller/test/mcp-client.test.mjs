import assert from "node:assert/strict";
import crypto from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import test from "node:test";
import { fileURLToPath } from "node:url";

import { PlaywrightMCPClientFactory } from "../src/mcp-client.mjs";
import { BACKGROUND_CLICK_FUNCTION } from "../src/dom-actions.mjs";

const testDir = path.dirname(fileURLToPath(import.meta.url));
const fixture = path.join(testDir, "fixtures", "fake-mcp.mjs");
const stderrFixture = path.join(testDir, "fixtures", "fake-mcp-stderr.mjs");

test("MCP client passes the extension token only through a scrubbed environment", async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  const logPath = path.join(dir, "fake-mcp.log");
  const outputRoot = path.join(dir, "mcp-output");
  const staleOutput = path.join(outputRoot, "session-000000000000000000000000");
  await fs.mkdir(staleOutput, { recursive: true });
  await fs.writeFile(path.join(staleOutput, "stale.log"), "stale");
  const token = "test-extension-token-private";
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture,
    cwd: dir,
    executablePath: "/opt/sparkclaw/chromium",
    userDataDir: "/home/owner/browser-profile",
    connectTimeoutMS: 1000,
    outputRoot,
    extraEnv: {
      FAKE_MCP_LOG: logPath,
      PLAYWRIGHT_MCP_HEADLESS: "true",
      PLAYWRIGHT_MCP_EXTENSION_TOKEN: "stale-token",
    },
  });
  await factory.prepare();
  assert.deepEqual(await fs.readdir(outputRoot), []);

  const client = await factory.open({ token, sessionID: "session-test" });
  await client.createTaskPage();
  await client.close();

  const records = (await fs.readFile(logPath, "utf8")).trim().split("\n").map((line) => JSON.parse(line));
  const started = records[0];
  assert.equal(started.extension_token_present, true);
  assert.equal(started.inherited_forbidden_env_present, false);
  assert.equal(started.argv.includes("--extension"), true);
  assert.deepEqual(started.argv.slice(started.argv.indexOf("--browser"), started.argv.indexOf("--browser") + 2), ["--browser", "chromium"]);
  assert.equal(started.argv.includes("--headless"), false);
  assert.deepEqual(started.argv.slice(started.argv.indexOf("--timeout-settle"), started.argv.indexOf("--timeout-settle") + 2), ["--timeout-settle", "500"]);
  assert.equal(started.argv.includes(token), false);
  assert.equal(started.debug_namespace, "pw:mcp:relay");
  assert.deepEqual(started.argv.slice(started.argv.indexOf("--image-responses"), started.argv.indexOf("--image-responses") + 2), ["--image-responses", "allow"]);
  const outputDirIndex = started.argv.indexOf("--output-dir");
  assert.notEqual(outputDirIndex, -1);
  assert.equal(started.argv[outputDirIndex + 1].startsWith(`${outputRoot}${path.sep}session-`), true);
  assert.deepEqual(started.argv.slice(started.argv.indexOf("--output-max-size"), started.argv.indexOf("--output-max-size") + 2), ["--output-max-size", String(8 << 20)]);
  assert.equal(started.argv.includes("--executable-path"), true);
  assert.equal(started.argv.includes("--user-data-dir"), true);
  assert.deepEqual(
    records.filter((record) => record.event === "tool").map((record) => [record.name, record.arguments.action]),
    [["browser_tabs", "list"], ["browser_tabs", "new"], ["browser_tabs", "list"], ["browser_tabs", "close"]],
  );
  assert.equal((await fs.readFile(logPath, "utf8")).includes(token), false);
  assert.deepEqual(await fs.readdir(outputRoot), []);
});

test("MCP permits explicit zero settle for the client without changing its backend default", async t => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const logPath = path.join(dir, "fake-mcp.log");
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture, cwd: dir, outputRoot: path.join(dir, "mcp-output"),
    settleTimeoutMS: 0, extraEnv: { FAKE_MCP_LOG: logPath, PLAYWRIGHT_MCP_TIMEOUT_SETTLE: "9000" },
  });
  const client = await factory.open({ token: "fixture-private-token", sessionID: "zero-settle" });
  await client.close();
  const started = JSON.parse((await fs.readFile(logPath, "utf8")).split("\n")[0]);
  const index = started.argv.indexOf("--timeout-settle");
  assert.deepEqual(started.argv.slice(index, index + 2), ["--timeout-settle", "0"]);
  assert.equal(started.inherited_forbidden_env_present, false);
  for (const value of [-1, 10001, 0.5, NaN, Infinity, "0"]) {
    assert.throws(() => new PlaywrightMCPClientFactory({ settleTimeoutMS: value }), /MCP settle timeout/u);
  }
});

test("a slow page navigation can outlast MCP connection setup without being retried", async t => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  t.after(() => fs.rm(dir, { recursive: true, force: true }));
  const logPath = path.join(dir, "fake-mcp.log");
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture, cwd: dir, outputRoot: path.join(dir, "mcp-output"),
    connectTimeoutMS: 1000, navigationTimeoutMS: 3000,
    extraEnv: { FAKE_MCP_LOG: logPath, FAKE_MCP_NAVIGATION_DELAY_MS: "1300" },
  });
  const client = await factory.open({ token: "fixture-private-token", sessionID: "slow-navigation" });
  try {
    await client.createTaskPage();
    const url = "https://gemini.google.com/app/fixture01";
    const { page } = await client.execute("page.navigate", { url });
    assert.equal(page.url, url);
    const calls = (await fs.readFile(logPath, "utf8")).trim().split("\n").map(line => JSON.parse(line));
    assert.equal(calls.filter(call => call.name === "browser_navigate").length, 1);
  } finally {
    await client.close();
  }
});

test("MCP client exposes only task pages and binds actions to fresh snapshot refs", async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  const logPath = path.join(dir, "fake-mcp.log");
  const outputRoot = path.join(dir, "mcp-output");
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture,
    cwd: dir,
    connectTimeoutMS: 1000,
    outputRoot,
    extraEnv: { FAKE_MCP_LOG: logPath },
  });
  const client = await factory.open({ token: "test-extension-token-private", sessionID: "session-operations" });
  await client.createTaskPage();

  const listed = await client.execute("tabs.list", {});
  assert.deepEqual(listed.pages, [{
    page_id: "page_1",
    url: "about:blank",
    title: "",
    selected: true,
    crashed: false,
  }]);

  const navigated = await client.execute("page.navigate", { url: "https://example.test/path" });
  assert.equal(navigated.page.page_id, "page_1");
  assert.equal(navigated.page.url, "https://example.test/path");

  const snapshot = await client.execute("page.snapshot", {});
  assert.deepEqual(snapshot.page, { page_id: "page_1" });
  assert.deepEqual(snapshot.refs, ["e2", "e3", "e4", "e5", "e6", "e7", "e8", "e9"]);
  const pointerClick = await client.execute("page.click", { ref: "e8" });
  // The element's position passed the hit test: mouse input was dispatched.
  assert.deepEqual(pointerClick.click, { method: "pointer" });
  await assert.rejects(
    client.execute("page.click", { ref: "e8" }),
    (error) => error.code === "browser_page_stale",
  );
  await assert.rejects(
    client.execute("page.click", { ref: "css=.submit" }),
    (error) => error.code === "invalid_request",
  );

  const read = await client.execute("page.read", { max_chars: 8 });
  assert.equal(read.page.text, "Rendered");
  assert.equal(read.page.text_truncated, true);
  const screenshot = await client.execute("page.screenshot", { type: "png" });
  assert.equal(screenshot.screenshot.mime_type, "image/png");
  assert.equal(screenshot.screenshot.data_base64, "c2NyZWVuc2hvdA==");
  assert.deepEqual(screenshot.viewport, { width: 1280, height: 720, device_pixel_ratio: 2, scroll_x: 0, scroll_y: 40,
    page_width: 1280, page_height: 2000, visual_scale: 1 });
  const pointArgs = { x: 300, y: 340, viewport: { width: 1280, height: 720, scroll_x: 0, scroll_y: 40 } };
  const plain = await client.execute("page.snapshot", {});
  assert.equal(plain.visual_surfaces, undefined);
  const withBoxes = await client.execute("page.snapshot", { boxes: true });
  assert.deepEqual(withBoxes.visual_surfaces, [{ kind: "canvas", x: 0, y: 300, width: 300, height: 200 }]);
  const point = await client.execute("page.click_point", pointArgs);
  assert.equal(point.point.canvas, true);
  assert.equal(point.point.client_y, 300);
  // A point click changes the page: the next one needs a fresh snapshot.
  await assert.rejects(client.execute("page.click_point", pointArgs), (error) => error.code === "browser_page_stale");
  await client.execute("page.snapshot", {});
  await assert.rejects(client.execute("page.click_point", { ...pointArgs, y: 9000 }), (error) => error.code !== undefined);
  await assert.rejects(client.execute("page.click_point", { x: 1, y: 1 }), (error) => error.code === "invalid_request");
  await client.execute("page.type", { text: "query", focused: true });
  await client.execute("tabs.handoff", { page_id: "page_1" });

  await client.close();
  const records = (await fs.readFile(logPath, "utf8")).trim().split("\n").map((line) => JSON.parse(line));
  const calls = records.filter((record) => record.event === "tool");
  assert.equal(calls.some((call) => call.name === "browser_evaluate" &&
    call.arguments.target === "e8" && call.arguments.function === BACKGROUND_CLICK_FUNCTION), true);
  assert.equal(calls.some((call) => call.name === "browser_type" && call.arguments.target === ":focus"), true);
  assert.equal(calls.some((call) => JSON.stringify(call.arguments).includes("css=.submit")), false);
  const handoff = calls.find((call) => call.name === "browser_evaluate" &&
    call.arguments.function === "() => \"sparkclaw-browser-bridge-handoff-v1\"");
  assert.ok(handoff, "explicit handoff marker was not evaluated");
  assert.equal(calls.some((call) => call.name === "browser_tabs" && call.arguments.action === "select"), true);
  assert.deepEqual(await fs.readdir(outputRoot), []);
});

test("a click that starts a navigation completes once the new document can be read", async t => {
  const open = async (reads, pageInfoNavigationMS) => {
    const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
    const logPath = path.join(dir, "fake-mcp.log");
    const factory = new PlaywrightMCPClientFactory({
      entryPoint: fixture, cwd: dir, connectTimeoutMS: 1000, outputRoot: path.join(dir, "mcp-output"), pageInfoNavigationMS,
      extraEnv: { FAKE_MCP_LOG: logPath, FAKE_MCP_CLICK_NAVIGATING_READS: String(reads) },
    });
    const client = await factory.open({ token: "test-extension-token-private", sessionID: "session-navigating-click" });
    t.after(() => client.close());
    await client.createTaskPage();
    await client.execute("page.navigate", { url: "https://example.test/path" });
    await client.execute("page.snapshot", {});
    return { client, logPath };
  };
  const settled = await open(3, 5000);
  const clicked = await settled.client.execute("page.click", { ref: "e8" });
  assert.equal(clicked.page.url, "https://example.test/path");
  await settled.client.close();
  const reads = (await fs.readFile(settled.logPath, "utf8")).trim().split("\n").map((line) => JSON.parse(line))
    .filter((record) => record.event === "tool" && record.name === "browser_evaluate" && record.arguments.function.includes("location.href"));
  assert.ok(reads.length >= 4, "the read waited out the navigation");
  // A document that never settles still fails within the budget.
  const stuck = await open(1000, 300);
  await assert.rejects(stuck.client.execute("page.click", { ref: "e8" }), (error) => error.code === "browser_extension_unavailable");
  await stuck.client.close();
});

test("a click reports how it reached the control, and an unclickable control is not applied", async t => {
  const open = async (clickResult) => {
    const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
    const factory = new PlaywrightMCPClientFactory({
      entryPoint: fixture, cwd: dir, connectTimeoutMS: 1000, outputRoot: path.join(dir, "mcp-output"),
      extraEnv: { FAKE_MCP_LOG: path.join(dir, "fake-mcp.log"), FAKE_MCP_CLICK_RESULT: JSON.stringify(clickResult) },
    });
    const client = await factory.open({ token: "test-extension-token-private", sessionID: `session-click-${clickResult}` });
    t.after(() => client.close());
    await client.createTaskPage();
    await client.execute("page.navigate", { url: "https://example.test/path" });
    await client.execute("page.snapshot", {});
    return client;
  };
  // The point was covered: the control's own click action ran.
  const covered = await open("element");
  assert.deepEqual((await covered.execute("page.click", { ref: "e8" })).click, { method: "element" });
  // Detached, disabled or hidden: nothing was dispatched.
  const hidden = await open(false);
  await assert.rejects(hidden.execute("page.click", { ref: "e8" }),
    (error) => error.code === "browser_action_not_applied" && error.notApplied === true);
});

test("a write the browser rejects before acting is not applied; a write that may have acted stays unknown", async t => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  const logPath = path.join(dir, "fake-mcp.log");
  const callLog = "\nCall log:\n  - waiting for locator('aria-ref=e5')\n  - navigated to \"https://example.test/\"";
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture, cwd: dir, connectTimeoutMS: 1000, outputRoot: path.join(dir, "mcp-output"),
    extraEnv: { FAKE_MCP_LOG: logPath, FAKE_MCP_WRITE_ERRORS: JSON.stringify([
      // Rejected in a precondition check: nothing reached the page.
      `Error: locator.fill: Error: Element is not an <input>, <textarea> or [contenteditable] element${callLog}`,
      "Error: Element is not a <select> element",
      "### Error\nError: Ref e5 not found in the current page snapshot. Try capturing new snapshot.",
      "Error: \":focus\" does not match any elements.",
      // The call may have started: its effect stays unknown.
      `Error: locator.fill: Timeout 5000ms exceeded.${callLog}`,
      "Error: Element is not an <input>, <textarea> or [contenteditable] element\n\nTarget page, context or browser has been closed",
      "Error: something the Controller does not recognise",
    ]) },
  });
  const client = await factory.open({ token: "test-extension-token-private", sessionID: "session-not-applied" });
  t.after(() => client.close());
  await client.createTaskPage();
  await client.execute("page.navigate", { url: "https://example.test/path" });
  const fresh = () => client.execute("page.snapshot", {});
  const notApplied = (code) => (error) => error.code === code && error.notApplied === true;
  const unknown = (error) => error.code === "browser_extension_unavailable" && error.notApplied !== true;

  await fresh();
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en" }), notApplied("browser_action_not_applied"));
  // A rejected write leaves the snapshot usable: the model can pick another target.
  await assert.rejects(client.execute("page.select", { ref: "e5", values: ["en"] }), notApplied("browser_action_not_applied"));
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en" }), notApplied("browser_page_stale"));
  await assert.rejects(client.execute("page.type", { text: "en", focused: true }), notApplied("browser_action_not_applied"));
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en" }), unknown);
  await fresh();
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en" }), unknown);
  await fresh();
  await assert.rejects(client.execute("page.click", { ref: "e8" }), unknown);

  // The session still works, and failures before the write call (invalid
  // arguments, a ref from a snapshot the last action invalidated) are not applied.
  await fresh();
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en", extra: true }), notApplied("invalid_request"));
  await assert.rejects(client.execute("page.click", { ref: "e8", button: "right" }), notApplied("invalid_request"));
  const filled = await client.execute("page.fill", { ref: "e5", text: "en" });
  assert.equal(filled.page.page_id, "page_1");
  await assert.rejects(client.execute("page.fill", { ref: "e5", text: "en" }), notApplied("browser_page_stale"));
  const writes = (await fs.readFile(logPath, "utf8")).trim().split("\n").map((line) => JSON.parse(line))
    .filter((record) => record.event === "tool" && ["browser_type", "browser_select_option"].includes(record.name));
  assert.equal(writes.length, 7, "pre-write failures never sent a write call");
});

test("MCP cleanup closes only the unique SparkClaw Bridge connection page", async () => {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), "sparkclaw-browser-mcp-"));
  const logPath = path.join(dir, "fake-mcp.log");
  const factory = new PlaywrightMCPClientFactory({
    entryPoint: fixture,
    cwd: dir,
    connectTimeoutMS: 1000,
    outputRoot: path.join(dir, "mcp-output"),
    extraEnv: {
      FAKE_MCP_LOG: logPath,
      FAKE_MCP_INITIAL_URL: "chrome-extension://mmlmfjhmonkocbjadbfplnigmagldckm/connect.html?redacted",
    },
  });
  const client = await factory.open({ token: "test-extension-token-private", sessionID: "session-bridge-close" });
  await client.createTaskPage();
  assert.equal(client.bridgeConnectionPage, true);
  await client.close();

  const records = (await fs.readFile(logPath, "utf8")).trim().split("\n").map((line) => JSON.parse(line));
  const closes = records.filter((record) => record.event === "tool" &&
    record.name === "browser_tabs" && record.arguments.action === "close");
  assert.deepEqual(closes.map((record) => record.arguments.index), [1, 0]);
});

test("MCP client classifies a split Bridge rejection marker without retaining stderr", async () => {
  const canary = "private-stderr-canary";
  const factory = stderrFactory({
    FAKE_MCP_STDERR_MODE: "rejected",
    FAKE_MCP_STDERR_CANARY: canary,
  });

  await assert.rejects(
    factory.open({ token: "wrong-token", sessionID: "session-rejected" }),
    (error) => {
      assert.equal(error.code, "browser_extension_rejected");
      assert.equal(error.status, 401);
      assert.equal(error.retryable, false);
      assert.equal(String(error.stack).includes(canary), false);
      assert.equal(String(error.cause ?? "").includes(canary), false);
      return true;
    },
  );
});

test("MCP client does not classify a near-match stderr marker as credential rejection", async () => {
  const factory = stderrFactory({ FAKE_MCP_STDERR_MODE: "near-match" });

  await assert.rejects(
    factory.open({ token: "test-token", sessionID: "session-unavailable" }),
    (error) => error.code === "browser_extension_unavailable" && error.retryable,
  );
});

function stderrFactory(extraEnv) {
  const outputRoot = path.join(os.tmpdir(), `sparkclaw-browser-mcp-stderr-${crypto.randomUUID()}`, "mcp-output");
  return new PlaywrightMCPClientFactory({
    entryPoint: stderrFixture,
    connectTimeoutMS: 1000,
    outputRoot,
    extraEnv,
  });
}
