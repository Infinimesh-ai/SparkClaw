package browserautomation

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"

	"encoding/json"
	"math"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
)

func (a *PlaywrightExtensionAdapter) takeSnapshotLocked(ctx context.Context, args map[string]any) (map[string]any, error) {
	pageID := normalizePlaywrightPageID(stringArg(args, "page_id"))
	input := optionalPageArgs(pageID)
	settled := a.settledObservation
	if a.clientEmbedded && settled != nil {
		if pageID != "" && pageID != firstStringValue(settled, "page_id") {
			return nil, errorsForPlaywrightSnapshot("settled page differs")
		}
		input["document_version"] = firstStringValue(settled, "document_version")
	}
	withBoxes := boolArg(args, "boxes")
	if withBoxes {
		input["boxes"] = true
	}
	output, err := a.executeControllerLocked(ctx, "page.snapshot", input)
	if err != nil {
		return nil, err
	}
	// Control boxes serve only the screenshot fallback's hit test: they are
	// lifted out of the tree before refs, digests and the projection are
	// built, so a snapshot with boxes reads exactly like one without.
	var boxes map[string][4]float64
	if withBoxes {
		output = cloneArgs(output)
		output["snapshot"], boxes = liftPlaywrightSnapshotBoxes(output["snapshot"])
	}
	page := mapValue(output["page"])
	pageID = firstStringValue(page, "page_id")
	if pageID == "" {
		return nil, errorsForPlaywrightSnapshot("controller omitted the active task page")
	}
	read := map[string]any{"page": page}
	if !a.clientEmbedded {
		read, _ = a.executeControllerLocked(ctx, "page.read", map[string]any{"page_id": pageID, "max_chars": 120000})
	} else if !observationHash.MatchString(firstStringValue(page, "document_version")) ||
		!observationHash.MatchString(firstStringValue(page, "observation_digest")) || !observationPage.MatchString(firstStringValue(page, "page_ref")) ||
		settled != nil && (firstStringValue(page, "document_version") != firstStringValue(settled, "document_version") ||
			firstStringValue(page, "page_ref") != firstStringValue(settled, "page_ref") || firstStringValue(page, "url") != firstStringValue(settled, "url")) {
		return nil, errorsForPlaywrightSnapshot("document changed after stable observation")
	}
	if a.session == nil {
		return nil, errors.New("playwright extension session was lost while taking the snapshot")
	}
	readPage := mapValue(read["page"])
	pageText := firstStringValue(readPage, "text")
	url := firstNonEmptyBrowserString(firstStringValue(page, "url"), firstStringValue(readPage, "url"))
	title := firstNonEmptyBrowserString(firstStringValue(page, "title"), firstStringValue(readPage, "title"))
	refs := playwrightSnapshotRefs(output["snapshot"])
	goal := strings.TrimSpace(stringArg(args, "interaction_goal"))
	allRefs := buildBrowserSnapshotRefs(refs, goal)
	rawTreeBytes, _ := json.Marshal(output["snapshot"])
	rawTree := string(rawTreeBytes)
	contentDigest := digestBrowserRenderedContent(title, pageText, output["snapshot"])
	if a.clientEmbedded {
		contentDigest = firstStringValue(page, "observation_digest")
	}
	digest := digestBrowserSnapshot(url, title, rawTree, pageText, allRefs)
	previous := a.snapshots[pageID]
	previousID := ""
	repeated := false
	if previous != nil && previous.ActionTaken {
		previousID = previous.SnapshotID
		repeated = previous.ContentDigest != "" && previous.ContentDigest == contentDigest
	}

	a.nextSnapshotID++
	lease := a.session.Lease()
	snapshotID := browserSnapshotID(uint64(lease.SessionGeneration), pageID, a.nextSnapshotID)
	ranked := append([]*browserSnapshotRef{}, allRefs...)
	sort.SliceStable(ranked, func(i, j int) bool {
		if ranked[i].Score == ranked[j].Score {
			return ranked[i].Index < ranked[j].Index
		}
		return ranked[i].Score > ranked[j].Score
	})
	// all_controls keeps every control: the browser.interaction step loop
	// decides on the complete page, bounded by the stage evidence budget.
	if allControls, _ := args["all_controls"].(bool); !allControls && len(ranked) > browserSnapshotControlLimit {
		ranked = ranked[:browserSnapshotControlLimit]
	}
	state := &browserSnapshotState{
		SnapshotID: snapshotID, PageID: pageID, URL: url, Digest: digest,
		ContentDigest: contentDigest, Refs: map[string]*browserSnapshotRef{},
		HasFrames: len(browserFrameEvidence(output["snapshot"])) > 0,
	}
	controls := make([]any, 0, len(ranked))
	truncated := len(allRefs) > len(ranked)
	actionRefs := make([]string, 0, len(ranked))
	for _, descriptor := range ranked {
		truncated = truncated || descriptor.Truncated
		descriptor.ExternalRef = snapshotID + ":" + descriptor.RawRef + ":" + descriptor.Fingerprint[:16]
		state.Refs[descriptor.ExternalRef] = descriptor
		control := browserSnapshotControl(descriptor)
		if box, ok := boxes[descriptor.RawRef]; ok {
			control["box"] = []any{box[0], box[1], box[2], box[3]}
		}
		controls = append(controls, control)
		if descriptor.Clickable {
			actionRefs = append(actionRefs, descriptor.ExternalRef)
		}
	}
	safeTree := projectBrowserTreeRefs(ranked)
	auth := inferBrowserSnapshotAuth(map[string]any{"text": pageText, "tree": safeTree}, title, url, allRefs)
	a.snapshots[pageID] = state
	a.activeSnapshotPage = pageID
	text := strings.Join(nonEmptyStrings("Page: "+url, safeTree), "\n")
	snapshot := map[string]any{
		"schema_version": "browser_interaction_snapshot_v1", "snapshot_id": snapshotID,
		"previous_snapshot_id": previousID, "page_id": pageID, "url": url, "title": title,
		"interaction_goal": goal, "digest": digest, "content_digest": contentDigest, "repeated": repeated,
		"controls_total": len(allRefs), "controls_returned": len(controls), "truncated": truncated,
		"browser_page_auth_state":      firstStringValue(auth, "authState"),
		"browser_page_auth_confidence": firstStringValue(auth, "authConfidence"),
		"browser_page_auth_signals":    firstStringSliceValue(auth["authSignals"]),
		"aria":                         safeTree, "controls": controls, "refs": controls, "action_refs": actionRefs,
	}
	if withBoxes {
		snapshot["control_boxes"] = "viewport_css"
		// Page areas the accessibility tree cannot describe (a canvas, an
		// embedded object), as reported by the Controller.
		if surfaces := playwrightVisualSurfaces(output["visual_surfaces"]); len(surfaces) > 0 {
			snapshot["visual_surfaces"] = surfaces
		}
	}
	if a.clientEmbedded {
		snapshot["document_version"] = page["document_version"]
		snapshot["page_ref"] = page["page_ref"]
	}
	return map[string]any{
		"text": text, "snapshot_id": snapshotID, "page_id": pageID, "digest": digest,
		"content_digest": contentDigest, "repeated": repeated, "snapshot": snapshot,
		"browser_page_auth_state":      firstStringValue(auth, "authState"),
		"browser_page_auth_confidence": firstStringValue(auth, "authConfidence"),
		"browser_page_auth_signals":    firstStringSliceValue(auth["authSignals"]),
		"auth_challenge_detected":      boolValue(auth["authChallengeDetected"]),
		"content":                      []any{map[string]any{"type": "text", "text": text}},
	}, nil
}

