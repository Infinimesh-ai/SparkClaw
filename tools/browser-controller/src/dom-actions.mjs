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

export const BACKGROUND_CLICK_FUNCTION = `(element) => {
  if (!(element instanceof Element) || !element.isConnected || typeof element.click !== "function") return false;
  const style = getComputedStyle(element);
  const rect = element.getBoundingClientRect();
  const disabled = element.matches(":disabled") || element.getAttribute("aria-disabled") === "true";
  if (disabled || rect.width <= 0 || rect.height <= 0 || style.display === "none" ||
      style.visibility === "hidden" || Number.parseFloat(style.opacity || "1") <= 0) return false;
  element.scrollIntoView({ block: "center", inline: "center" });
  element.click();
  return true;
}`;
