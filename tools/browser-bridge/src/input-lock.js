// While SparkClaw drives a task tab, the owner's own input does not reach the
// page: trusted input events are stopped before the page sees them, and an
// attempt makes the toolbar's control swap prompt the owner. The task's own
// input (relayed CDP Input commands) passes while the Bridge opens a bypass.
// Synthetic events the task dispatches in the page are not trusted and pass.
(() => {
  const BLOCKED = [
    "pointerdown", "pointerup", "mousedown", "mouseup", "click", "dblclick", "auxclick", "contextmenu",
    "keydown", "keyup", "keypress", "beforeinput", "paste", "cut", "drop", "dragstart",
    "wheel", "touchstart", "touchmove", "touchend",
  ];
  const ATTEMPTS = new Set(["pointerdown", "keydown", "wheel", "touchstart"]);
  const ATTEMPT_INTERVAL_MS = 600;
  let locked = false;
  let bypass = false;
  let lastAttempt = 0;

  const stop = (event) => {
    if (!locked || bypass || !event.isTrusted) return;
    if (event.cancelable) event.preventDefault();
    event.stopImmediatePropagation();
    if (!ATTEMPTS.has(event.type)) return;
    const now = Date.now();
    if (now - lastAttempt < ATTEMPT_INTERVAL_MS) return;
    lastAttempt = now;
    chrome.runtime.sendMessage({ type: "sparkclawInputAttempt" }).catch(() => {});
  };
  for (const type of BLOCKED) window.addEventListener(type, stop, { capture: true, passive: false });

  const apply = (state) => {
    if (!state || typeof state.locked !== "boolean") return;
    locked = state.locked;
    bypass = state.bypass === true;
  };
  chrome.runtime.onMessage.addListener((message, _sender, respond) => {
    if (message?.type !== "sparkclawInputLock") return false;
    apply(message);
    respond({ ok: true });
    return false;
  });
  chrome.runtime.sendMessage({ type: "sparkclawInputLockState" }).then(apply, () => {});
})();