func (a *PlaywrightExtensionAdapter) takeScreenshotLocked(ctx context.Context, args map[string]any) (map[string]any, error) {
	pageID := normalizePlaywrightPageID(stringArg(args, "page_id"))
	if snapshotID := strings.TrimSpace(stringArg(args, "snapshot_id")); snapshotID != "" {
		state := a.snapshots[pageID]
		lease := a.session.Lease()
		if state == nil || state.ActionTaken || state.SnapshotID != snapshotID ||
			(uint64Value(args["session_generation"]) != 0 && uint64Value(args["session_generation"]) != uint64(lease.SessionGeneration)) ||
			(uint64Value(args["page_generation"]) != 0 && uint64Value(args["page_generation"]) != uint64(lease.PageGeneration)) ||
			(strings.TrimSpace(stringArg(args, "snapshot_digest")) != "" && strings.TrimSpace(stringArg(args, "snapshot_digest")) != state.Digest) {
			return nil, errorsForPlaywrightSnapshot("visual inspection snapshot is stale")
		}
	}
	input := optionalPageArgs(pageID)
	if boolArg(args, "full_page") {
		input["full_page"] = true
	}
	output, err := a.executeControllerLocked(ctx, "page.screenshot", input)
	if err != nil {
		return nil, err
	}
	screenshot := mapValue(output["screenshot"])
	data := firstStringValue(screenshot, "data_base64")
	mimeType := firstNonEmptyBrowserString(firstStringValue(screenshot, "mime_type"), "image/png")
	if data == "" {
		return nil, errors.New("playwright extension returned no screenshot data")
	}
	result := map[string]any{
		"page":    output["page"],
		"content": []any{map[string]any{"type": "image", "mimeType": mimeType, "data": data}},
	}
	if viewport := mapValue(output["viewport"]); len(viewport) > 0 {
		result["viewport"] = viewport
		result["full_page"] = boolValue(screenshot["full_page"])
	}
	return result, nil
}

