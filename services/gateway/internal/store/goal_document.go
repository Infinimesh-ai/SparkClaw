package store

import (
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/goal"
)

// GoalDocument is a goal repository over one goal held in memory: a goal kept
// by another system is run on it with the rules of the durable stores, and
// nothing of it is stored here.
type GoalDocument struct {
	GoalRepository
	memory *MemoryStore
	id     string
}

// NewGoalDocument returns the repository holding doc.
func NewGoalDocument(doc goal.Doc) *GoalDocument {
	memory := NewMemoryStore()
	memory.goalDocs[doc.Goal.ID] = trimGoalDoc(doc, -1)
	return &GoalDocument{GoalRepository: memory, memory: memory, id: doc.Goal.ID}
}

// Document returns the goal as it stands, with everything written to it.
func (d *GoalDocument) Document() goal.Doc {
	d.memory.mu.RLock()
	defer d.memory.mu.RUnlock()
	return d.memory.goalDocs[d.id].Clone()
}
