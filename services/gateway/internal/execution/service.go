package execution

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// Service is the durable control ledger of workbench requests: their
// fences, the bound installations and client revocation. One process holds
// it at a time.
type Service struct {
	lock      *os.File
	closeOnce sync.Once
	closed    bool
	mu        sync.Mutex
	root      string
	control   control
	active    map[string]context.CancelFunc
	now       func() time.Time
	start     sync.Once
	wg        sync.WaitGroup
	// In-process admission fence; persistent issuer revocation is checked at
	// the Gateway boundary after a restart. Existing execution fences remain.
	revokedClients  map[string]bool
	revocationDirty bool
}

func keyFor(owner, client, request string) string { return owner + "\x00" + client + "\x00" + request }

func New(root string) (*Service, error) {
	if err := privateDirectory(root); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(root, "process.lock")
	if _, err := os.Lstat(lockPath); err == nil {
		if _, err = readPrivate(lockPath, 0); err != nil {
			return nil, err
		}
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		lock.Close()
		return nil, ErrUnavailable
	}
	success := false
	defer func() {
		if !success {
			lock.Close()
		}
	}()
	s := &Service{root: root, lock: lock, control: newControl(), active: map[string]context.CancelFunc{}, now: func() time.Time { return time.Now().UTC() }}
	raw, err := readPrivate(filepath.Join(root, "control.json"), 64<<20)
	if err == nil {
		if s.control, err = decodeControl(raw); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	if err = s.validateWorkbenchFences(); err != nil {
		return nil, err
	}
	success = true
	return s, nil
}
func (s *Service) Root() string { return s.root }

// Start closes the service when ctx ends.
func (s *Service) Start(ctx context.Context) {
	s.start.Do(func() {
		go func() {
			<-ctx.Done()
			s.Close()
		}()
	})
}
func (s *Service) Wait() { s.wg.Wait() }
func (s *Service) Bind(owner, client, installation string) error {
	if !identityPattern.MatchString(owner) || !identityPattern.MatchString(client) || !UUID(installation) {
		return ErrConflict
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := keyFor(owner, client, "")
	if prior := s.control.Installations[key]; prior != "" {
		if prior != installation {
			return ErrConflict
		}
		return nil
	}
	if len(s.control.Installations) >= MaxFences {
		return ErrCapacity
	}
	s.control.Installations[key] = installation
	if err := s.saveLocked(); err != nil {
		delete(s.control.Installations, key)
		return ErrUnavailable
	}
	return nil
}
func (s *Service) Installation(owner, client, installation string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !UUID(installation) || s.control.Installations[keyFor(owner, client, "")] != installation {
		return ErrConflict
	}
	return nil
}

func (s *Service) Close() {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		for _, cancel := range s.active {
			cancel()
		}
		s.mu.Unlock()
		s.wg.Wait()
		if s.lock != nil {
			_ = s.lock.Close()
		}
	})
}