// clickPointLocked clicks a document point of the page the latest snapshot
// shows, for a target no snapshot control covers. Like a ref action it is
// bound to the current snapshot: the snapshot must be the page's newest,
// untouched by any action, on the same URL; the Controller also refuses a
// viewport that moved since the screenshot the point was located on.
func (a *PlaywrightExtensionAdapter) clickPointLocked(ctx context.Context, args map[string]any) (map[string]any, error) {
	pageID := normalizePlaywrightPageID(stringArg(args, "page_id"))
	state := a.snapshots[pageID]
	if pageID == "" || state == nil || state.ActionTaken || a.activeSnapshotPage != pageID ||
		strings.TrimSpace(stringArg(args, "snapshot_id")) != state.SnapshotID {
		return nil, errorsForPlaywrightSnapshot("stale or unknown snapshot; take a new browser.snapshot")
	}
	lease := a.session.Lease()
	if uint64Value(args["session_generation"]) != uint64(lease.SessionGeneration) ||
		uint64Value(args["page_generation"]) != 0 && uint64Value(args["page_generation"]) != uint64(lease.PageGeneration) {
		return nil, errorsForPlaywrightSnapshot("point click is not bound to the current page generation")
	}
	viewport := mapValue(args["viewport"])
	x, xOK := finiteArg(args["x"])
	y, yOK := finiteArg(args["y"])
	input := map[string]any{"page_id": pageID, "x": x, "y": y, "viewport": map[string]any{}}
	for _, key := range []string{"width", "height", "scroll_x", "scroll_y"} {
		value, ok := finiteArg(viewport[key])
		if !ok {
			return nil, errors.New("browser.click_point requires the screenshot viewport")
		}
		input["viewport"].(map[string]any)[key] = value
	}
	if !xOK || !yOK || x < 0 || y < 0 {
		return nil, errors.New("browser.click_point requires a document point")
	}
	before, err := a.pageInfoLocked(ctx, pageID)
	if err != nil {
		return nil, err
	}
	if firstStringValue(before, "url") != state.URL {
		return nil, errorsForPlaywrightSnapshot("active page URL changed; take a new browser.snapshot")
	}
	output, err := a.executeControllerLocked(ctx, "page.click_point", input)
	if err != nil {
		return nil, err
	}
	state.ActionTaken = true
	a.activeSnapshotPage = ""
	after := mapValue(output["page"])
	return map[string]any{
		"clicked_point": true, "snapshot_id": state.SnapshotID, "page_id": pageID,
		"x": x, "y": y, "point": mapValue(output["point"]),
		"before_url": firstStringValue(before, "url"), "url": firstStringValue(after, "url"),
		"url_changed": firstStringValue(before, "url") != firstStringValue(after, "url"),
	}, nil
}

