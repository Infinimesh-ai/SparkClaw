package documents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/documents/pptxvisual"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/config"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/document"
)

const (
	PPTXSealedCandidateArgument = "_sparkclaw_pptx_sealed_candidate"

	pptxSealedCandidateBindingSchema  = "sparkclaw.pptx_sealed_candidate_binding.v1"
	pptxSealedCandidateManifestSchema = "sparkclaw.pptx_sealed_candidate_manifest.v1"
	pptxSealedCandidateTTL            = 24 * time.Hour
	pptxVisualQAPolicyVersion         = "sparkclaw.pptx_visual_qa_policy.v1"

	// pptxSealedCandidateNamespace is the artifact-store key prefix that holds
	// every sealed candidate and manifest; the expiry sweep scans exactly it.
	pptxSealedCandidateNamespace = "pptx/sealed"
	// defaultPPTXSealedSweepLimit bounds one expiry sweep so the hourly
	// retention coordinator never lists or deletes an unbounded key set.
	defaultPPTXSealedSweepLimit = 200
)

type PPTXSealedCandidateBinding struct {
	SchemaVersion   string    `json:"schema_version"`
	ManifestKey     string    `json:"manifest_key"`
	ManifestSHA256  string    `json:"manifest_sha256"`
	CandidateSHA256 string    `json:"candidate_sha256"`
	ExpiresAt       time.Time `json:"expires_at"`
}

type pptxSealedCandidateManifest struct {
	SchemaVersion      string                       `json:"schema_version"`
	Tool               string                       `json:"tool"`
	Operation          string                       `json:"operation"`
	SessionID          string                       `json:"session_id"`
	RunID              string                       `json:"run_id"`
	OwnerID            string                       `json:"owner_id"`
	SourcePath         string                       `json:"source_path"`
	SourceSHA256       string                       `json:"source_sha256"`
	OutputPath         string                       `json:"output_path"`
	ArgumentSHA256     string                       `json:"argument_sha256"`
	CandidateKey       string                       `json:"candidate_key"`
	CandidateSHA256    string                       `json:"candidate_sha256"`
	CandidateBytes     int                          `json:"candidate_bytes"`
	MutationOutput     map[string]any               `json:"mutation_output"`
	VisualReport       pptxvisual.PPTXVisualReport  `json:"visual_report"`
	VisualReportSHA256 string                       `json:"visual_report_sha256"`
	Attempts           []pptxSealedCandidateAttempt `json:"attempts"`
	RolloutPhase       string                       `json:"rollout_phase"`
	PolicyVersion      string                       `json:"policy_version"`
	PolicyConfigSHA256 string                       `json:"policy_config_sha256"`
	GotenbergVersion   string                       `json:"gotenberg_version"`
	LibreOfficeVersion string                       `json:"libreoffice_version"`
	PDFiumVersion      string                       `json:"pdfium_version"`
	CreatedAt          time.Time                    `json:"created_at"`
	ExpiresAt          time.Time                    `json:"expires_at"`
}

func (h hub) IsPPTXMutationTool(name string, args map[string]any) bool {
	_, ok := pptxMutationOperationForArguments(name, args)
	return ok
}

func (h hub) HasPPTXSealedCandidateArguments(args map[string]any) bool {
	_, ok := args[PPTXSealedCandidateArgument]
	return ok
}

func PPTXPublicArguments(args map[string]any) map[string]any {
	out := make(map[string]any, len(args))
	for key, value := range args {
		if key == PPTXSealedCandidateArgument {
			continue
		}
		out[key] = value
	}
	return out
}

func AttachPPTXSealedCandidate(args map[string]any, binding PPTXSealedCandidateBinding) map[string]any {
	out := PPTXPublicArguments(args)
	out[PPTXSealedCandidateArgument] = binding
	return out
}

