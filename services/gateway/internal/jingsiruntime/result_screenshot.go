package jingsiruntime

import "regexp"

// CapabilityResultScreenshot says that the caller can show a picture of the
// page a task in the backend browser ended on.
const CapabilityResultScreenshot = "result_screenshot"

// ResultScreenshot is the stored picture. ObjectRef is an object id of the
// link layer, as in a context package's attachments, so the owner's devices
// read it with object.read.
type ResultScreenshot struct {
	ObjectRef string `json:"object_ref"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	SizeBytes int64  `json:"size_bytes"`
	SHA256    string `json:"sha256"`
}

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

func (s *ResultScreenshot) valid() bool {
	return s != nil && s.ObjectRef != "" && len(s.ObjectRef) <= maxObjectRefBytes && s.Name != "" &&
		len([]rune(s.Name)) <= maxAttachmentNameRunes && s.MediaType == "image/jpeg" && s.SizeBytes > 0 && sha256Pattern.MatchString(s.SHA256)
}
