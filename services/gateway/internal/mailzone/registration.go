package mailzone

import (
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

// assignmentFile keeps the last registration JingSi sent. It lives in the
// workspace: the zone's mail/ holds mail only.
const assignmentFile = "email/.mail-zone-registration.json"

// Assignment is the registration JingSi keeps at run time (InfiniCenter
// decision 0056, draft): for each provider whether its mailbox is received,
// and where its mail goes. It replaces the registration file.
type Assignment struct {
	Version   int64             `json:"version"`
	Mailboxes []AssignedMailbox `json:"mailboxes"`
}

type AssignedMailbox struct {
	Provider string `json:"provider"`
	// Directory is relative to the root of the data zone.
	Directory string `json:"directory"`
	Enabled   bool   `json:"enabled"`
}

var ErrInvalidAssignment = errors.New("mail zone registration is not valid")

var assignedDirectory = regexp.MustCompile(`^spaces/[A-Za-z0-9][A-Za-z0-9._:-]{0,127}/mail$`)

func (a Assignment) validate() error {
	seen := map[string]bool{}
	if a.Version < 1 || len(a.Mailboxes) > 32 {
		return ErrInvalidAssignment
	}
	for _, box := range a.Mailboxes {
		if !app.KnownEmailProvider(box.Provider) || seen[box.Provider] || !assignedDirectory.MatchString(box.Directory) {
			return ErrInvalidAssignment
		}
		seen[box.Provider] = true
	}
	return nil
}

// AcceptAssignments lets JingSi register mailboxes at run time. zoneRoot is the
// directory that holds the layout version directory. A registration accepted by
// an earlier process holds again. It must be called before Run.
func (m *Mirror) AcceptAssignments(zoneRoot string) error {
	if !filepath.IsAbs(zoneRoot) {
		return errors.New("the data zone root must be an absolute path")
	}
	m.zoneRoot = zoneRoot
	raw, err := os.ReadFile(filepath.Join(m.workspace, filepath.FromSlash(assignmentFile)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var value Assignment
	if err != nil || json.Unmarshal(raw, &value) != nil || value.validate() != nil {
		return errors.New("the stored mail zone registration is not readable")
	}
	m.assigned = &value
	return nil
}

// Assign stores a registration and applies it to the copy. An older version, or
// another registration under the same version, changes nothing: applied is false
// and current is the version that holds.
func (m *Mirror) Assign(value Assignment) (applied bool, current int64, err error) {
	if m.zoneRoot == "" {
		return false, 0, errors.New("mail zone registrations are not accepted")
	}
	value.Mailboxes = slices.Clone(value.Mailboxes)
	slices.SortFunc(value.Mailboxes, func(a, b AssignedMailbox) int { return strings.Compare(a.Provider, b.Provider) })
	if err := value.validate(); err != nil {
		return false, 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if last := m.assigned; last != nil && value.Version <= last.Version {
		return value.Version == last.Version && slices.Equal(value.Mailboxes, last.Mailboxes), last.Version, nil
	}
	if err := writeJSON(filepath.Join(m.workspace, filepath.FromSlash(assignmentFile)), value); err != nil {
		return false, 0, errors.New("the mail zone registration could not be stored")
	}
	m.assigned, m.full = &value, true
	m.signal()
	return true, value.Version, nil
}

// Assigned returns the registration that holds, if JingSi sent one.
func (m *Mirror) Assigned() (Assignment, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.assigned == nil {
		return Assignment{}, false
	}
	return Assignment{Version: m.assigned.Version, Mailboxes: slices.Clone(m.assigned.Mailboxes)}, true
}

// placement says where the mail of each mailbox goes.
type placement struct {
	file     Registration
	assigned *Assignment
	root     string
}

func (m *Mirror) placement() (placement, error) {
	if value, ok := m.Assigned(); ok {
		return placement{assigned: &value, root: filepath.Join(m.zoneRoot, "v1")}, nil
	}
	if m.registrationFile == "" {
		return placement{}, nil
	}
	file, err := LoadRegistration(m.registrationFile)
	return placement{file: file}, err
}

// of returns the directory of a mailbox, "" when it is not copied. A frozen
// mailbox gets no new mail; what is already in the zone is kept up to date.
func (p placement) of(box app.EmailMailbox) (dir string, frozen bool) {
	if p.assigned == nil {
		return p.file.directory(box), false
	}
	for _, entry := range p.assigned.Mailboxes {
		if entry.Provider == box.Provider {
			return p.directory(entry), !entry.Enabled
		}
	}
	return "", false
}

func (p placement) directory(entry AssignedMailbox) string {
	return filepath.Join(p.root, filepath.FromSlash(path.Clean(entry.Directory)))
}