func PPTXSealedCandidateFromArguments(args map[string]any) (PPTXSealedCandidateBinding, bool, error) {
	value, ok := args[PPTXSealedCandidateArgument]
	if !ok {
		return PPTXSealedCandidateBinding{}, false, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return PPTXSealedCandidateBinding{}, true, errors.New("PPTX sealed candidate binding is not serializable")
	}
	var binding PPTXSealedCandidateBinding
	if err := pptxvisual.DecodePPTXVisualStrictJSON(raw, &binding); err != nil {
		return PPTXSealedCandidateBinding{}, true, fmt.Errorf("decode PPTX sealed candidate binding: %w", err)
	}
	if binding.SchemaVersion != pptxSealedCandidateBindingSchema || strings.TrimSpace(binding.ManifestKey) == "" ||
		!pptxvisual.ValidPPTXSHA256(binding.ManifestSHA256) || !pptxvisual.ValidPPTXSHA256(binding.CandidateSHA256) || binding.ExpiresAt.IsZero() {
		return PPTXSealedCandidateBinding{}, true, errors.New("PPTX sealed candidate binding is invalid")
	}
	return binding, true, nil
}

func ValidatePPTXSealedApprovalArguments(callArgs, approvalArgs map[string]any) error {
	callBinding, callSealed, err := PPTXSealedCandidateFromArguments(callArgs)
	if err != nil {
		return err
	}
	approvalBinding, approvalSealed, err := PPTXSealedCandidateFromArguments(approvalArgs)
	if err != nil {
		return err
	}
	if !callSealed || !approvalSealed || callBinding != approvalBinding {
		return errors.New("approved PPTX sealed candidate does not match its tool call")
	}
	callDigest, err := pptxMutationArgumentSHA256(callArgs)
	if err != nil {
		return err
	}
	approvalDigest, err := pptxMutationArgumentSHA256(approvalArgs)
	if err != nil {
		return err
	}
	if callDigest != approvalDigest {
		return errors.New("approved PPTX arguments do not match the sealed tool call")
	}
	return nil
}

