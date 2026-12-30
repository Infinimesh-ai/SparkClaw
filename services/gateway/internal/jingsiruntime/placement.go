package jingsiruntime

import (
	"errors"
	"regexp"
	"slices"
)

// CapabilityBrowserPlacement lets a submit name where its browser tools run
// (InfiniCenter decision 0061).
const CapabilityBrowserPlacement = "browser_placement"

// The places a browser task can run in.
const (
	BrowserLocationBackend = "backend"
	BrowserLocationDesktop = "desktop"
)

// ApprovalKindBrowserHandoff marks the to-do of a sign-in or another browser
// step the owner does themselves.
const ApprovalKindBrowserHandoff = "browser_handoff"

// SummaryDeviceBrowserUnavailable ends an execution whose desktop browser
// could not be reached. The task never moves to another browser instead.
const SummaryDeviceBrowserUnavailable = "device_browser_unavailable"

// BrowserPlacement is where JingSi decided the browser tools of one
// execution run. A desktop is named by its link device id; ConversationRef
// and TaskRef are the conversation and run the desktop knows the task by,
// which it checks on every browser command.
type BrowserPlacement struct {
	Location        string `json:"location"`
	DeviceID        string `json:"device_id,omitempty"`
	ConversationRef string `json:"conversation_ref,omitempty"`
	TaskRef         string `json:"task_ref,omitempty"`
}

// Desktop reports that the browser tools run on a desktop.
func (p *BrowserPlacement) Desktop() bool {
	return p != nil && p.Location == BrowserLocationDesktop
}

// placementRefPattern is what a browser binding accepts as an identifier.
var placementRefPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,159}$`)

func validateBrowserPlacement(value *BrowserPlacement, capabilities []string) error {
	if value == nil {
		return nil
	}
	if !slices.Contains(capabilities, CapabilityBrowserPlacement) {
		return errors.New("browser placement needs its capability")
	}
	switch value.Location {
	case BrowserLocationBackend:
		if value.DeviceID != "" || value.ConversationRef != "" || value.TaskRef != "" {
			return errors.New("a backend browser placement names no device")
		}
		return nil
	case BrowserLocationDesktop:
		if err := validateToken("placement device", value.DeviceID, 256); err != nil {
			return err
		}
		if !placementRefPattern.MatchString(value.ConversationRef) || !placementRefPattern.MatchString(value.TaskRef) {
			return errors.New("browser placement references are invalid")
		}
		return nil
	}
	return errors.New("browser placement location is invalid")
}
