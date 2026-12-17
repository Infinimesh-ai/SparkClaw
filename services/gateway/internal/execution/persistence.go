package execution

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

// controlVersion 6 dropped the client-envelope fences and clarification
// claims that version 5 carried.
const controlVersion = 6

type control struct {
	Version         int                       `json:"schema_version"`
	Installations   map[string]string         `json:"installations"`
	WorkbenchFences map[string]workbenchFence `json:"workbench_fences"`
}

func newControl() control {
	return control{Version: controlVersion, Installations: map[string]string{}, WorkbenchFences: map[string]workbenchFence{}}
}

// decodeControl reads a control ledger. A version 5 ledger is read once more
// without its retired envelope fences and clarification claims; the next
// save writes version 6.
func decodeControl(raw []byte) (control, error) {
	invalid := errors.New("invalid workbench control ledger")
	var version struct {
		Version int `json:"schema_version"`
	}
	if !json.Valid(raw) || json.Unmarshal(raw, &version) != nil {
		return control{}, invalid
	}
	strict := func(target any) error {
		decoder := json.NewDecoder(bytes.NewReader(raw))
		decoder.DisallowUnknownFields()
		return decoder.Decode(target)
	}
	var c control
	switch version.Version {
	case controlVersion:
		if strict(&c) != nil {
			return control{}, invalid
		}
	case 5:
		var v5 struct {
			Version             int                       `json:"schema_version"`
			Installations       map[string]string         `json:"installations"`
			WorkbenchFences     map[string]workbenchFence `json:"workbench_fences"`
			Fences              json.RawMessage           `json:"fences"`
			ClarificationClaims json.RawMessage           `json:"clarification_claims"`
		}
		if strict(&v5) != nil {
			return control{}, invalid
		}
		c = control{Version: controlVersion, Installations: v5.Installations, WorkbenchFences: v5.WorkbenchFences}
	default:
		return control{}, invalid
	}
	if c.Installations == nil || c.WorkbenchFences == nil || len(c.WorkbenchFences) > MaxFences {
		return control{}, invalid
	}
	return c, nil
}

func privateDirectory(root string) error {
	if !filepath.IsAbs(root) {
		return errors.New("workbench root must be absolute")
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return err
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !owned || stat.Uid != uint32(os.Getuid()) {
		return errors.New("workbench root must be owned by the service user")
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Mode()&os.ModeSymlink != 0 {
		return errors.New("workbench root must be a private directory")
	}
	return nil
}
func readPrivate(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !owned || stat.Uid != uint32(os.Getuid()) {
		return nil, errors.New("workbench file ownership mismatch")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > limit {
		return nil, errors.New("invalid workbench private file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(raw)) > limit {
		return nil, errors.New("execution private file exceeds limit")
	}
	return raw, err
}
func atomicFile(path string, raw []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
func (s *Service) saveLocked() error {
	raw, err := json.Marshal(s.control)
	if err != nil {
		return err
	}
	return atomicFile(filepath.Join(s.root, "control.json"), raw)
}