func (h hub) PreparePPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) (PPTXSealedCandidateBinding, error) {
	operation, ok := pptxMutationOperationForArguments(name, args)
	if !ok {
		return PPTXSealedCandidateBinding{}, errors.New("tool is not a governed PPTX mutation")
	}
	publicArgs := PPTXPublicArguments(args)
	if err := h.Validate(name, publicArgs); err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	scoped, err := h.forSession(ctx, sessionID)
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	if scoped.ArtifactStore() == nil {
		return PPTXSealedCandidateBinding{}, errors.New("PPTX sealed candidate artifact store is unavailable")
	}
	root := scoped.Config().Workspaces.DefaultRoot
	if err := os.MkdirAll(root, 0o755); err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	tempDir, err := os.MkdirTemp(root, ".sparkclaw-pptx-preflight-")
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	defer os.RemoveAll(tempDir)

	preflightArgs := PPTXPublicArguments(publicArgs)
	preflightArgs["output_path"] = filepath.Join(tempDir, "candidate.pptx")
	preflightCtx, cancel := context.WithTimeout(ctx, pptxCandidatePreparationTimeout(scoped.Config().Adapters.PPTXVisualQA))
	defer cancel()
	mutationResult, err := scoped.executeDocumentOperation(preflightCtx, name, operation, preflightArgs)
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	mutationOutput, ok := mutationResult.Output.(map[string]any)
	if !ok {
		return PPTXSealedCandidateBinding{}, errors.New("PPTX preflight mutation returned an invalid result")
	}
	candidatePath := preflightArgs["output_path"].(string)
	selectedSlides, changedShapeIndexes, changedAllSlides, selectionErr := pptxVisualQASelection(operation, preflightArgs, mutationOutput)
	if selectionErr != nil {
		code := app.ToolErrorPPTXRenderPageMismatch
		scoped.auditPPTXVisualQAFailure(preflightCtx, sessionID, runID, operation, nil, pptxvisual.PPTXVisualQAIntegrityError, code, "Recorded PPTX final-render visual QA selection failure")
		return PPTXSealedCandidateBinding{}, &app.CodedToolError{Code: code, Err: fmt.Errorf("derive PPTX final-render page selection: %w", selectionErr)}
	}
	visualPreparation, err := scoped.preparePPTXVisualCandidate(
		preflightCtx, candidatePath, operation, tempDir, sessionID, runID,
		selectedSlides, changedShapeIndexes, changedAllSlides,
	)
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	candidatePath = visualPreparation.CandidatePath
	visualReport := visualPreparation.Report

	candidate, err := os.ReadFile(candidatePath)
	if err != nil {
		return PPTXSealedCandidateBinding{}, fmt.Errorf("read PPTX preflight candidate: %w", err)
	}
	if int64(len(candidate)) > scoped.Config().Adapters.PPTXVisualQA.MaxInputBytes {
		return PPTXSealedCandidateBinding{}, errors.New("PPTX preflight candidate exceeds the configured byte limit")
	}
	visualRaw, err := json.Marshal(visualReport)
	if err != nil {
		return PPTXSealedCandidateBinding{}, fmt.Errorf("encode PPTX visual report: %w", err)
	}
	candidateSHA := pptxvisual.PPTXBytesSHA256(candidate)
	acceptedAttempt := false
	for index := range visualPreparation.Attempts {
		attempt := &visualPreparation.Attempts[index]
		if attempt.CandidateSHA256 == candidateSHA && attempt.VisualReportSHA256 == pptxvisual.PPTXBytesSHA256(visualRaw) {
			attempt.Accepted = true
			acceptedAttempt = true
		}
	}
	if !acceptedAttempt {
		return PPTXSealedCandidateBinding{}, errors.New("PPTX visual preparation did not bind the accepted candidate attempt")
	}
	argumentSHA, err := pptxMutationArgumentSHA256(publicArgs)
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	ownerID := app.DefaultOwnerID
	if scoped.Repository() != nil && strings.TrimSpace(sessionID) != "" {
		if session, found, sessionErr := scoped.Repository().GetSession(preflightCtx, sessionID); sessionErr != nil {
			return PPTXSealedCandidateBinding{}, fmt.Errorf("load PPTX candidate owner: %w", sessionErr)
		} else if found && strings.TrimSpace(session.OwnerID) != "" {
			ownerID = strings.TrimSpace(session.OwnerID)
		}
	}
	createdAt := time.Now().UTC().Truncate(time.Microsecond)
	expiresAt := createdAt.Add(pptxSealedCandidateTTL)
	policyConfigSHA, err := pptxvisual.PPTXVisualPolicyConfigSHA256(scoped.Config().Adapters.PPTXVisualQA)
	if err != nil {
		return PPTXSealedCandidateBinding{}, fmt.Errorf("encode PPTX visual policy configuration: %w", err)
	}
	scopeKey := pptxvisual.PPTXBytesSHA256([]byte(ownerID + "\x00" + sessionID + "\x00" + runID))[:24]
	candidateKey := pptxSealedCandidateKey(scopeKey, candidateSHA)
	sealedOutput, err := clonePPTXMap(mutationOutput)
	if err != nil {
		return PPTXSealedCandidateBinding{}, err
	}
	sealedOutput["output_path"] = strings.TrimSpace(stringArg(publicArgs, "output_path", ""))
	if _, ok := sealedOutput["outputs"]; ok {
		sealedOutput["outputs"] = []string{strings.TrimSpace(stringArg(publicArgs, "output_path", ""))}
	}
	manifest := pptxSealedCandidateManifest{
		SchemaVersion: pptxSealedCandidateManifestSchema, Tool: name, Operation: operation,
		SessionID: sessionID, RunID: runID, OwnerID: ownerID,
		SourcePath: strings.TrimSpace(stringArg(publicArgs, "path", "")), SourceSHA256: strings.TrimSpace(stringArg(publicArgs, app.DocumentSourceSHA256Argument, "")),
		OutputPath: strings.TrimSpace(stringArg(publicArgs, "output_path", "")), ArgumentSHA256: argumentSHA,
		CandidateKey: candidateKey, CandidateSHA256: candidateSHA, CandidateBytes: len(candidate), MutationOutput: sealedOutput,
		VisualReport: visualReport, VisualReportSHA256: pptxvisual.PPTXBytesSHA256(visualRaw), Attempts: visualPreparation.Attempts,
		RolloutPhase: strings.ToLower(strings.TrimSpace(scoped.Config().Adapters.PPTXVisualQA.Phase)), PolicyVersion: pptxVisualQAPolicyVersion, PolicyConfigSHA256: policyConfigSHA,
		GotenbergVersion: scoped.Config().Adapters.PPTXVisualQA.GotenbergVersion, LibreOfficeVersion: scoped.Config().Adapters.PPTXVisualQA.LibreOfficeVersion, PDFiumVersion: scoped.Config().Adapters.PPTXVisualQA.PDFiumVersion,
		CreatedAt: createdAt, ExpiresAt: expiresAt,
	}
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		return PPTXSealedCandidateBinding{}, fmt.Errorf("encode PPTX sealed candidate manifest: %w", err)
	}
	manifestSHA := pptxvisual.PPTXBytesSHA256(manifestRaw)
	manifestKey := path.Join(pptxSealedCandidateNamespace, scopeKey, manifestSHA+".json")
	if _, err := scoped.ArtifactStore().Put(preflightCtx, candidateKey, "application/vnd.openxmlformats-officedocument.presentationml.presentation", candidate); err != nil {
		return PPTXSealedCandidateBinding{}, fmt.Errorf("seal PPTX candidate: %w", err)
	}
	if _, err := scoped.ArtifactStore().Put(preflightCtx, manifestKey, "application/json", manifestRaw); err != nil {
		_ = scoped.ArtifactStore().Delete(context.WithoutCancel(preflightCtx), candidateKey)
		return PPTXSealedCandidateBinding{}, fmt.Errorf("seal PPTX candidate manifest: %w", err)
	}
	binding := PPTXSealedCandidateBinding{
		SchemaVersion: pptxSealedCandidateBindingSchema, ManifestKey: manifestKey,
		ManifestSHA256: manifestSHA, CandidateSHA256: candidateSHA, ExpiresAt: expiresAt,
	}
	scoped.RecordAudit(preflightCtx, app.AuditEvent{
		ID: app.NewID("audit"), Time: time.Now().UTC(), SessionID: sessionID, RunID: runID, Actor: "toolhub",
		Type: "document.pptx.candidate_sealed", Summary: "Sealed the exact PPTX candidate prepared for approval",
		Fields: map[string]any{
			"tool": name, "operation": operation, "candidate_sha256": candidateSHA,
			"manifest_sha256": manifestSHA, "argument_sha256": argumentSHA, "expires_at": expiresAt,
		},
	})
	return binding, nil
}

