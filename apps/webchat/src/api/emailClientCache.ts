// Client-side cache for the head pages of mail lists. Cached values are shown
// immediately and are always revalidated; they never trigger backend work.
// IndexedDB keeps the cache across restarts (WebChat and SparkX); when it is
// unavailable the cache lives only in memory for this page.

type Entry = { key: string; value: unknown; saved_at: number };

// The page versions of JingSi's mail domain are not those of SparkClaw's, so
// its lists are kept apart from what earlier releases stored.
const DB_NAME = "sparkclaw-email-threads";
const RETIRED_DB_NAME = "sparkclaw-email-cache";
const STORE = "entries";
const MAX_ENTRIES = 3000;
const memory = new Map<string, Entry>();
let opening: Promise<IDBDatabase | null> | null = null;
let writes = 0;

function open(): Promise<IDBDatabase | null> {
  if (opening) return opening;
  opening = new Promise((resolve) => {
    try {
      if (typeof indexedDB === "undefined") return resolve(null);
      indexedDB.deleteDatabase(RETIRED_DB_NAME);
      const request = indexedDB.open(DB_NAME, 1);
      request.onupgradeneeded = () => {
        const store = request.result.createObjectStore(STORE, { keyPath: "key" });
        store.createIndex("saved_at", "saved_at");
      };
      request.onsuccess = () => resolve(request.result);
      request.onerror = () => resolve(null);
      request.onblocked = () => resolve(null);
    } catch {
      resolve(null);
    }
  });
  return opening;
}

function done(tx: IDBTransaction) {
  return new Promise<void>((resolve) => { tx.oncomplete = tx.onerror = tx.onabort = () => resolve(); });
}

export async function readEmailCache<T>(keys: string[]): Promise<Map<string, T>> {
  const out = new Map<string, T>();
  const missing = keys.filter((key) => {
    const hit = memory.get(key);
    if (hit) out.set(key, hit.value as T);
    return !hit;
  });
  if (!missing.length) return out;
  const db = await open();
  if (!db) return out;
  try {
    const tx = db.transaction(STORE, "readonly");
    const store = tx.objectStore(STORE);
    await Promise.all(missing.map((key) => new Promise<void>((resolve) => {
      const request = store.get(key);
      request.onsuccess = () => {
        const entry = request.result as Entry | undefined;
        if (entry) { memory.set(key, entry); out.set(key, entry.value as T); }
        resolve();
      };
      request.onerror = () => resolve();
    })));
  } catch { /* cache is best effort */ }
  return out;
}

export async function writeEmailCache(values: Array<[string, unknown]>) {
  if (!values.length) return;
  const now = Date.now();
  const entries = values.map(([key, value]) => ({ key, value, saved_at: now }));
  for (const entry of entries) memory.set(entry.key, entry);
  if (memory.size > MAX_ENTRIES) for (const key of [...memory.keys()].slice(0, memory.size - MAX_ENTRIES)) memory.delete(key);
  const db = await open();
  if (!db) return;
  try {
    const tx = db.transaction(STORE, "readwrite");
    const store = tx.objectStore(STORE);
    for (const entry of entries) store.put(entry);
    await done(tx);
    writes += entries.length;
    if (writes >= 200) { writes = 0; await prune(db); }
  } catch { /* cache is best effort */ }
}

// Keep the newest MAX_ENTRIES; the oldest saves go first.
async function prune(db: IDBDatabase) {
  const tx = db.transaction(STORE, "readwrite");
  const store = tx.objectStore(STORE);
  const count = await new Promise<number>((resolve) => { const r = store.count(); r.onsuccess = () => resolve(r.result); r.onerror = () => resolve(0); });
  let excess = count - MAX_ENTRIES;
  if (excess > 0) {
    const cursor = store.index("saved_at").openCursor();
    cursor.onsuccess = () => {
      const current = cursor.result;
      if (!current || excess-- <= 0) return;
      current.delete();
      current.continue();
    };
  }
  await done(tx);
}

export function resetEmailCacheForTests() {
  memory.clear();
  writes = 0;
}
