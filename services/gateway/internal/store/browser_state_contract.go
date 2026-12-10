package store

import (
	"errors"
	"slices"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

var errBrowserLoginBlockJSONDecode = errors.New("decode browser login block JSON")

func cloneBrowserAuthRecord(record app.BrowserAuthRecord) app.BrowserAuthRecord {
	record.ExpiresAt = cloneTimePointer(record.ExpiresAt)
	record.RevokedAt = cloneTimePointer(record.RevokedAt)
	return record
}

func cloneBrowserLoginBlock(block app.BrowserLoginBlock) app.BrowserLoginBlock {
	block.ResumeArgs = cloneMCPJSONMap(block.ResumeArgs)
	block.TransitionLeaseUntil = cloneTimePointer(block.TransitionLeaseUntil)
	block.ResolvedAt = cloneTimePointer(block.ResolvedAt)
	if block.VisibleEvidence != nil {
		evidence := *block.VisibleEvidence
		evidence.GoalEvidenceRefs = slices.Clone(evidence.GoalEvidenceRefs)
		evidence.SourceToolCallIDs = slices.Clone(evidence.SourceToolCallIDs)
		block.VisibleEvidence = &evidence
	}
	return block
}
