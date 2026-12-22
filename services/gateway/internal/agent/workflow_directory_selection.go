package agent

import (
	"errors"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/agent/workflowprofile"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// errNoWorkflowTool means that no tool the active stage needs is registered,
// enabled and granted to the run. Support tools alone cannot serve a stage.
var errNoWorkflowTool = errors.New("no registered tool satisfies the active workflow scope")

func workflowDirectorySelection(state app.WorkflowNodeState, view app.DirectoryView) ([]app.ToolDirectoryEntryID, error) {
	primaryView, primaryState, supportEntryIDs, err := workflowDirectoryPartitions(state, view)
	if err != nil {
		return nil, err
	}
	if len(primaryView.Entries) == 0 {
		return nil, errNoWorkflowTool
	}
	if state.CurrentScope.MaterializeAll {
		entryIDs := make([]app.ToolDirectoryEntryID, 0, len(primaryView.Entries)+len(supportEntryIDs))
		for _, entry := range primaryView.Entries {
			entryIDs = append(entryIDs, entry.ID)
		}
		return append(entryIDs, supportEntryIDs...), nil
	}
	if len(primaryState.SelectedEntries) > 0 {
		if len(primaryState.SelectedEntries) != 1 {
			return nil, errors.New("persisted workflow directory selection is no longer eligible")
		}
		if _, eligible := directoryViewEntry(primaryView, primaryState.SelectedEntries[0]); !eligible {
			return nil, errors.New("persisted workflow directory selection is no longer eligible")
		}
		return append(append([]app.ToolDirectoryEntryID(nil), primaryState.SelectedEntries...), supportEntryIDs...), nil
	}
	if len(primaryView.Entries) == 1 {
		return append([]app.ToolDirectoryEntryID{primaryView.Entries[0].ID}, supportEntryIDs...), nil
	}
	return nil, errors.New("multiple tools satisfy the active workflow scope; the node must materialize them all")
}

func workflowDirectoryPartitions(state app.WorkflowNodeState, view app.DirectoryView) (app.DirectoryView, app.WorkflowNodeState, []app.ToolDirectoryEntryID, error) {
	primaryView := view
	primaryView.Entries = nil
	supportEntryIDs := make([]app.ToolDirectoryEntryID, 0, len(state.CurrentScope.SupportRequirements))
	supportSet := map[app.ToolDirectoryEntryID]bool{}
	for _, requirement := range state.CurrentScope.SupportRequirements {
		matches := []app.ToolDirectoryEntryID{}
		for _, entry := range view.Entries {
			if workflowprofile.MatchesAnyRequirement(entry.Capability, []app.CapabilityRequirement{requirement}) {
				matches = append(matches, entry.ID)
			}
		}
		if len(matches) != 1 || supportSet[matches[0]] {
			return app.DirectoryView{}, app.WorkflowNodeState{}, nil, errors.New("support capability requirement must match exactly one directory entry")
		}
		supportSet[matches[0]] = true
		supportEntryIDs = append(supportEntryIDs, matches[0])
	}
	for _, entry := range view.Entries {
		if !supportSet[entry.ID] {
			primaryView.Entries = append(primaryView.Entries, entry)
		}
	}
	primaryState := state
	primaryState.SelectedEntries = nil
	for _, entryID := range state.SelectedEntries {
		if !supportSet[entryID] {
			primaryState.SelectedEntries = append(primaryState.SelectedEntries, entryID)
		}
	}
	return primaryView, primaryState, supportEntryIDs, nil
}

func directoryViewEntry(view app.DirectoryView, entryID app.ToolDirectoryEntryID) (app.ToolDirectoryEntry, bool) {
	for _, entry := range view.Entries {
		if entry.ID == entryID {
			return entry, true
		}
	}
	return app.ToolDirectoryEntry{}, false
}
