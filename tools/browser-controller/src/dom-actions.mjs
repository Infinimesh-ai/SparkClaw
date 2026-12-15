export const PAGE_READ_FUNCTION = `(element) => {
  if (element !== undefined && (!(element instanceof Element) || !element.isConnected || element.ownerDocument !== document)) {
    return {error: 'browser_page_stale'};
  }
  const source = element || document.documentElement;
  // Keep non-interface markup from consuming the existing bounded HTML budget.
  // Import into a document without a browsing context: neither custom-element
  // constructors nor scripts run, and the live page and its listeners stay intact.
  const inert = document.implementation.createHTMLDocument('');
  const projection = source ? inert.importNode(source, true) : null;
  for (const node of projection?.querySelectorAll('head,script,style,noscript,template,link,meta') || []) node.remove();
  return {
    url: location.href,
    title: document.title,
    ready_state: document.readyState,
    lang: document.documentElement?.lang || '',
    text: (element ? element.innerText || '' : document.body?.innerText || document.documentElement?.innerText || '').slice(0, 120000),
    html: (projection?.outerHTML || '').slice(0, 120000),
    scroll_height: document.documentElement?.scrollHeight || 0,
  };
}`;

// Clicks the element a snapshot ref names. The element's own box gives the
// point: the center of its visible part. When a hit test there lands on the
// element (or inside it, across shadow roots), the click is synthetic mouse
// input at that point, the way a pointer would deliver it. When something
// else covers the point or no part of the box is in view, the element's own
// click action runs instead. Returns "pointer" or "element", or false when
// the element cannot be clicked (detached, disabled, hidden).
export const BACKGROUND_CLICK_FUNCTION = `(element) => {
  if (!(element instanceof Element) || !element.isConnected) return false;
  const style = getComputedStyle(element);
  let rect = element.getBoundingClientRect();
  const disabled = element.matches(":disabled") || element.getAttribute("aria-disabled") === "true";
  if (disabled || rect.width <= 0 || rect.height <= 0 || style.display === "none" ||
      style.visibility === "hidden" || Number.parseFloat(style.opacity || "1") <= 0) return false;
  const centerX = rect.left + rect.width / 2, centerY = rect.top + rect.height / 2;
  if (centerX < 0 || centerY < 0 || centerX >= window.innerWidth || centerY >= window.innerHeight) {
    element.scrollIntoView({ block: "center", inline: "center" });
    rect = element.getBoundingClientRect();
  }
  const left = Math.max(rect.left, 0), right = Math.min(rect.right, window.innerWidth);
  const top = Math.max(rect.top, 0), bottom = Math.min(rect.bottom, window.innerHeight);
  const deepest = (x, y) => {
    let hit = document.elementFromPoint(x, y);
    while (hit && hit.shadowRoot) {
      const inner = hit.shadowRoot.elementFromPoint(x, y);
      if (!inner || inner === hit) break;
      hit = inner;
    }
    return hit;
  };
  const inside = (node) => {
    for (let current = node; current; current = current.parentNode || current.host) {
      if (current === element) return true;
    }
    return false;
  };
  if (right > left && bottom > top) {
    const clientX = (left + right) / 2, clientY = (top + bottom) / 2;
    const hit = deepest(clientX, clientY);
    if (hit && inside(hit)) {
      const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX, clientY,
        screenX: window.screenX + clientX, screenY: window.screenY + clientY, button: 0 };
      const pointer = { ...base, pointerId: 1, pointerType: "mouse", isPrimary: true };
      const PointerCtor = typeof PointerEvent === "function" ? PointerEvent : MouseEvent;
      hit.dispatchEvent(new PointerCtor("pointerover", { ...pointer, buttons: 0 }));
      hit.dispatchEvent(new MouseEvent("mouseover", { ...base, buttons: 0 }));
      hit.dispatchEvent(new MouseEvent("mousemove", { ...base, buttons: 0 }));
      hit.dispatchEvent(new PointerCtor("pointerdown", { ...pointer, buttons: 1 }));
      hit.dispatchEvent(new MouseEvent("mousedown", { ...base, buttons: 1 }));
      const focusable = hit.closest("a[href], button, input, select, textarea, summary, [tabindex], [contenteditable]") || element;
      if (typeof focusable.focus === "function") focusable.focus({ preventScroll: true });
      hit.dispatchEvent(new PointerCtor("pointerup", { ...pointer, buttons: 0 }));
      hit.dispatchEvent(new MouseEvent("mouseup", { ...base, buttons: 0 }));
      hit.dispatchEvent(new MouseEvent("click", { ...base, buttons: 0, detail: 1 }));
      return "pointer";
    }
  }
  if (typeof element.click !== "function") return false;
  element.click();
  return "element";
}`;

// The layout viewport a screenshot shows: its CSS size, the device pixel
// ratio, the scroll position and the document size. A point located on the
// screenshot is converted to page coordinates with these values.
export const VIEWPORT_METRICS_FUNCTION = `() => ({
  width: window.innerWidth, height: window.innerHeight,
  device_pixel_ratio: window.devicePixelRatio || 1,
  scroll_x: Math.round(window.scrollX), scroll_y: Math.round(window.scrollY),
  page_width: Math.max(document.documentElement?.scrollWidth || 0, window.innerWidth),
  page_height: Math.max(document.documentElement?.scrollHeight || 0, window.innerHeight),
  visual_scale: window.visualViewport?.scale || 1,
})`;

