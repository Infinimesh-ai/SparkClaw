// Package execution owns durable request control for workbench execution.
// Request content stays in the host Store.
package execution

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"time"
)

const (
	MaxFences       = 100000
	ExecutionBudget = 15 * time.Minute
)

var uuidPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$`)
var identityPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,159}$`)
var digestPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
var ErrConflict = errors.New("workbench request conflicts with its durable binding")
var ErrCapacity = errors.New("workbench capacity exhausted; existing fences are retained")
var ErrNotFound = errors.New("workbench execution not found")
var ErrUnavailable = errors.New("workbench control persistence unavailable")
var ErrExpired = errors.New("workbench delivery content unavailable")

func Digest(raw []byte) string { h := sha256.Sum256(raw); return hex.EncodeToString(h[:]) }
func UUID(value string) bool   { return uuidPattern.MatchString(value) }
