package agent

import "strings"

// These fragments open every runtime-built incomplete-task answer. Run state
// does not read them: builders set workflowExecutionResult.BlockedAnswer. They
// remain the vocabulary of looksIncompleteAnswer, which only screens model
// text (finalizer output, grounded fallback eligibility).
const (
	blockedAnswerTaskIncomplete   = "任务没有完成"
	blockedAnswerCannotComplete   = "无法完成"
	blockedAnswerCouldNotContinue = "I could not continue"
	blockedAnswerWaitingApproval  = "waiting for approval"
	blockedAnswerPendingApproval  = "pending approval"
)

// retiredLegacyRunMessage closes persisted runs that predate the workflow
// runtime; the generic ReAct loop they would resume into no longer exists.
const retiredLegacyRunMessage = blockedAnswerCannotComplete +
	"继续这次旧的运行:它由已下线的通用执行循环创建。请重新发送你的请求,让它通过当前的 workflow 运行时执行。"

// looksIncompleteAnswer screens model-written text for an answer that only
// says the task could not be finished. It never decides run state.
func looksIncompleteAnswer(answer string) bool {
	answer = strings.TrimSpace(answer)
	lower := strings.ToLower(answer)
	return strings.HasPrefix(answer, blockedAnswerCouldNotContinue) ||
		strings.HasPrefix(answer, blockedAnswerTaskIncomplete) ||
		strings.HasPrefix(answer, blockedAnswerCannotComplete) ||
		strings.Contains(lower, blockedAnswerWaitingApproval) ||
		strings.Contains(lower, blockedAnswerPendingApproval)
}
