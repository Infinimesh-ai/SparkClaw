package workspacefiles

import (
	"errors"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxUploadFilenameBytes leaves room for numeric versions on filesystems with
// 255-byte component limits, and matches the desktop attachment contract.
const MaxUploadFilenameBytes = 240

var (
	ErrUploadFilenameEmpty   = errors.New("uploaded filename is required")
	ErrUploadFilenameTooLong = errors.New("uploaded filename exceeds 240 UTF-8 bytes; shorten the filename and upload again")
)

// CleanUploadFilename preserves the full readable title. Length violations
// must be reported, never silently shortened: the title can qualify the data.
func CleanUploadFilename(name string) (string, error) {
	name = path.Base(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) || r == utf8.RuneError || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " ._-")
	if name == "" {
		return "", ErrUploadFilenameEmpty
	}
	if len(name) > MaxUploadFilenameBytes {
		return "", ErrUploadFilenameTooLong
	}
	return name, nil
}
