// Composition of the agent core with the owner's NAS file drive
// (docs/nas-drive-design.md).
package agent

import (
	"context"
	"log/slog"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/nasdrive"
)

// Route reasons of NAS lookups.
const (
	nasReasonAmbiguous   = "nas_file_ambiguous"
	nasReasonUnavailable = "nas_unavailable"
	nasReasonAuthFailed  = "nas_auth_failed"
	nasReasonTooLarge    = "nas_file_too_large"
)

func init() {
	routingFailureMessages[nasReasonAmbiguous] = ownerFailureMessage{class: failureNeedsInput,
		zh: "NAS 上有多个同名文件，请带上所在文件夹再说一次，例如“合同/年报.pdf”；最外层的那份可以说“根目录的年报.pdf”。",
		en: "Several files on the NAS have that name. Please say it again with its folder, for example \"Contracts/report.pdf\", or \"the root report.pdf\" for the outermost one."}
	routingFailureMessages[nasReasonUnavailable] = ownerFailureMessage{class: failureUnavailable,
		zh: "暂时连不上 NAS，请确认飞牛已开机、WebDAV 已开启后再试。",
		en: "The NAS cannot be reached right now. Check that it is on and WebDAV is enabled, then try again."}
	routingFailureMessages[nasReasonAuthFailed] = ownerFailureMessage{class: failureNeedsInput,
		zh: "NAS 拒绝了 SparkClaw 的账号，请检查飞牛里为 SparkClaw 设置的账号和权限。",
		en: "The NAS rejected SparkClaw's account. Check the account and permissions set up for SparkClaw on the NAS."}
	routingFailureMessages[nasReasonTooLarge] = ownerFailureMessage{class: failureUnsupported,
		zh: "这个文件超过 256 MB，不支持从 NAS 读取。",
		en: "Reading files larger than 256 MB from the NAS is not supported."}
}

// WithNASDrive gives the runtime the owner's NAS file drive.
func (r Runtime) WithNASDrive(drive *nasdrive.Drive) Runtime {
	r.nasDrive = drive
	return r
}

// DocumentDrive is the NAS drive as the document context sees it, or nil.
func (r Runtime) DocumentDrive() workflowprofile.DocumentDrive {
	if r.nasDrive == nil {
		return nil
	}
	return nasDocumentDrive{drive: r.nasDrive}
}

type nasDocumentDrive struct {
	drive *nasdrive.Drive
}

func (d nasDocumentDrive) FindDocument(ctx context.Context, workspaceRoot, token string) (string, string, error) {
	entry, err := d.drive.Find(ctx, token)
	if err == nil {
		var localRel string
		localRel, err = d.drive.Fetch(ctx, workspaceRoot, entry)
		if err == nil {
			return localRel, "", nil
		}
	}
	code := nasdrive.ErrorCode(err)
	if code == nasdrive.CodeNotFound {
		return "", "", nil
	}
	slog.Warn("nas document lookup failed", "code", code, "error", err)
	return "", nasRouteReason(code), nil
}

func nasRouteReason(code string) string {
	switch code {
	case nasdrive.CodeAmbiguous:
		return nasReasonAmbiguous
	case nasdrive.CodeAuthFailed:
		return nasReasonAuthFailed
	case nasdrive.CodeTooLarge:
		return nasReasonTooLarge
	default:
		return nasReasonUnavailable
	}
}

// refreshNASDocument brings the local copy of a NAS document up to date
// before a workflow uses it. Failures keep the local copy, the version
// already used in the conversation.
func (r Runtime) refreshNASDocument(ctx context.Context, workspaceRoot, ref string) {
	if r.nasDrive == nil || !nasdrive.IsMirrorPath(ref) {
		return
	}
	if err := r.nasDrive.Refresh(ctx, workspaceRoot, ref); err != nil {
		slog.Warn("nas document refresh failed", "error", err)
	}
}

// nasOutputNotice saves workflow outputs that sit in the NAS mirror back to
// the NAS as new files and returns one reply line per output. Saving is
// idempotent, so rebuilding the reply neither uploads again nor changes a
// line that reported success.
func (r Runtime) nasOutputNotice(ctx context.Context, sessionID string, parts []app.MessagePart, chinese bool) string {
	if !r.nasDrive.WriteBack() {
		return ""
	}
	var lines []string
	for _, part := range parts {
		if part.Resource == nil || part.Resource.Kind != "workspace_file" || !nasdrive.IsMirrorPath(part.Resource.Ref) {
			continue
		}
		workspaceRoot, err := r.workspaceRootForSession(ctx, sessionID)
		if err == nil {
			var remote string
			if remote, err = r.nasDrive.SaveBack(ctx, workspaceRoot, part.Resource.Ref); err == nil {
				if chinese {
					lines = append(lines, "已保存到 NAS："+remote)
				} else {
					lines = append(lines, "Saved to the NAS: "+remote)
				}
				continue
			}
		}
		slog.Warn("nas write-back failed", "code", nasdrive.ErrorCode(err), "error", err)
		lines = append(lines, nasSaveFailureLine(nasdrive.ErrorCode(err), chinese))
	}
	return strings.Join(lines, "\n")
}

func nasSaveFailureLine(code string, chinese bool) string {
	switch {
	case code == nasdrive.CodeAuthFailed && chinese:
		return "修改结果没能保存到 NAS：飞牛拒绝了写入，请给 SparkClaw 的账号开启这个文件夹的写权限。可以先用附件里的文件。"
	case code == nasdrive.CodeAuthFailed:
		return "The result could not be saved to the NAS: it refused the write. Give SparkClaw's account write access to this folder. The attached file has the result."
	case code == nasdrive.CodeUnavailable && chinese:
		return "修改结果没能保存到 NAS：暂时连不上 NAS。可以先用附件里的文件。"
	case code == nasdrive.CodeUnavailable:
		return "The result could not be saved to the NAS because it cannot be reached right now. The attached file has the result."
	case chinese:
		return "修改结果没能保存到 NAS。可以先用附件里的文件。"
	default:
		return "The result could not be saved to the NAS. The attached file has the result."
	}
}
