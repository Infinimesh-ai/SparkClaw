import assert from "node:assert/strict";
import { EventEmitter } from "node:events";
import test from "node:test";

import { BrowserLoginLauncher } from "../src/browser-login-launcher.mjs";

test("login launcher opens only AI platform pages in the persistent profile", async () => {
  const spawned = [];
  const launcher = new BrowserLoginLauncher({
    executablePath: "/opt/browser/launcher",
    userDataDir: "/home/owner/profile",
    electronAdapter: { socketPath: "/run/adapter.sock", secretPath: "/run/adapter-secret" },
    extraEnv: { PLAYWRIGHT_MCP_EXTENSION_TOKEN: "secret", PLAYWRIGHT_CLI_SESSION: "s", KEEP: "1" },
    spawn(file, args, options) {
      const child = new EventEmitter();
      child.unref = () => { child.unrefed = true; };
      spawned.push({ file, args, options, child });
      queueMicrotask(() => child.emit("spawn"));
      return child;
    },
  });
  assert.equal(launcher.loginURL("claude"), "https://claude.ai/");
  for (const provider of ["qq_mail", "gmail", "outlook"]) {
    assert.throws(() => launcher.loginURL(provider), (error) => error.code === "invalid_request");
  }
  await launcher.open("https://claude.ai/");
  assert.equal(spawned.length, 1);
  const [{ file, args, options, child }] = spawned;
  assert.equal(file, "/opt/browser/launcher");
  assert.deepEqual(args, ["--user-data-dir=/home/owner/profile", "https://claude.ai/"]);
  assert.equal(options.detached, true);
  assert.equal(options.stdio, "ignore");
  assert.equal(options.env.KEEP, "1");
  assert.equal(options.env.PLAYWRIGHT_MCP_EXTENSION_TOKEN, undefined);
  assert.equal(options.env.PLAYWRIGHT_CLI_SESSION, undefined);
  assert.equal(options.env.SPARKCLAW_ELECTRON_ADAPTER_SOCKET, "/run/adapter.sock");
  assert.equal(options.env.SPARKCLAW_ELECTRON_ADAPTER_SECRET_FILE, "/run/adapter-secret");
  assert.equal(child.unrefed, true);
});

test("login launcher requires absolute browser paths", async () => {
  const launcher = new BrowserLoginLauncher({ executablePath: "", userDataDir: "/profile", spawn() { throw new Error("must not spawn"); } });
  await assert.rejects(launcher.open("https://grok.com/"), (error) => error.code === "browser_extension_unavailable");
});
