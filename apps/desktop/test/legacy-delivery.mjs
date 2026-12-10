import crypto from "node:crypto";

// Writes the rows the retired HTTP result-delivery path stored for a final
// answer: the assistant message, its delivery receipt and output files, and any
// clarification record. Installations from that era still carry these rows, so
// tests use this to cover how current code reads, migrates and deletes them.
// Returns the receipt { sequence, digest } that acknowledge() expects.
export function legacyDelivery(store, scope, requestID, { content, files = [], clarification } = {}) {
  const task = store.request(scope, requestID);
  const saved = files.map(({ name, bytes }) => store.saveFile(scope, task.conversation_id, name, bytes));
  const digest = crypto.createHash("sha256").update(JSON.stringify({ content, files: saved.map((file) => file.sha256), clarification })).digest("hex");
  const now = new Date().toISOString(), messageID = crypto.randomUUID();
  store.db.exec("BEGIN IMMEDIATE");
  try {
    store.db.prepare("INSERT INTO messages VALUES(?,?,?,?,?)").run(messageID, task.conversation_id, "assistant", content, now);
    if (clarification) store.db.prepare("INSERT INTO message_clarifications VALUES(?,?)").run(messageID, JSON.stringify(clarification));
    store.db.prepare("INSERT INTO deliveries(request_id,sequence,digest) VALUES(?,1,?)").run(requestID, digest);
    store.db.prepare("INSERT INTO message_deliveries(message_id,request_id,sequence) VALUES(?,?,1)").run(messageID, requestID);
    for (const file of saved) {
      store.db.prepare("INSERT INTO message_files VALUES(?,?)").run(messageID, file.id);
      store.db.prepare("INSERT INTO delivery_files VALUES(?,1,?,?)").run(requestID, file.id, `remote-${file.id}`);
    }
    store.db.prepare("UPDATE tasks SET status='saved',updated_at=? WHERE request_id=?").run(now, requestID);
    store.db.prepare("UPDATE schedules SET state='completed' WHERE request_id=?").run(requestID);
    store.db.prepare("UPDATE conversations SET updated_at=? WHERE id=?").run(now, task.conversation_id);
    store.db.exec("COMMIT");
  } catch (error) { store.db.exec("ROLLBACK"); throw error; }
  return { sequence: 1, digest };
}