func pptxCandidatePreparationTimeout(cfg config.PPTXVisualQAAdapterConfig) time.Duration {
	base := time.Duration(pptxEditTimeoutMS) * time.Millisecond
	if strings.EqualFold(strings.TrimSpace(cfg.Phase), "disabled") {
		return base
	}
	perRender := time.Duration(cfg.TimeoutSeconds) * time.Second
	if perRender <= 0 {
		perRender = 120 * time.Second
	}
	required := time.Duration(cfg.MaxRepairAttempts+1)*perRender + time.Duration(cfg.MaxRepairAttempts)*60*time.Second + 30*time.Second
	if required < base {
		return base
	}
	if required > 10*time.Minute {
		return 10 * time.Minute
	}
	return required
}

func (h hub) PublishSealedPPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) (Result, error) {
	operation, ok := pptxMutationOperationForArguments(name, args)
	if !ok {
		return Result{}, errors.New("tool is not a governed PPTX mutation")
	}
	binding, sealed, err := PPTXSealedCandidateFromArguments(args)
	if err != nil || !sealed {
		if err == nil {
			err = errors.New("approved PPTX mutation has no sealed candidate")
		}
		return Result{}, err
	}
	publicArgs := PPTXPublicArguments(args)
	if err := h.Validate(name, publicArgs); err != nil {
		return Result{}, err
	}
	scoped, err := h.forSession(ctx, sessionID)
	if err != nil {
		return Result{}, err
	}
	if scoped.ArtifactStore() == nil {
		return Result{}, errors.New("PPTX sealed candidate artifact store is unavailable")
	}
	manifestRaw, err := scoped.ArtifactStore().Get(ctx, binding.ManifestKey)
	if err != nil {
		return Result{}, fmt.Errorf("read PPTX sealed candidate manifest: %w", err)
	}
	if pptxvisual.PPTXBytesSHA256(manifestRaw) != binding.ManifestSHA256 {
		return Result{}, errors.New("PPTX sealed candidate manifest digest mismatch")
	}
	var manifest pptxSealedCandidateManifest
	if err := pptxvisual.DecodePPTXVisualStrictJSON(manifestRaw, &manifest); err != nil {
		return Result{}, fmt.Errorf("decode PPTX sealed candidate manifest: %w", err)
	}
	if err := scoped.validatePPTXSealedManifest(ctx, manifest, binding, name, operation, publicArgs, sessionID, runID); err != nil {
		return Result{}, err
	}
	candidate, err := scoped.ArtifactStore().Get(ctx, manifest.CandidateKey)
	if err != nil {
		return Result{}, fmt.Errorf("read PPTX sealed candidate: %w", err)
	}
	if len(candidate) != manifest.CandidateBytes || pptxvisual.PPTXBytesSHA256(candidate) != manifest.CandidateSHA256 || manifest.CandidateSHA256 != binding.CandidateSHA256 {
		return Result{}, errors.New("PPTX sealed candidate bytes do not match the approved manifest")
	}
	outputPath, err := scoped.ResolveOutputPath(stringArg(publicArgs, "output_path", ""))
	if err != nil {
		return Result{}, err
	}
	if err := publishPPTXBytesAtomically(ctx, outputPath, candidate, manifest.CandidateSHA256); err != nil {
		return Result{}, err
	}
	output, err := clonePPTXMap(manifest.MutationOutput)
	if err != nil {
		return Result{}, err
	}
	output["output_path"] = outputPath
	output["bytes"] = len(candidate)
	if _, ok := output["outputs"]; ok {
		output["outputs"] = []string{outputPath}
	}
	scoped.RecordAudit(ctx, app.AuditEvent{
		ID: app.NewID("audit"), Time: time.Now().UTC(), SessionID: sessionID, RunID: runID, Actor: "toolhub",
		Type: "document.pptx.candidate_published", Summary: "Published the exact approved sealed PPTX candidate",
		Fields: map[string]any{
			"tool": name, "operation": operation, "candidate_sha256": manifest.CandidateSHA256,
			"manifest_sha256": binding.ManifestSHA256, "output_path": stringArg(publicArgs, "output_path", ""),
		},
	})
	return Result{Output: output}, nil
}

