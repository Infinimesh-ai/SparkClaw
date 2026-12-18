import type { ApprovalInputValues } from "./approvalInputForm";
import type { Approval } from "../api/types";
import type { Copy } from "../i18n";
import { stripSystemArgs } from "../lib/format";
import { ApprovalArguments, ComposerApproval, type ApprovalChoice } from "./composerApproval";
import { ApprovalDetails, approvalHeadline, happyPlanState } from "./panels/approvals";

export function pendingSessionApprovals(approvals: Approval[], sessionID: string) {
  return approvals.filter(approval => sessionID && approval.session_id === sessionID && approval.status === "pending");
}

export function SessionComposerApprovals({ approvals, sessionID, text, enabled, onDecide }: {
  approvals: Approval[];
  sessionID: string;
  text: Copy;
  enabled: boolean;
  onDecide: (approval: Approval, choice: ApprovalChoice, inputs?: ApprovalInputValues) => Promise<void>;
}) {
  const rows = pendingSessionApprovals(approvals, sessionID);
  if (!rows.length) return null;
  return <div className="composerApprovals">{rows.map(approval => {
    const plan = happyPlanState(approval);
    const headline = approvalHeadline(approval, text);
    return <ComposerApproval key={`${approval.id}:${JSON.stringify([approval.arguments, approval.external_context, approval.policy_context, approval.input_form_digest, approval.input_form])}`}
      text={text} summary={headline.title || approval.tool} kind={approval.presentation?.kind}
      unavailable={!enabled ? text.approval.composer.offline : undefined}
      approveUnavailable={plan.context && !plan.available ? text.approval.planUnavailable : undefined}
      details={approval.presentation?.kind === "browser_handoff" ? <p>{approval.reason}</p> : <><strong>{approval.tool}</strong><p>{headline.reason}</p>
        {headline.showResources && approval.resources.length > 0 && <ul>{approval.resources.map(resource => <li key={resource}>{resource}</li>)}</ul>}
        {plan.context || !headline.showResources ? <ApprovalDetails approval={approval} text={text} /> : <ApprovalArguments value={stripSystemArgs(approval.arguments)} />}</>}
      inputForm={approval.input_form} inputValues={approval.input_values} lockOnAttempt={Boolean(approval.input_form)}
      onDecide={(choice, inputs) => inputs ? onDecide(approval, choice, inputs) : onDecide(approval, choice)} />;
  })}</div>;
}
