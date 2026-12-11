import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import test from "node:test";

import { configureDiagnostics, ignoreError, recordIgnoredError } from "../src/main/diagnostics.mjs";

test("ignored errors are recorded once per scope interval and resolve to undefined", async () => {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "sparkclaw-diagnostics-"));
  try {
    configureDiagnostics(path.join(directory, "logs"));
    const value = await Promise.reject(Object.assign(new Error("socket closed"), { code: "ECONNRESET" })).catch(ignoreError("test.first"));
    assert.equal(value, undefined);
    recordIgnoredError("test.first", new Error("again"));
    recordIgnoredError("test.second", "plain");
    const lines = fs.readFileSync(path.join(directory, "logs", "desktop-diagnostics.log"), "utf8").trim().split("\n").map((line) => JSON.parse(line));
    assert.deepEqual(lines.map((line) => line.scope), ["test.first", "test.second"]);
    assert.equal(lines[0].code, "ECONNRESET");
    assert.equal(lines[0].message, "socket closed");
    assert.equal(lines[1].message, "plain");
  } finally {
    configureDiagnostics(null);
    fs.rmSync(directory, { recursive: true, force: true });
  }
});

test("an unconfigured process records nothing and never throws", () => {
  configureDiagnostics(null);
  assert.doesNotThrow(() => recordIgnoredError("test.off", new Error("x")));
});
