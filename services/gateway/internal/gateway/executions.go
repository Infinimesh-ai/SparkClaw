package gateway

import (
	"errors"
	"net/http"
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
	service, err := execution.New(absolute)
	if err != nil {
		return nil, execution.ErrUnavailable
	}
	service.Start(s.executionContext())
	s.executions = service
	return service, nil
}

// WithExecutionRoot places the workbench control ledger under root.
func WithExecutionRoot(root string) Option {
	return func(s *Server) { s.executionRoot = root }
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
