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
