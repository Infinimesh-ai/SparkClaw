package gateway

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/execution"
)

func (s *Server) executionService() (*execution.Service, error) {
	s.executionMu.Lock()
	defer s.executionMu.Unlock()
	if s.executions != nil {
		return s.executions, nil
	}
	root := s.executionRoot
	if root == "" {
		root = s.cfg.State.Path + ".execution"
	}
	if strings.TrimSpace(root) == ".execution" {
		return nil, execution.ErrUnavailable
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	executor := s.executionExecutor
	if executor == nil {
		executor = s.executeWorkbenchWorkflow
	}
	service, err := execution.New(absolute, executor)
	if err != nil {
		return nil, execution.ErrUnavailable
	}
	// Memory-backed workspaces belong to the installed execution adapter.
	// Host workbench admission needs only the common durable control service.
	if err = s.prepareExecutionWorkspaces(absolute); err != nil {
		service.Close()
		return nil, err
	}
	service.Start(s.executionContext())
	s.executions = service
	return service, nil
}
func WithExecutions(root string, execute execution.Executor) Option {
	return func(s *Server) { s.executionRoot = root; s.executionExecutor = execute }
}

func writeExecutionError(w http.ResponseWriter, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, execution.ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, execution.ErrCapacity):
		status = http.StatusTooManyRequests
	case errors.Is(err, execution.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, execution.ErrExpired):
		status = http.StatusGone
	case errors.Is(err, execution.ErrUnavailable):
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, err)
}

// Retain compile-time callback context checking in this assembly file.
var _ execution.Executor = func(context.Context, execution.Envelope, map[string][]byte) (execution.Output, error) {
	return execution.Output{}, nil
}

func (s *Server) prepareExecutionWorkspaces(root string) error {
	// A host-only Gateway may run without Linux tmpfs. Installed execution still
	// requires executionMemoryWorkspace and fails explicitly when that resource is absent.
	if _, err := os.Stat("/dev/shm"); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return executionMemorySweep(root)
}

func (s *Server) executionPrincipal(r *http.Request) (requestPrincipal, error) {
	p := principalForRequest(r)
	if !p.Authenticated || p.ClientID == "" {
		return p, errors.New("workbench requires an issued device credential")
	}
	service, err := s.executionService()
	if err != nil {
		return p, err
	}
	if r.URL.Path != "/api/v1/installations" {
		err = service.Installation(p.OwnerID, p.ClientID, r.Header.Get("X-SparkClaw-Installation"))
	}
	return p, err
}

func (s *Server) executionReadPrincipal(r *http.Request) (requestPrincipal, execution.Reader, error) {
	p := principalForRequest(r)
	if !p.Authenticated || p.ClientID == "" {
		return p, nil, errors.New("execution requires an issued device credential")
	}
	s.executionMu.Lock()
	service, root := s.executions, s.executionRoot
	s.executionMu.Unlock()
	var reader execution.Reader = service
	if service == nil {
		if root == "" {
			root = s.cfg.State.Path + ".execution"
		}
		if strings.TrimSpace(root) == ".execution" {
			return p, nil, execution.ErrUnavailable
		}
		absolute, err := filepath.Abs(root)
		if err != nil {
			return p, nil, err
		}
		reader, err = execution.Read(absolute)
		if err != nil {
			return p, nil, err
		}
	}
	if err := reader.Installation(p.OwnerID, p.ClientID, r.Header.Get("X-SparkClaw-Installation")); err != nil {
		return p, nil, err
	}
	return p, reader, nil
}
