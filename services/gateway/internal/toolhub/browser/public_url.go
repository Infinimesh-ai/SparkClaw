package browser

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const browserPublicTargetRedirectLimit = 5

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
