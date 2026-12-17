package execution

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Reader exposes no execution, maintenance or persistence operation.
// A process with no live Service uses an atomic private snapshot.
type Reader interface {
	Installation(owner, client, installation string) error
}

func Read(root string) (Reader, error) { return readSnapshot(root) }

func readSnapshot(root string) (*Service, error) {
	reader := &Service{root: root, closed: true, now: func() time.Time { return time.Now().UTC() }, control: newControl()}
	if !filepath.IsAbs(root) {
		return nil, ErrUnavailable
	}
	info, err := os.Lstat(root)
	if errors.Is(err, os.ErrNotExist) {
		return reader, nil
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	stat, owned := info.Sys().(*syscall.Stat_t)
	if !owned || stat.Uid != uint32(os.Getuid()) || !info.IsDir() || info.Mode().Perm()&0077 != 0 || info.Mode()&os.ModeSymlink != 0 {
		return nil, ErrUnavailable
	}
	raw, err := readPrivate(filepath.Join(root, "control.json"), 64<<20)
	if errors.Is(err, os.ErrNotExist) {
		return reader, nil
	}
	if err != nil {
		return nil, ErrUnavailable
	}
	if reader.control, err = decodeControl(raw); err != nil || reader.validateWorkbenchFences() != nil {
		return nil, ErrUnavailable
	}
	return reader, nil
}
