package browser

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Chiiz0/SparkClaw/services/gateway/internal/app"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/toolhub/core"
	"github.com/Chiiz0/SparkClaw/services/gateway/internal/websearch"
)

const browserPublicTargetRedirectLimit = 5

func (h hub) identifyPublicBrowserTarget(ctx context.Context, _ map[string]any, sessionID, runID string) (core.Result, error) {
	searchCall, output, ok, storeErr := h.latestStructuredWebSearch(ctx, sessionID, runID)
	if storeErr != nil {
		return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetProviderUnavailable, Err: errors.New("Info target evidence is temporarily unavailable")}
	}
	if !ok {
		return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetProviderUnavailable, Err: errors.New("Info target identification has no completed structured web.search outcome")}
	}
	infoResult, err := websearch.DecodeResult(output)
	if err != nil {
		return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetProviderUnavailable, Err: errors.New("Info target identification returned an invalid aggregate result")}
	}
	frozenQuery := strings.TrimSpace(browserAutomationStringValue(searchCall.Arguments["query"]))
	sources, err := websearch.OrderedInfoBrowserSources(infoResult, frozenQuery)
	if err != nil {
		return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetProviderUnavailable, Err: errors.New("Info target identification aggregate failed validation")}
	}
	if len(sources) == 0 {
		return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetNotFound, Err: errors.New("Info target identification returned no structured result URLs")}
	}

	selection, unsafeCount, selected := selectInfoPublicBrowserTarget(ctx, sources, validatePublicBrowserTarget)
	if selected {
		ownerTarget, surface, storeErr := h.browserPublicTargetContext(ctx, runID)
		if storeErr != nil {
			return core.Result{}, &app.CodedToolError{Code: app.ToolErrorPublicTargetProviderUnavailable, Err: errors.New("browser target workflow context is temporarily unavailable")}
		}
		resultCollection := "sources"
		if infoResult.Legacy() {
			resultCollection = "results"
		}
		return core.Result{Output: map[string]any{
			"status":                  "resolved",
			"evidence_id":             app.NewID("browser_target"),
			"resolution_source":       "info_search",
			"owner_target_phrase":     ownerTarget,
			"requested_surface_kind":  surface,
			"info_request_id":         strings.TrimSpace(infoResult.RequestID),
			"info_result_index":       selection.Index,
			"info_source_id":          selection.SourceID,
			"source_result_ref":       fmt.Sprintf("%s:%s:%d", searchCall.ID, resultCollection, selection.Index),
			"canonical_entry_url":     normalizePublicTargetURL(selection.RawURL),
			"normalized_final_url":    selection.FinalURL,
			"observed_redirect_chain": selection.Redirects,
			"safety_gate_status":      "passed",
			"created_at":              time.Now().UTC().Format(time.RFC3339Nano),
			"untrusted":               true,
		}}, nil
	}
	code := app.ToolErrorPublicTargetNotFound
	message := "Info target identification returned no usable structured result URLs"
	if unsafeCount > 0 {
		code = app.ToolErrorPublicTargetUnsafe
		message = "all structured Info target URLs failed public HTTPS safety validation"
	}
	return core.Result{}, &app.CodedToolError{Code: code, Err: errors.New(message)}
}

type infoPublicBrowserTargetSelection struct {
	Index     int
	SourceID  string
	RawURL    string
	FinalURL  string
	Redirects []string
}

func selectInfoPublicBrowserTarget(
	ctx context.Context,
	sources []websearch.InfoBrowserSource,
	validate func(context.Context, string) (string, []string, error),
) (infoPublicBrowserTargetSelection, int, bool) {
	unsafeCount := 0
	for _, source := range sources {
		if !source.Linkable {
			continue
		}
		rawURL := strings.TrimSpace(source.URL)
		finalURL, redirects, err := validate(ctx, rawURL)
		if err != nil {
			unsafeCount++
			continue
		}
		return infoPublicBrowserTargetSelection{Index: source.Index, SourceID: source.ID, RawURL: rawURL, FinalURL: finalURL, Redirects: redirects}, unsafeCount, true
	}
	return infoPublicBrowserTargetSelection{}, unsafeCount, false
}