func pptxSealedCandidateKey(scopeKey, candidateSHA string) string {
	return path.Join(pptxSealedCandidateNamespace, scopeKey, candidateSHA+".pptx")
}

// DiscardSealedPPTXCandidate removes the sealed candidate bytes and manifest
// behind an approval whose publication has already been recorded. It is
// best-effort: the caller must only invoke it after the tool-call outcome is
// persisted, because nothing can re-publish once the manifest is gone, and a
// failed delete is logged rather than surfaced since the expiry sweep will
// collect the leftovers.
func (h hub) DiscardSealedPPTXCandidate(ctx context.Context, name string, args map[string]any, sessionID, runID string) error {
	binding, sealed, err := PPTXSealedCandidateFromArguments(args)
	if err != nil || !sealed {
		if err == nil {
			err = errors.New("PPTX mutation has no sealed candidate to discard")
		}
		return err
	}
	if h.Host == nil || h.ArtifactStore() == nil {
		return errors.New("PPTX sealed candidate artifact store is unavailable")
	}
	ctx = context.WithoutCancel(ctx)
	manifestKey := binding.ManifestKey
	candidateKey := pptxSealedCandidateKey(path.Base(path.Dir(manifestKey)), binding.CandidateSHA256)
	var deleteErr error
	for _, key := range []string{candidateKey, manifestKey} {
		if err := h.ArtifactStore().Delete(ctx, key); err != nil {
			slog.Warn("PPTX sealed candidate cleanup failed; expiry sweep will retry", "key", key, "error", err)
			deleteErr = errors.Join(deleteErr, fmt.Errorf("discard %s: %w", key, err))
		}
	}
	if deleteErr != nil {
		return deleteErr
	}
	h.RecordAudit(ctx, app.AuditEvent{
		ID: app.NewID("audit"), Time: time.Now().UTC(), SessionID: sessionID, RunID: runID, Actor: "toolhub",
		Type: "document.pptx.candidate_discarded", Summary: "Discarded the sealed PPTX candidate after its publication was recorded",
		Fields: map[string]any{
			"tool": name, "reason": "published", "candidate_sha256": binding.CandidateSHA256,
			"manifest_sha256": binding.ManifestSHA256, "candidate_key": candidateKey, "manifest_key": manifestKey,
		},
	})
	return nil
}

// PPTXSealedSweepResult reports one bounded expiry sweep. NextCursor is the
// last key examined when the page was full and more keys may follow; it is
// empty once the namespace has been scanned to its end.
type PPTXSealedSweepResult struct {
	Scanned    int
	Deleted    int
	NextCursor string
}

