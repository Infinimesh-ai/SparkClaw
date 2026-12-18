import { useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from "react";
import type { Copy } from "../i18n";

import { ApprovalFields, approvalFormValid, singleChoiceForm, supportedApprovalForm, type ApprovalInputForm, type ApprovalInputValues } from "./approvalInputForm";

export type ApprovalChoice = "approve" | "reject";
export type ApprovalDecisionResult = void | { resolved: false; not_sent: true };

// The caller keys this component by the original approval and its immutable
// content identity. The two buttons are the decision: one click sends it. A
// question with one short list is answered by clicking a row, which sends it; a
// larger form is filled in first, and its submit button stays disabled until it
// is valid.
// lockOnAttempt keeps a failed answer fixed for digest-bound approvals, where
// only the original decision may be retried.
// kind "browser_handoff" asks the owner to do a browser step themselves:
// the same box, with its choices read as 已完成 (the owner did it) and 取消.
export function ComposerApproval({ text, summary, details, unavailable, approveUnavailable, expiresAt, decision, lockOnAttempt = false, inputForm, inputValues, kind, onDecide }: {
  text: Copy;
  kind?: string;
  summary: string;
  details: ReactNode;
  unavailable?: string;
  approveUnavailable?: string;
  expiresAt?: string;
  decision?: ApprovalChoice | null;
  lockOnAttempt?: boolean;
  inputForm?: ApprovalInputForm;
  inputValues?: ApprovalInputValues;
  onDecide: (choice: ApprovalChoice, inputs?: ApprovalInputValues) => Promise<ApprovalDecisionResult>;
}) {
  const copy = text.approval.composer;
  const handoff = kind === "browser_handoff";
  const [values, setValues] = useState<ApprovalInputValues>(inputValues ?? {});
  const supported = !inputForm || supportedApprovalForm(inputForm);
  const approveBlocked = approveUnavailable || (!supported ? copy.unsupportedForm : undefined);
  const id = useId();
  const [attempted, setAttempted] = useState<ApprovalChoice | null>(null);
  const [sending, setSending] = useState(false);
  const [received, setReceived] = useState(false);
  const [error, setError] = useState("");
  const inFlight = useRef(false);
  const [now, setNow] = useState(Date.now);
  const deadline = expiresAt === undefined ? undefined : Date.parse(expiresAt);
  const expired = deadline !== undefined && (!Number.isFinite(deadline) || deadline <= Math.max(now, Date.now()));
  const lockedChoice = decision || (lockOnAttempt ? attempted : null);
  const disabled = Boolean(unavailable || expired || sending || received);
  useEffect(() => {
    if (deadline === undefined || !Number.isFinite(deadline)) return;
    if (deadline <= Date.now()) { if (now < deadline) setNow(Date.now()); return; }
    const timer = window.setTimeout(() => setNow(Date.now()), Math.min(deadline - Date.now() + 1, 2_147_483_647));
    return () => window.clearTimeout(timer);
  }, [deadline, now]);

  const blocked = (choice: ApprovalChoice, answers = values) => disabled || Boolean(lockedChoice && lockedChoice !== choice)
    || (choice === "approve" && Boolean(approveBlocked || (inputForm && !approvalFormValid(inputForm, answers))));

  // answers is a question's picked row, sent with the click that picked it.
  async function decide(choice: ApprovalChoice, answers = values) {
    if (blocked(choice, answers) || inFlight.current) return;
    // Also check at the event boundary in case the tab's timer was suspended.
    if (deadline !== undefined && (!Number.isFinite(deadline) || deadline <= Date.now())) {
      setNow(Date.now()); return;
    }
    inFlight.current = true; setSending(true); setAttempted(choice); setError("");
    try {
      const result = inputForm && choice === "approve"
        ? await onDecide(choice, structuredClone(answers)) : await onDecide(choice);
      if (result?.not_sent) {
        setAttempted(null);
        setError(copy.notSent);
        return;
      }
      setReceived(true);
    } catch (reason) { setError(reason instanceof Error ? reason.message : copy.submitFailed); }
    finally { inFlight.current = false; setSending(false); }
  }

  // A question with one list of answers: its rows are numbered, and a click or 1-9 sends that answer at once.
  const question = supported && singleChoiceForm(inputForm);
  const pick = (answers: ApprovalInputValues) => { setValues(answers); void decide("approve", answers); };
  function keyDown(event: KeyboardEvent<HTMLElement>) {
    if (event.defaultPrevented || event.repeat || event.nativeEvent.isComposing || event.altKey) return;
    const target = event.target as HTMLElement;
    const command = event.metaKey || event.ctrlKey;
    const typing = target.matches("select, textarea, input:not([type=radio], [type=checkbox])");
    if (event.key === "Enter" && (command || (question && target.matches("input[type=radio]")))) {
      event.preventDefault(); void decide("approve");
    } else if (event.key === "Escape" && !command && !typing && !lockedChoice) {
      event.preventDefault(); void decide("reject");
    } else if (question && !command && !typing && /^[1-9]$/u.test(event.key)) {
      const row = event.currentTarget.querySelectorAll<HTMLInputElement>(".approvalChoice input")[Number(event.key) - 1];
      const entry = inputForm?.entries[0], field = entry?.fields?.[0];
      if (row && entry && field && !row.matches(":disabled")) {
        event.preventDefault(); row.focus(); row.click();
        pick({ [entry.id]: { [field.name]: row.value } });
      }
    }
  }

  const status = expired ? copy.expired : unavailable || (received ? copy.received : "");
  const retrying = Boolean(lockedChoice && !sending && !received);
  const approveLabel = inputForm ? inputForm.submit_label || copy.completeAndWrite.replace("{count}", String(inputForm.entries?.length ?? 0))
    : handoff ? copy.handoff.done : copy.allowOnce;
  const buttons = [
    { choice: "reject" as const, label: inputForm || handoff ? text.common.cancel : copy.deny, keys: "Esc" },
    { choice: "approve" as const, label: approveLabel, keys: question ? "⏎" : /Mac/u.test(navigator.platform) ? "⌘⏎" : "Ctrl ⏎" },
  ].filter(button => retrying ? button.choice === lockedChoice : !(question && button.choice === "approve"));
  return <section className="composerApproval" tabIndex={-1} aria-labelledby={`${id}-title`} onKeyDown={keyDown}>
    <header>
      {!inputForm && <small>{handoff ? copy.handoff.title : copy.title}</small>}
      <strong className="composerApprovalQuestion" id={`${id}-title`}>{summary}</strong>
    </header>
    <div className="composerApprovalBody">
      {/* What the call would do is readable at once; a form's raw call stays folded under its questions. */}
      {inputForm && supported && <ApprovalFields form={inputForm} values={values} onChange={setValues} disabled={disabled || Boolean(lockedChoice)} text={text}
        title={summary} numbered={question} onPick={question ? pick : undefined} />}
      {handoff ? <div className="composerApprovalDetails">{details}<p>{copy.handoff.hint}</p></div>
        : details && <details className="composerApprovalDetails" open={!inputForm}><summary>{copy.viewDetails}</summary>{details}</details>}
    </div>
    {/* Keep the live region mounted so later status changes are announced. */}
    <p className="composerApprovalStatus" role="status">{status}</p>
    {approveBlocked && <p className="composerApprovalStatus" id={`${id}-approve-unavailable`}>{approveBlocked}</p>}
    {error && <p className="compactError" role="alert">{error}</p>}
    <footer>{buttons.map(({ choice, label, keys }) => <button key={choice} type="button" data-choice={choice} disabled={blocked(choice)}
      aria-describedby={choice === "approve" && approveBlocked ? `${id}-approve-unavailable` : undefined} onClick={() => void decide(choice)}>
      <span>{sending && attempted === choice ? copy.submitting : retrying ? copy.retry : label}</span>
      {!retrying && <kbd aria-hidden="true">{keys}</kbd>}
    </button>)}</footer>
  </section>;
}

// The call's parameters as name/value rows, every value complete; a plain list is one item per line, other nested values stay JSON.
export function ApprovalArguments({ value }: { value: Record<string, unknown> }) {
  const rows = Object.entries(value);
  if (!rows.length) return null;
  const list = (item: unknown): item is unknown[] => Array.isArray(item) && item.length > 0 && item.every(part => typeof part === "string" || typeof part === "number");
  return <dl className="composerApprovalArguments">{rows.map(([name, item]) => <div key={name}>
    <dt>{name}</dt>
    {list(item) ? <dd>{item.join("\n")}</dd> : item !== null && typeof item === "object" ? <dd><pre>{JSON.stringify(item, null, 2)}</pre></dd> : <dd>{String(item)}</dd>}
  </div>)}</dl>;
}