func finiteArg(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, !math.IsNaN(typed) && !math.IsInf(typed, 0)
	case int:
		return float64(typed), true
	case int64:
		return float64(typed), true
	case json.Number:
		parsed, err := typed.Float64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

// liftPlaywrightSnapshotBoxes returns the snapshot tree without its "box"
// fields and each ref's box in top-level viewport CSS pixels. A box inside
// an iframe is relative to that frame's viewport, so the frame's own box
// origin is added (its border is not known and stays out).
func liftPlaywrightSnapshotBoxes(tree any) (any, map[string][4]float64) {
	boxes := map[string][4]float64{}
	var visit func(value any, offsetX, offsetY float64) any
	visit = func(value any, offsetX, offsetY float64) any {
		switch typed := value.(type) {
		case []any:
			out := make([]any, len(typed))
			for index, item := range typed {
				out[index] = visit(item, offsetX, offsetY)
			}
			return out
		case map[string]any:
			out := make(map[string]any, len(typed))
			childX, childY := offsetX, offsetY
			if raw, ok := typed["box"].(map[string]any); ok {
				x, xOK := finiteArg(raw["x"])
				y, yOK := finiteArg(raw["y"])
				width, wOK := finiteArg(raw["width"])
				height, hOK := finiteArg(raw["height"])
				if xOK && yOK && wOK && hOK {
					box := [4]float64{x + offsetX, y + offsetY, width, height}
					if ref := firstStringValue(typed, "ref"); ref != "" {
						boxes[ref] = box
					}
					if strings.EqualFold(firstStringValue(typed, "role"), "iframe") {
						childX, childY = box[0], box[1]
					}
				}
			}
			for key, item := range typed {
				if key == "box" {
					continue
				}
				out[key] = visit(item, childX, childY)
			}
			return out
		default:
			return value
		}
	}
	return visit(tree, 0, 0), boxes
}

func (a *PlaywrightExtensionAdapter) clickLocked(ctx context.Context, args map[string]any) (map[string]any, error) {
	pageID, descriptor, state, rawRef, err := a.resolveSnapshotRefLocked(ctx, args)
	if err != nil {
		return nil, err
	}
	before, _ := a.pageInfoLocked(ctx, pageID)
	output, err := a.executeControllerLocked(ctx, "page.click", map[string]any{"page_id": pageID, "ref": rawRef})
	if err != nil {
		return nil, err
	}
	state.ActionTaken = true
	a.activeSnapshotPage = ""
	after := mapValue(output["page"])
	result := map[string]any{
		"clicked": descriptor.ExternalRef, "snapshot_id": state.SnapshotID, "page_id": pageID,
		"fingerprint": descriptor.Fingerprint, "role": descriptor.Role, "accessible_name": descriptor.Name,
		"before_url": firstStringValue(before, "url"), "url": firstStringValue(after, "url"),
		"url_changed": firstStringValue(before, "url") != firstStringValue(after, "url"),
	}
	// "pointer": mouse input at the control's position passed the hit test;
	// "element": the control's own click action ran because the point was
	// covered or out of view.
	if method := firstStringValue(mapValue(output["click"]), "method"); method == "pointer" || method == "element" {
		result["click_method"] = method
	}
	return result, nil
}

func (a *PlaywrightExtensionAdapter) typeLocked(ctx context.Context, args map[string]any) (map[string]any, string, error) {
	text := stringArg(args, "text")
	if text == "" {
		text = stringArg(args, "value")
	}
	if hasElementRef(args) {
		pageID, descriptor, state, rawRef, err := a.resolveSnapshotRefLocked(ctx, args)
		if err != nil {
			return nil, "playwright_mcp.page.fill", err
		}
		input := map[string]any{"page_id": pageID, "ref": rawRef, "text": text}
		if submit, ok := args["submit"].(bool); ok {
			input["submit"] = submit
		}
		output, err := a.executeControllerLocked(ctx, "page.fill", input)
		if err != nil {
			return nil, "playwright_mcp.page.fill", err
		}
		state.ActionTaken = true
		a.activeSnapshotPage = ""
		return map[string]any{
			"page": output["page"], "filled": descriptor.ExternalRef, "snapshot_id": state.SnapshotID,
			"page_id": pageID, "role": descriptor.Role, "accessible_name": descriptor.Name,
		}, "playwright_mcp.page.fill", nil
	}
	if !shouldUseTypeText(args) {
		return nil, "playwright_mcp.page.type", errors.New("browser.type requires a snapshot ref or a focused-input mode")
	}
	input := map[string]any{"text": text, "focused": true}
	if submit, ok := args["submit"].(bool); ok {
		input["submit"] = submit
	}
	if pageID := normalizePlaywrightPageID(stringArg(args, "page_id")); pageID != "" {
		input["page_id"] = pageID
	}
	output, err := a.executeControllerLocked(ctx, "page.type", input)
	return output, "playwright_mcp.page.type", err
}

func (a *PlaywrightExtensionAdapter) selectLocked(ctx context.Context, args map[string]any) (map[string]any, error) {
	pageID, descriptor, state, rawRef, err := a.resolveSnapshotRefLocked(ctx, args)
	if err != nil {
		return nil, err
	}
	values := browserSelectValues(args)
	if len(values) == 0 {
		return nil, errors.New("browser.select requires value or values")
	}
	output, err := a.executeControllerLocked(ctx, "page.select", map[string]any{
		"page_id": pageID, "ref": rawRef, "values": values,
	})
	if err != nil {
		return nil, err
	}
	state.ActionTaken = true
	a.activeSnapshotPage = ""
	return map[string]any{
		"page": output["page"], "ref": descriptor.ExternalRef, "snapshot_id": state.SnapshotID,
		"page_id": pageID, "role": descriptor.Role, "accessible_name": descriptor.Name,
	}, nil
}

func (a *PlaywrightExtensionAdapter) resolveSnapshotRefLocked(
	ctx context.Context,
	args map[string]any,
) (string, *browserSnapshotRef, *browserSnapshotState, string, error) {
	external := strings.TrimSpace(stringArg(args, "uid"))
	if external == "" {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("browser interaction requires a snapshot ref")
	}
	pageID := normalizePlaywrightPageID(stringArg(args, "page_id"))
	if pageID == "" {
		for candidate, state := range a.snapshots {
			if state.Refs[external] != nil {
				pageID = candidate
				break
			}
		}
	}
	state := a.snapshots[pageID]
	if state == nil || state.ActionTaken || a.activeSnapshotPage != pageID {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("stale or unknown snapshot; take a new browser.snapshot")
	}
	if requested := strings.TrimSpace(stringArg(args, "snapshot_id")); requested != "" && requested != state.SnapshotID {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("stale or mismatched snapshot_id; take a new browser.snapshot")
	}
	descriptor := state.Refs[external]
	if descriptor == nil {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("stale or unknown snapshot ref; take a new browser.snapshot")
	}
	info, err := a.pageInfoLocked(ctx, pageID)
	if err != nil {
		return "", nil, nil, "", err
	}
	if firstStringValue(info, "url") != state.URL {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("active page URL changed; take a new browser.snapshot")
	}
	fresh, err := a.executeControllerLocked(ctx, "page.snapshot", map[string]any{"page_id": pageID})
	if err != nil {
		return "", nil, nil, "", err
	}
	matches := []string{}
	for _, current := range buildBrowserSnapshotRefs(playwrightSnapshotRefs(fresh["snapshot"]), "") {
		if current.Fingerprint == descriptor.Fingerprint {
			matches = append(matches, current.RawRef)
		}
	}
	if len(matches) == 1 {
		return pageID, descriptor, state, matches[0], nil
	}
	if len(matches) > 1 {
		return "", nil, nil, "", errorsForPlaywrightSnapshot("snapshot ref became ambiguous; take a new browser.snapshot")
	}
	return "", nil, nil, "", errorsForPlaywrightSnapshot("snapshot ref changed or is unavailable; take a new browser.snapshot")
}

func (a *PlaywrightExtensionAdapter) invalidateSnapshotsLocked() {
	a.snapshots = map[string]*browserSnapshotState{}
	a.activeSnapshotPage = ""
}

func playwrightSnapshotRefs(snapshot any) map[string]any {
	refs := map[string]any{}
	var visit func(any)
	visit = func(value any) {
		switch typed := value.(type) {
		case []any:
			for _, item := range typed {
				visit(item)
			}
		case map[string]any:
			ref := firstStringValue(typed, "ref")
			if browserRefNumber(ref) > 0 {
				role := firstNonEmptyBrowserString(firstStringValue(typed, "role"), "control")
				evidence, truncated := playwrightControlEvidence(typed)
				refs[ref] = map[string]any{
					"role": role, "name": firstStringValue(typed, "name", "accessible_name"),
					"clickable": !boolValue(typed["disabled"]) && (boolValue(typed["clickable"]) || browserInteractiveRole(strings.ToLower(role))),
					"evidence":  evidence, "evidence_truncated": truncated,
				}
			}
			for key, item := range typed {
				if key != "ref" {
					visit(item)
				}
			}
		}
	}
	visit(snapshot)
	return refs
}

func errorsForPlaywrightSnapshot(message string) error {
	return &app.CodedToolError{
		Code: app.ToolErrorSnapshotStale,
		Err:  fmt.Errorf("playwright extension snapshot: %s", message),
	}
}

func playwrightVisualSurfaces(value any) []any {
	raw, _ := value.([]any)
	out := []any{}
	for _, item := range raw {
		surface, ok := item.(map[string]any)
		if !ok {
			continue
		}
		box := [4]float64{}
		valid := true
		for index, key := range []string{"x", "y", "width", "height"} {
			number, ok := finiteArg(surface[key])
			box[index], valid = number, valid && ok
		}
		kind, _ := surface["kind"].(string)
		if !valid || kind == "" || len(out) >= 20 {
			continue
		}
		out = append(out, map[string]any{"kind": kind, "box": []any{box[0], box[1], box[2], box[3]}})
	}
	return out
}
