import { PRESENTATION_ROUTES, TYPED_ROUTES } from "./link-domain-routes.mjs";

function matchesPrefix(pathname, prefix) {
  return pathname === prefix || pathname.startsWith(`${prefix}/`);
}

// Routes the main process reaches itself and the renderer never does: mail
// sync reads mailboxes, batches and attachments (mail-sync-client.mjs).
const MAIN_PROCESS_PREFIXES = Object.freeze(["/api/v1/mail"]);

// Services of the shared WebChat screens that have no typed route. The
// proxy has always passed them and the link answers them (the device
// screens with consoleRoute, the rest as unavailable), so the renderer's
// answers for them stay as they were.
const UNTYPED_PREFIXES = Object.freeze([
  "/api/approvals", "/api/artifacts", "/api/clients", "/api/delivery-endpoints", "/api/evals", "/api/memories",
  "/api/memory-candidates", "/api/speech", "/api/tool-policy", "/api/traces", "/api/workbench", "/api/workspace/screenshots",
]);
const UNTYPED_PATHS = Object.freeze(["/api/documents/file"]);

// The literal segments a route path starts with, up to its first record.
function literalSegments(path) {
  const segments = path.split("/");
  const record = segments.findIndex((segment) => segment.startsWith("{"));
  return record < 0 ? segments : segments.slice(0, record);
}

// The allow-list the link's routes open: each API area (/api/<area>) a
// route reaches opens the literal path all of its routes share, and a path
// outside /api/ (the readiness read) opens only itself.
function routeAllowList(paths) {
  const areas = new Map(), exact = new Set();
  for (const path of paths) {
    if (!path.startsWith("/api/")) { exact.add(path); continue; }
    const segments = literalSegments(path), area = segments.slice(0, 3).join("/");
    const shared = areas.get(area);
    if (!shared) { areas.set(area, segments); continue; }
    let length = 0;
    while (length < shared.length && length < segments.length && shared[length] === segments[length]) length++;
    areas.set(area, shared.slice(0, length));
  }
  return { prefixes: [...areas.values()].map((segments) => segments.join("/")), paths: [...exact] };
}

const ROUTES = routeAllowList([...TYPED_ROUTES.map((route) => route.path), ...Object.keys(PRESENTATION_ROUTES).map((key) => key.slice(key.indexOf(" ") + 1))]
  .filter((path) => !MAIN_PROCESS_PREFIXES.some((prefix) => matchesPrefix(path, prefix))));

// The paths the proxy passes with everything below them, and the paths it
// passes alone.
export const PROXY_API_PREFIXES = Object.freeze([...new Set([...ROUTES.prefixes, ...UNTYPED_PREFIXES])].sort());
export const PROXY_API_PATHS = Object.freeze([...new Set([...ROUTES.paths, ...UNTYPED_PATHS])].sort());

// The workbench Mac renderer may use the same global settings, mail and presentation
// APIs as WebChat. Conversation history, schedules and uploads remain owned by
// the client-local store and are deliberately absent from this allowlist.
export function proxyAPIAllowed(pathname) {
  try { pathname = decodeURIComponent(pathname); } catch { return false; }
  // Website sessions are established in the backend browser. Desktop clients
  // can inspect/check those accounts but cannot initiate their sign-in flow.
  if (/^\/api\/email\/providers\/[^/]+\/login-browser\/?$/u.test(pathname) ||
      /^\/api\/browser\/extension\/ai-platforms\/[^/]+\/login\/?$/u.test(pathname)) return false;
  if (PROXY_API_PATHS.includes(pathname)) return true;
  return PROXY_API_PREFIXES.some((prefix) => matchesPrefix(pathname, prefix));
}

const TRANSIENT_BACKEND_STATES = new Set(["reconnecting", "service_unavailable"]);

// Views mounted while a saved connection is still being verified (app start,
// update relaunch, reconnect) wait briefly for it instead of failing before
// anything was sent. Any other state, abort or timeout answers immediately.
export function settledBackendState({ state, subscribe, signal, timeoutMS = 15000 }) {
  if (!TRANSIENT_BACKEND_STATES.has(state()) || signal?.aborted) return Promise.resolve(state());
  return new Promise((resolve) => {
    let done = false;
    let unsubscribe = () => {};
    const finish = () => {
      if (done) return;
      done = true;
      clearTimeout(timer);
      unsubscribe();
      signal?.removeEventListener("abort", finish);
      resolve(state());
    };
    const timer = setTimeout(finish, timeoutMS);
    signal?.addEventListener("abort", finish, { once: true });
    unsubscribe = subscribe(() => { if (!TRANSIENT_BACKEND_STATES.has(state())) finish(); });
  });
}