func (h hub) latestStructuredWebSearch(ctx context.Context, sessionID, runID string) (app.ToolCall, map[string]any, bool, error) {
	calls, err := h.Repository().ListToolCalls(ctx, sessionID)
	if err != nil {
		return app.ToolCall{}, nil, false, err
	}
	for index := len(calls) - 1; index >= 0; index-- {
		call := calls[index]
		if call.RunID != runID || call.Tool != "web.search" || (call.Status != app.ToolCallStatusCompleted && call.Status != app.ToolCallStatusCompletedAfterApproval) {
			continue
		}
		output, ok := browserInteractionMap(call.Result)
		if ok {
			return call, output, true, nil
		}
	}
	return app.ToolCall{}, nil, false, nil
}

func (h hub) browserPublicTargetContext(ctx context.Context, runID string) (string, string, error) {
	run, ok, err := h.Repository().GetRun(ctx, runID)
	if err != nil {
		return "", "", err
	}
	if !ok || run.Workflow == nil {
		return "", "official_home", nil
	}
	surface := "official_home"
	switch run.Workflow.Plan.ProfileID {
	case app.WorkflowBrowserPageRead:
		surface = "product_page"
	}
	return strings.TrimSpace(run.Workflow.Route.Slots.TargetRef), surface, nil
}

// CheckSuggestedPublicBrowserURL applies the public HTTPS boundary to an
// address supplied by a model. Only a navigation request may fetch the page.
func CheckSuggestedPublicBrowserURL(ctx context.Context, rawURL string, navigation bool) (string, error) {
	if navigation {
		finalURL, _, err := validatePublicBrowserTarget(ctx, rawURL)
		return finalURL, err
	}
	parsed, err := validatePublicHTTPSURL(ctx, rawURL)
	if err != nil {
		return "", err
	}
	return parsed.String(), nil
}

func validatePublicBrowserTarget(ctx context.Context, rawURL string) (string, []string, error) {
	parsed, err := validatePublicHTTPSURL(ctx, rawURL)
	if err != nil {
		return "", nil, err
	}
	redirects := []string{}
	client := &http.Client{
		Timeout: 8 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > browserPublicTargetRedirectLimit {
				return errors.New("public target redirect limit exceeded")
			}
			if _, err := validatePublicHTTPSURL(req.Context(), req.URL.String()); err != nil {
				return err
			}
			redirects = append(redirects, normalizePublicTargetURL(req.URL.String()))
			return nil
		},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return "", nil, err
	}
	request.Header.Set("Range", "bytes=0-0")
	request.Header.Set("User-Agent", browserReadUserAgent)
	response, err := client.Do(request)
	if err != nil {
		return "", nil, err
	}
	_, _ = io.CopyN(io.Discard, response.Body, 1)
	_ = response.Body.Close()
	if _, err := validatePublicHTTPSURL(ctx, response.Request.URL.String()); err != nil {
		return "", nil, err
	}
	return normalizePublicTargetURL(response.Request.URL.String()), redirects, nil
}

func validatePublicHTTPSURL(ctx context.Context, rawURL string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Hostname() == "" || parsed.User != nil {
		return nil, errors.New("public browser target must be an HTTPS URL without userinfo")
	}
	host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
	if host == "localhost" || host == "0.0.0.0" {
		return nil, errors.New("public browser target host is local")
	}
	if ip := net.ParseIP(host); ip != nil {
		if blockedPublicTargetIP(ip) {
			return nil, errors.New("public browser target IP is not public")
		}
		return parsed, nil
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil || len(addresses) == 0 {
		return nil, errors.New("public browser target DNS resolution failed")
	}
	for _, address := range addresses {
		if blockedPublicTargetIP(address.IP) {
			return nil, errors.New("public browser target DNS resolved to a non-public IP")
		}
	}
	return parsed, nil
}

func blockedPublicTargetIP(ip net.IP) bool {
	return blockedIP(ip) || ip.IsMulticast()
}

func normalizePublicTargetURL(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	parsed.Fragment = ""
	return parsed.String()
}
