package settings

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/store"
)

// Owner reads the owner profile, or a new one with its defaults. found is
// false for the new one.
func (s *Service) Owner(ctx context.Context, p Principal) (app.OwnerProfile, bool, error) {
	if p.Host {
		profile, err := s.owners.GetOwnerProfile(ctx)
		if err != nil {
			return app.OwnerProfile{}, false, errors.Join(ErrOwnerUnavailable, err)
		}
		return profile, true, nil
	}
	profile, found, err := s.owners.GetOwnerProfileByID(ctx, p.OwnerID)
	if err != nil {
		return app.OwnerProfile{}, false, errors.Join(ErrOwnerUnavailable, err)
	}
	if !found {
		profile = app.OwnerProfile{ID: p.OwnerID, DisplayName: "Owner", Preferences: map[string]string{}, CreatedAt: time.Time{}, UpdatedAt: time.Time{}}
	}
	return profile, found, nil
}

// OwnerChange replaces the owner's name, address and preferences.
type OwnerChange struct {
	DisplayName string
	Email       string
	Preferences map[string]string
	// ExpectedRevision, when set, is the revision of the profile the change
	// was made against; any other revision, the empty one included, is a
	// conflict.
	ExpectedRevision *string
}

// UpdateOwner validates and saves an owner change. The save is refused
// when the profile changed after it was read.
func (s *Service) UpdateOwner(ctx context.Context, p Principal, change OwnerChange) (app.OwnerProfile, error) {
	profile, found, err := s.Owner(ctx, p)
	if err != nil {
		return app.OwnerProfile{}, err
	}
	if change.ExpectedRevision != nil && (*change.ExpectedRevision == "" || *change.ExpectedRevision != Revision(profile)) {
		return app.OwnerProfile{}, ErrRevisionConflict
	}
	candidate, err := NormalizeOwner(profile, change.DisplayName, change.Email, change.Preferences)
	if err != nil {
		return app.OwnerProfile{}, err
	}
	updated, err := s.owners.SaveOwnerProfile(store.WithOwnerProfilePrecondition(ctx, found, profile.UpdatedAt), candidate)
	updated, err = store.ReconcileOwnerProfileWrite(ctx, s.owners, updated, err)
	if errors.Is(err, store.ErrOwnerProfileConflict) {
		return app.OwnerProfile{}, ErrRevisionConflict
	}
	if err != nil {
		return app.OwnerProfile{}, errors.Join(ErrOwnerOutcomeUnknown, err)
	}
	return updated, nil
}

// ErrOwnerNotFound reports an owner without a saved profile where one is
// needed.
var ErrOwnerNotFound = errors.New("profile not found")

// SetLanguage saves the owner's WebChat language, zh or en, as the default
// for future generated work. Email summaries sample this preference when
// they execute; this write intentionally has no email-analysis
// invalidation side effect.
func (s *Service) SetLanguage(ctx context.Context, ownerID, language string) (app.OwnerProfile, error) {
	language = strings.ToLower(strings.TrimSpace(language))
	if language != "zh" && language != "en" {
		return app.OwnerProfile{}, invalid("language must be zh or en")
	}
	profile, found, err := s.owners.GetOwnerProfileByID(ctx, ownerID)
	if err != nil {
		return app.OwnerProfile{}, errors.Join(ErrOwnerUnavailable, err)
	}
	if !found {
		return app.OwnerProfile{}, ErrOwnerNotFound
	}
	preferences := make(map[string]string, len(profile.Preferences)+1)
	for key, value := range profile.Preferences {
		preferences[key] = value
	}
	preferences[app.OwnerPreferenceLanguage] = language
	profile.Preferences = preferences
	updated, err := s.owners.SaveOwnerProfile(ctx, profile)
	updated, err = store.ReconcileOwnerProfileWrite(ctx, s.owners, updated, err)
	if err != nil {
		return app.OwnerProfile{}, errors.Join(ErrOwnerOutcomeUnknown, err)
	}
	return updated, nil
}

var ownerEmailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// NormalizeOwner is the owner profile validation: it returns current with
// the trimmed name, address and preferences, or an InvalidError.
func NormalizeOwner(current app.OwnerProfile, displayName, email string, preferences map[string]string) (app.OwnerProfile, error) {
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		return app.OwnerProfile{}, invalid("display_name is required")
	}
	if len([]rune(displayName)) > 80 {
		return app.OwnerProfile{}, invalid("display_name must be 80 characters or fewer")
	}
	email = strings.TrimSpace(email)
	if len(email) > 254 {
		return app.OwnerProfile{}, invalid("email must be 254 characters or fewer")
	}
	if email != "" && !ownerEmailPattern.MatchString(email) {
		return app.OwnerProfile{}, invalid("email must be a valid address")
	}
	normalizedPreferences := map[string]string{}
	for key, value := range preferences {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			return app.OwnerProfile{}, invalid("preference keys must be non-empty")
		}
		if strings.HasPrefix(key, "_") {
			return app.OwnerProfile{}, invalid("preference keys must not start with underscore")
		}
		if len([]rune(key)) > 80 {
			return app.OwnerProfile{}, invalid("preference keys must be 80 characters or fewer")
		}
		if len([]rune(value)) > 500 {
			return app.OwnerProfile{}, invalid("preference values must be 500 characters or fewer")
		}
		normalizedPreferences[key] = value
	}
	if len(normalizedPreferences) > 50 {
		return app.OwnerProfile{}, invalid("preferences must include 50 entries or fewer")
	}
	if current.ID == "" {
		current = app.DefaultOwnerProfile()
	}
	current.DisplayName = displayName
	current.Email = email
	current.Preferences = normalizedPreferences
	return current, nil
}
