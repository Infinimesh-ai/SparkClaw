import type { ApprovalInputValues } from "../components/approvalInputForm";
import { ApprovalArguments, ComposerApproval } from "../components/composerApproval";
import type { ApprovalChoice, ApprovalDecisionResult } from "../components/composerApproval";
import type { LocalApproval, LocalTask } from "./clientStore";
import type { Copy } from "../i18n";
import { stripSystemArgs } from "../lib/format";

export function pendingLocalApprovals(tasks: LocalTask[]) {
  return tasks.filter(task => !task.termination_reason).flatMap(task => (task.approvals ?? [])
    .filter(approval => ["pending", "decision_pending", "decision_unknown"].includes(approval.state))
    .map(approval => ({ task, approval })));
}

export function LocalComposerApprovals({ tasks, text, enabled, onDecide }: {
  tasks: LocalTask[];
  text: Copy;
  enabled: boolean;
  onDecide: (task: LocalTask, approval: LocalApproval, decision: ApprovalChoice, inputs?: ApprovalInputValues) => Promise<ApprovalDecisionResult>;
}) {
  const copy = text.approval.composer;
  const rows = pendingLocalApprovals(tasks);
  if (!rows.length) return null;
  return <div className="composerApprovals">{rows.map(({ task, approval }) => {
    const unavailable = approval.state === "decision_unknown" ? copy.uncertain
      : !enabled ? copy.offline
      : !approval.actionable ? copy.unverified
      : undefined;
    return <ComposerApproval key={`${task.request_id}:${approval.approval_id}:${approval.digest}`} text={text} lockOnAttempt
      summary={approval.summary || approval.tool} expiresAt={approval.expires_at} decision={approval.decision} unavailable={unavailable}
      kind={approval.presentation_kind}
      details={approval.presentation_kind === "browser_handoff" && typeof approval.arguments.reason === "string"
        ? <p>{approval.arguments.reason}</p>
        : <><strong>{approval.tool}</strong><ApprovalArguments value={stripSystemArgs(approval.arguments)} /></>}
      inputForm={approval.input_form} inputValues={approval.input_values}
      onDecide={(decision, inputs) => inputs ? onDecide(task, approval, decision, inputs) : onDecide(task, approval, decision)} />;
  })}</div>;
}
