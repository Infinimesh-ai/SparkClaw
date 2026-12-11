package agent

import "github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"

// The fragments that open every runtime-built incomplete-task answer
// (workflowprofile). Run state does not read them: builders set
// workflowExecutionResult.BlockedAnswer.
const (
	blockedAnswerTaskIncomplete   = workflowprofile.BlockedAnswerTaskIncomplete
	blockedAnswerCannotComplete   = workflowprofile.BlockedAnswerCannotComplete
	blockedAnswerCouldNotContinue = workflowprofile.BlockedAnswerCouldNotContinue
	blockedAnswerWaitingApproval  = workflowprofile.BlockedAnswerWaitingApproval
	blockedAnswerPendingApproval  = workflowprofile.BlockedAnswerPendingApproval
)

// retiredLegacyRunMessage closes persisted runs that predate the workflow
// runtime; the generic ReAct loop they would resume into no longer exists.
const retiredLegacyRunMessage = blockedAnswerCannotComplete +
	"继续这次旧的运行:它由已下线的通用执行循环创建。请重新发送你的请求,让它通过当前的 workflow 运行时执行。"

var looksIncompleteAnswer = workflowprofile.LooksIncompleteAnswer