// SweepExpiredPPTXSealedCandidates deletes sealed candidates and manifests
// older than the candidate TTL. Age is the object's stored modification time,
// which is never earlier than the manifest's created_at, so anything the
// sweep removes was already unpublishable. It examines at most limit keys
// after startAfter so a large backlog drains across successive sweeps
// instead of pinning one; it is the only cleanup path for rejected,
// abandoned and never-approved candidates.
func (h hub) SweepExpiredPPTXSealedCandidates(ctx context.Context, startAfter string, limit int) (PPTXSealedSweepResult, error) {
	if h.Host == nil || h.ArtifactStore() == nil {
		return PPTXSealedSweepResult{}, errors.New("PPTX sealed candidate artifact store is unavailable")
	}
	if limit <= 0 {
		limit = defaultPPTXSealedSweepLimit
	}
	objects, err := h.ArtifactStore().List(ctx, pptxSealedCandidateNamespace+"/", startAfter, limit)
	if err != nil {
		return PPTXSealedSweepResult{}, fmt.Errorf("list sealed PPTX candidates: %w", err)
	}
	result := PPTXSealedSweepResult{Scanned: len(objects)}
	if len(objects) >= limit {
		result.NextCursor = objects[len(objects)-1].Key
	}
	now := time.Now().UTC()
	deleted := make([]string, 0, len(objects))
	var sweepErr error
	for _, object := range objects {
		if object.ModifiedAt.IsZero() || now.Sub(object.ModifiedAt) <= pptxSealedCandidateTTL {
			continue
		}
		if err := h.ArtifactStore().Delete(ctx, object.Key); err != nil {
			sweepErr = errors.Join(sweepErr, fmt.Errorf("delete expired sealed PPTX object %s: %w", object.Key, err))
			continue
		}
		deleted = append(deleted, object.Key)
	}
	result.Deleted = len(deleted)
	if len(deleted) > 0 {
		h.RecordAudit(ctx, app.AuditEvent{
			ID: app.NewID("audit"), Time: now, Actor: "toolhub",
			Type: "document.pptx.candidate_expired", Summary: "Swept sealed PPTX candidates past their approval TTL",
			Fields: map[string]any{
				"ttl": pptxSealedCandidateTTL.String(), "scanned": len(objects), "deleted": len(deleted), "deleted_keys": deleted,
			},
		})
	}
	return result, sweepErr
}

