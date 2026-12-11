import fs from "node:fs";
import path from "node:path";

// Errors the desktop deliberately does not surface (best-effort cleanup,
// background sync, optional capabilities) are recorded here instead of being
// dropped silently. The log holds no request content: only the scope, the
// error's name and code, and a bounded message.

const maxBytes = 1 << 20;
const minIntervalMs = 5_000;
const maxMessageLength = 300;

let target = null;
const lastWrite = new Map();

// configureDiagnostics directs the log to directory; null turns it off. A
// process that never configures it (preview workers, tests) records nothing.
export function configureDiagnostics(directory) {
  if (!directory) {
    target = null;
    return;
  }
  fs.mkdirSync(directory, { recursive: true, mode: 0o700 });
  target = path.join(directory, "desktop-diagnostics.log");
}

// recordIgnoredError records one ignored error. It never throws, and writes at
// most one line per scope every few seconds so a failing loop cannot fill the
// disk.
export function recordIgnoredError(scope, error, now = Date.now()) {
  if (!target) return;
  const previous = lastWrite.get(scope);
  if (previous !== undefined && now - previous < minIntervalMs) return;
  lastWrite.set(scope, now);
  const line = JSON.stringify({
    at: new Date(now).toISOString(),
    scope,
    name: typeof error?.name === "string" ? error.name : undefined,
    code: typeof error?.code === "string" || typeof error?.code === "number" ? error.code : undefined,
    message: String(error?.message ?? error ?? "").slice(0, maxMessageLength),
  }) + "\n";
  try {
    rotateIfFull(target);
    fs.appendFileSync(target, line, { mode: 0o600 });
  } catch {
    // Diagnostics must never turn an ignored error into a failure.
  }
}

// ignoreError is a promise rejection handler that records the error and
// resolves to undefined, like `() => {}`.
export function ignoreError(scope) {
  return (error) => {
    recordIgnoredError(scope, error);
  };
}

function rotateIfFull(file) {
  let size;
  try {
    size = fs.statSync(file).size;
  } catch {
    return;
  }
  if (size >= maxBytes) fs.renameSync(file, `${file}.1`);
}