// Clicks one point of the page that no snapshot control covers (a canvas
// drawing, a custom control without an accessible interface). The point is
// in document CSS pixels, bound to the viewport the screenshot showed: a
// different viewport size or scroll position, a point inside an embedded
// frame, or a disabled element refuses before any event is dispatched. A
// point outside the viewport is scrolled into view first. The click is the
// same synthetic input the background element click uses.
// VISUAL_SURFACES_FUNCTION lists the visible page areas an accessibility
// snapshot cannot describe: canvases, standalone SVG drawings, embedded
// objects and role=application regions, in viewport CSS pixels. An SVG inside
// a named control is that control's icon and is described by the control.
export const VISUAL_SURFACES_FUNCTION = `() => {
  const surfaces = [];
  for (const element of document.querySelectorAll('canvas, svg, embed, object, [role="application"]')) {
    const tag = element.tagName.toLowerCase();
    if (tag === 'svg' && (element.parentElement?.closest('svg') ||
        element.closest('a, button, [role="button"], [role="link"], [aria-label], [title]'))) continue;
    const rect = element.getBoundingClientRect();
    if (rect.width < 48 || rect.height < 24) continue;
    const style = getComputedStyle(element);
    if (style.display === 'none' || style.visibility === 'hidden' || Number(style.opacity) === 0) continue;
    surfaces.push({ kind: element.getAttribute('role') === 'application' ? 'application' : tag,
      x: Math.round(rect.left), y: Math.round(rect.top), width: Math.round(rect.width), height: Math.round(rect.height) });
    if (surfaces.length >= 20) break;
  }
  return surfaces;
}`;

export function pointClickFunction({ x, y, viewport }) {
  const input = JSON.stringify({ x, y, viewport });
  return `() => {
  const input = ${input};
  const refuse = (reason) => ({ status: 'refused', reason });
  const view = input.viewport;
  if (Math.abs(window.innerWidth - view.width) > 1 || Math.abs(window.innerHeight - view.height) > 1 ||
      Math.abs(window.scrollX - view.scroll_x) > 1 || Math.abs(window.scrollY - view.scroll_y) > 1) return refuse('viewport_changed');
  let clientX = input.x - window.scrollX, clientY = input.y - window.scrollY;
  let scrolled = false;
  if (clientX < 0 || clientY < 0 || clientX >= window.innerWidth || clientY >= window.innerHeight) {
    window.scrollTo(Math.max(0, input.x - window.innerWidth / 2), Math.max(0, input.y - window.innerHeight / 2));
    clientX = input.x - window.scrollX; clientY = input.y - window.scrollY;
    scrolled = true;
    if (clientX < 0 || clientY < 0 || clientX >= window.innerWidth || clientY >= window.innerHeight) return refuse('point_outside_page');
  }
  const element = document.elementFromPoint(clientX, clientY);
  if (!element) return refuse('no_element');
  const tag = element.tagName.toLowerCase();
  if (tag === 'iframe' || tag === 'frame' || tag === 'embed' || tag === 'object') return refuse('embedded_frame');
  if (element.matches(':disabled') || element.closest('[aria-disabled="true"]')) return refuse('disabled');
  const base = { bubbles: true, cancelable: true, composed: true, view: window, clientX, clientY,
    screenX: window.screenX + clientX, screenY: window.screenY + clientY, button: 0 };
  const pointer = { ...base, pointerId: 1, pointerType: 'mouse', isPrimary: true };
  const PointerCtor = typeof PointerEvent === 'function' ? PointerEvent : MouseEvent;
  element.dispatchEvent(new PointerCtor('pointerover', { ...pointer, buttons: 0 }));
  element.dispatchEvent(new MouseEvent('mouseover', { ...base, buttons: 0 }));
  element.dispatchEvent(new MouseEvent('mousemove', { ...base, buttons: 0 }));
  element.dispatchEvent(new PointerCtor('pointerdown', { ...pointer, buttons: 1 }));
  element.dispatchEvent(new MouseEvent('mousedown', { ...base, buttons: 1 }));
  if (typeof element.focus === 'function') element.focus({ preventScroll: true });
  element.dispatchEvent(new PointerCtor('pointerup', { ...pointer, buttons: 0 }));
  element.dispatchEvent(new MouseEvent('mouseup', { ...base, buttons: 0 }));
  element.dispatchEvent(new MouseEvent('click', { ...base, buttons: 0, detail: 1 }));
  const text = (element.getAttribute('aria-label') || element.getAttribute('title') || element.innerText || '').trim().replace(/\\s+/g, ' ').slice(0, 80);
  return { status: 'clicked', tag, canvas: tag === 'canvas', text, client_x: Math.round(clientX), client_y: Math.round(clientY), scrolled };
}`;
}
