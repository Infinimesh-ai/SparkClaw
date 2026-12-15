import { ControllerError } from "./errors.mjs";

export function clientError(error) {
  if (error instanceof ControllerError) return error;
  return new ControllerError("browser_extension_unavailable", "browser extension is unavailable", {
    status: 503,
    retryable: true,
    cause: error,
  });
}

// The page replaced its document while a tool's script ran in it. Reading the
// page again on the new document is safe; the read changed nothing.
export const NAVIGATION_IN_PROGRESS = "navigation_in_progress";
export function navigationInProgress() {
  return new ControllerError("browser_extension_unavailable", "browser extension is unavailable", {
    status: 503,
    retryable: true,
    diagnosticReason: NAVIGATION_IN_PROGRESS,
  });
}

export function extensionRejected() {
  return new ControllerError("browser_extension_rejected", "browser extension rejected the credential", {
    status: 401,
    retryable: false,
  });
}

export function pageStale(detail) {
  return new ControllerError("browser_page_stale", "browser page generation is stale", {
    status: 409,
    cause: new Error(detail),
  });
}

export function clientContractError() {
  return new ControllerError("browser_extension_unavailable", "browser extension is unavailable", {
    status: 503,
    retryable: true,
  });
}

// A page action that failed before its write call was sent changed nothing.
// The error keeps its code (a stale page stays browser_page_stale) and is
// marked so the client can record the action as not applied.
export function notApplied(error) {
  const safe = error instanceof ControllerError ? error : clientError(error);
  if (safe.notApplied) return safe;
  return new ControllerError(safe.code, safe.message, {
    status: safe.status,
    retryable: safe.retryable,
    cause: safe.cause ?? error,
    diagnosticReason: safe.diagnosticReason,
    diagnosticContext: safe.diagnosticContext,
    notApplied: true,
  });
}

// The browser rejected a write call in a precondition check: the element
// cannot take this action. Choosing another target can succeed.
export const ACTION_NOT_APPLIED = "action_not_applied";
export function actionNotApplied() {
  return new ControllerError("browser_action_not_applied", "browser action was not applied to the page", {
    status: 422,
    diagnosticReason: ACTION_NOT_APPLIED,
    notApplied: true,
  });
}

// Playwright and the pinned MCP check a write call before it acts: the
// arguments must match the tool schema, the target ref must resolve in the
// current snapshot, and the element must be able to take the action. These
// checks throw before any input event or DOM write. Each pattern matches the
// stable part of one family of messages, independent of the prefix
// ("Error: locator.fill: ...") and of the element names listed.
const NOT_APPLIED_FAILURES = Object.freeze([
  { reason: "target_missing", pattern: /\bref\s+\S+\s+not\s+found\b/iu },
  { reason: "target_unmatched", pattern: /\bdoes\s+not\s+match\s+any\s+elements?\b/iu },
  { reason: "target_ambiguous", pattern: /\bstrict\s+mode\s+violation\b/iu },
  { reason: "invalid_arguments", pattern: /\binvalid\s+arguments\s+for\s+tool\b/iu },
  { reason: "invalid_arguments", pattern: /\btool\s+"[^"\n]*"\s+not\s+found\b/iu },
  { reason: "element_kind", pattern: /\b(?:element|node)\s+is\s+not\s+an?\s+(?:<|html|input|select|checkbox|element)/iu },
  { reason: "element_kind", pattern: /\bnot\s+an?\s+(?:input|select|checkbox)\b/iu },
  { reason: "element_kind", pattern: /\binput\s+of\s+type\s+"[^"\n]*"\s+cannot\s+be\s+filled\b/iu },
  { reason: "element_kind", pattern: /\bcannot\s+type\s+text\s+into\s+input\b/iu },
  { reason: "invalid_value", pattern: /\bmalformed\s+value\b/iu },
]);

// Any sign that the call ran out of time, lost its page or document, or was
// interrupted wins: the action may already have started.
const UNCERTAIN_FAILURE = /\btime(?:d)?\s*out\b|\btimeout\b|\bexceeded\b|\bclosed\b|\bcontext\s+was\s+destroyed\b|\bnavigat|\bcrash|\bdisconnect|\bdetached\b|\bnot\s+(?:connected|attached)\b|\babort|\binterrupt|\bcancel/iu;

// Returns the precondition reason when the failed write call provably did
// not reach the page, or "" when its effect is unknown.
export function writeFailureNotApplied(result) {
  const messages = toolErrorMessages(result);
  if (messages.length === 0 || messages.some((message) => UNCERTAIN_FAILURE.test(message))) return "";
  // Several messages (an error plus unhandled rejections) must all be
  // precondition failures.
  let reason = "";
  for (const message of messages) {
    const match = NOT_APPLIED_FAILURES.find(({ pattern }) => pattern.test(message));
    if (!match) return "";
    reason ||= match.reason;
  }
  return reason;
}

function toolErrorMessages(result) {
  const texts = [];
  for (const item of Array.isArray(result?.content) ? result.content : []) {
    if (item?.type !== "text" || typeof item.text !== "string") continue;
    let text = item.text;
    try {
      const payload = JSON.parse(text);
      if (typeof payload?.error === "string") text = payload.error;
    } catch {
      // The MCP's markdown form carries the message as plain text.
    }
    texts.push(text);
  }
  // Playwright appends a "Call log:" of the steps it took; it describes
  // progress, not the failure, and is not classified.
  return texts.join("\n\n").split(/\n\s*\n/u)
    .map((message) => message.split(/^\s*call\s+log\s*:/imu)[0].replace(/^#+\s*error\s*$/gimu, "").trim())
    .filter(Boolean);
}

// The owner took the task's pages in the Bridge: the operation did not start.
export function ownerControl() {
  return new ControllerError("browser_owner_control", "the owner has taken control of the browser page", {
    status: 409,
    notApplied: true,
  });
}