func (h hub) validatePPTXSealedManifest(ctx context.Context, manifest pptxSealedCandidateManifest, binding PPTXSealedCandidateBinding, name, operation string, args map[string]any, sessionID, runID string) error {
	if manifest.SchemaVersion != pptxSealedCandidateManifestSchema || manifest.Tool != name || manifest.Operation != operation ||
		manifest.SessionID != sessionID || manifest.RunID != runID || manifest.CandidateSHA256 != binding.CandidateSHA256 ||
		manifest.ExpiresAt.IsZero() || !manifest.ExpiresAt.Equal(binding.ExpiresAt) || manifest.CreatedAt.IsZero() ||
		manifest.PolicyVersion != pptxVisualQAPolicyVersion || !pptxvisual.ValidPPTXSHA256(manifest.CandidateSHA256) ||
		!pptxvisual.ValidPPTXSHA256(manifest.PolicyConfigSHA256) || !pptxvisual.ValidPPTXSHA256(manifest.ArgumentSHA256) || !pptxvisual.ValidPPTXSHA256(manifest.VisualReportSHA256) || manifest.CandidateBytes <= 0 ||
		manifest.VisualReport.SchemaVersion != pptxvisual.PPTXVisualReportSchema || len(manifest.Attempts) == 0 {
		return errors.New("PPTX sealed candidate manifest is invalid or belongs to a different operation")
	}
	visualReportRaw, err := json.Marshal(manifest.VisualReport)
	if err != nil || pptxvisual.PPTXBytesSHA256(visualReportRaw) != manifest.VisualReportSHA256 {
		return errors.New("PPTX sealed candidate visual report digest is invalid")
	}
	acceptedAttempts := 0
	previousCandidateSHA := ""
	for index, attempt := range manifest.Attempts {
		if attempt.Attempt != index || !pptxvisual.ValidPPTXSHA256(attempt.CandidateSHA256) || !pptxvisual.ValidPPTXSHA256(attempt.VisualReportSHA256) ||
			(index > 0 && attempt.InputCandidateSHA256 != previousCandidateSHA) || (index == 0 && attempt.InputCandidateSHA256 != "") {
			return errors.New("PPTX sealed candidate attempt chain is invalid")
		}
		for _, planSHA := range attempt.RepairPlanSHA256 {
			if !pptxvisual.ValidPPTXSHA256(planSHA) {
				return errors.New("PPTX sealed candidate repair plan digest is invalid")
			}
		}
		if attempt.Accepted {
			acceptedAttempts++
			if attempt.CandidateSHA256 != manifest.CandidateSHA256 || attempt.VisualReportSHA256 != manifest.VisualReportSHA256 {
				return errors.New("PPTX sealed candidate accepted attempt does not match the final candidate")
			}
		}
		previousCandidateSHA = attempt.CandidateSHA256
	}
	if acceptedAttempts != 1 {
		return errors.New("PPTX sealed candidate manifest must contain exactly one accepted attempt")
	}
	if time.Now().UTC().After(manifest.ExpiresAt) {
		return errors.New("PPTX sealed candidate approval expired; prepare a new candidate")
	}
	currentPolicySHA, err := pptxvisual.PPTXVisualPolicyConfigSHA256(h.Config().Adapters.PPTXVisualQA)
	if err != nil {
		return err
	}
	if currentPolicySHA != manifest.PolicyConfigSHA256 {
		return &app.CodedToolError{Code: app.ToolErrorPPTXRenderSourceStale, Err: errors.New("approved PPTX mutation is stale because the visual policy changed")}
	}
	argumentSHA, err := pptxMutationArgumentSHA256(args)
	if err != nil {
		return err
	}
	if argumentSHA != manifest.ArgumentSHA256 || manifest.SourcePath != strings.TrimSpace(stringArg(args, "path", "")) ||
		manifest.SourceSHA256 != strings.TrimSpace(stringArg(args, app.DocumentSourceSHA256Argument, "")) ||
		manifest.OutputPath != strings.TrimSpace(stringArg(args, "output_path", "")) {
		return errors.New("PPTX sealed candidate arguments do not match the approved manifest")
	}
	ownerID := app.DefaultOwnerID
	if h.Repository() != nil && strings.TrimSpace(sessionID) != "" {
		session, found, err := h.Repository().GetSession(ctx, sessionID)
		if err != nil {
			return fmt.Errorf("load approved PPTX owner: %w", err)
		}
		if found && strings.TrimSpace(session.OwnerID) != "" {
			ownerID = strings.TrimSpace(session.OwnerID)
		}
	}
	if manifest.OwnerID != ownerID {
		return errors.New("PPTX sealed candidate belongs to a different owner")
	}
	inputPath, err := h.ResolveReadPath(ctx, stringArg(args, "path", ""))
	if err != nil {
		return err
	}
	metadata, err := document.InspectFile(ctx, h.Config().Workspaces.DefaultRoot, inputPath)
	if err != nil {
		return fmt.Errorf("revalidate approved PPTX source: %w", err)
	}
	if !strings.EqualFold(metadata.SHA256, manifest.SourceSHA256) {
		return &app.CodedToolError{Code: app.ToolErrorPPTXRenderSourceStale, Err: errors.New("approved PPTX mutation is stale because its source changed")}
	}
	return nil
}

func (h hub) PPTXSealedCandidateWarningSummary(ctx context.Context, args map[string]any) (string, error) {
	binding, sealed, err := PPTXSealedCandidateFromArguments(args)
	if err != nil || !sealed {
		return "", err
	}
	if h.Host == nil || h.ArtifactStore() == nil {
		return "", errors.New("PPTX sealed candidate artifact store is unavailable")
	}
	raw, err := h.ArtifactStore().Get(ctx, binding.ManifestKey)
	if err != nil {
		return "", err
	}
	if pptxvisual.PPTXBytesSHA256(raw) != binding.ManifestSHA256 {
		return "", errors.New("PPTX sealed candidate manifest digest mismatch")
	}
	var manifest pptxSealedCandidateManifest
	if err := pptxvisual.DecodePPTXVisualStrictJSON(raw, &manifest); err != nil {
		return "", err
	}
	reportRaw, err := json.Marshal(manifest.VisualReport)
	if err != nil || pptxvisual.PPTXBytesSHA256(reportRaw) != manifest.VisualReportSHA256 {
		return "", errors.New("PPTX sealed candidate visual report digest mismatch")
	}
	return pptxvisual.PPTXVisualWarningSummary(manifest.VisualReport, h.Config().Adapters.PPTXVisualQA), nil
}

