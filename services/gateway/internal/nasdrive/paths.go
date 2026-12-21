package nasdrive

import (
	"errors"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// CleanPath normalizes a drive path: NFC, slash-separated, relative to the
// drive root, without empty, "." or ".." segments, backslashes or control
// characters.
func CleanPath(rel string) (string, error) {
	rel = norm.NFC.String(strings.Trim(strings.TrimSpace(rel), "/"))
	if rel == "" {
		return "", errors.New("drive path is empty")
	}
	for _, segment := range strings.Split(rel, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", errors.New("drive path has an empty, . or .. segment")
		}
		if strings.ContainsRune(segment, '\\') || strings.IndexFunc(segment, unicode.IsControl) >= 0 {
			return "", errors.New("drive path has a backslash or control character")
		}
	}
	return rel, nil
}

// skippedFolder reports folders a name lookup never enters: hidden folders
// and NAS system folders such as @eaDir and #recycle.
func skippedFolder(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "@") || strings.HasPrefix(name, "#")
}

// hiddenFile reports files a name lookup never returns, such as our own
// temporary uploads and dot files.
func hiddenFile(name string) bool {
	return strings.HasPrefix(name, ".")
}
