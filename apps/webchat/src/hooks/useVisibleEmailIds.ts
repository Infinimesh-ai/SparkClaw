import { useEffect, useState } from "react";

// Tracks which [data-email-id] elements inside the scroll viewport are on (or
// near) screen, so per-mail content loads lazily as the reader scrolls. Ids
// stay in the set once seen. Without IntersectionObserver every id is visible.
export function useVisibleEmailIds(viewport: HTMLElement | null, idsKey: string) {
  const [visible, setVisible] = useState<ReadonlySet<string> | undefined>(undefined);
  useEffect(() => {
    if (!viewport || typeof IntersectionObserver === "undefined") { setVisible(undefined); return; }
    const seen = new Set<string>();
    setVisible(new Set());
    const observer = new IntersectionObserver((entries) => {
      let changed = false;
      for (const entry of entries) {
        const id = (entry.target as HTMLElement).dataset.emailId;
        if (id && entry.isIntersecting && !seen.has(id)) { seen.add(id); changed = true; }
      }
      if (changed) setVisible(new Set(seen));
    }, { root: viewport, rootMargin: "400px 0px" });
    viewport.querySelectorAll<HTMLElement>("[data-email-id]").forEach((element) => observer.observe(element));
    return () => observer.disconnect();
  }, [viewport, idsKey]);
  return visible;
}