func (h hub) auditPPTXVisualQAFailure(ctx context.Context, sessionID, runID, operation string, slides []int, kind pptxvisual.PPTXVisualQAErrorKind, code app.ToolErrorCode, summary string) {
	h.RecordAudit(ctx, app.AuditEvent{
		ID: app.NewID("audit"), Time: time.Now().UTC(), SessionID: sessionID, RunID: runID, Actor: "toolhub",
		Type: "document.pptx.visual_qa", Summary: summary,
		Fields: map[string]any{
			"phase": h.Config().Adapters.PPTXVisualQA.Phase, "status": "failed", "error_kind": string(kind),
			"error_code": string(code), "operation": operation, "slide_indexes": append([]int(nil), slides...),
		},
	})
}

func pptxMutationOperation(name string) (string, bool) {
	registry := toolhubDocumentProviderRegistry()
	for _, operation := range canonicalDocumentOperationOrder(app.DocumentFormatPPTX) {
		provider, ok := registry.operation(app.DocumentFormatPPTX, operation)
		if ok && provider.acceptsTool(strings.TrimSpace(name)) {
			return operation, true
		}
	}
	return "", false
}

func pptxMutationOperationForArguments(name string, args map[string]any) (string, bool) {
	operation, ok := pptxMutationOperation(name)
	if !ok {
		return "", false
	}
	provider, ok := toolhubDocumentProviderRegistry().operation(app.DocumentFormatPPTX, operation)
	if !ok {
		return "", false
	}
	if strings.TrimSpace(name) == provider.ToolName {
		return operation, true
	}
	path := stringArg(PPTXPublicArguments(args), "path", "")
	if document.InferFormatFromMetadata(path, "") != app.DocumentFormatPPTX {
		return "", false
	}
	return operation, true
}

func pptxMutationArgumentSHA256(args map[string]any) (string, error) {
	canonical := make(map[string]any, len(args))
	for key, value := range args {
		if key == PPTXSealedCandidateArgument || key == "_verifier" {
			continue
		}
		canonical[key] = value
	}
	raw, err := json.Marshal(canonical)
	if err != nil {
		return "", fmt.Errorf("encode PPTX mutation arguments: %w", err)
	}
	return pptxvisual.PPTXBytesSHA256(raw), nil
}

func clonePPTXMap(input map[string]any) (map[string]any, error) {
	raw, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("encode PPTX mutation output: %w", err)
	}
	out := map[string]any{}
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("decode PPTX mutation output: %w", err)
	}
	return out, nil
}

func publishPPTXBytesAtomically(ctx context.Context, outputPath string, raw []byte, expectedSHA string) error {
	if err := verifyExistingPPTXPublication(ctx, outputPath, expectedSHA); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0o755); err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(outputPath), ".sparkclaw-sealed-*.pptx")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	removeTemp := true
	defer func() {
		if removeTemp {
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(0o644); err != nil {
		_ = temp.Close()
		return err
	}
	if _, err := io.Copy(temp, bytes.NewReader(raw)); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		_ = temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	default:
	}
	if err := os.Link(tempPath, outputPath); err != nil {
		if errors.Is(err, os.ErrExist) {
			return verifyExistingPPTXPublication(ctx, outputPath, expectedSHA)
		}
		return err
	}
	if err := os.Remove(tempPath); err != nil {
		_ = os.Remove(outputPath)
		return err
	}
	removeTemp = false
	if directory, err := os.Open(filepath.Dir(outputPath)); err == nil {
		_ = directory.Sync()
		_ = directory.Close()
	}
	if err := verifyExistingPPTXPublication(ctx, outputPath, expectedSHA); err != nil {
		_ = os.Remove(outputPath)
		return err
	}
	return nil
}

func verifyExistingPPTXPublication(ctx context.Context, path, expectedSHA string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	hash := sha256.New()
	buffer := make([]byte, 64*1024)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		read, readErr := file.Read(buffer)
		if read > 0 {
			_, _ = hash.Write(buffer[:read])
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if hex.EncodeToString(hash.Sum(nil)) != expectedSHA {
		return errors.New("PPTX output path already exists with different bytes")
	}
	return nil
}
