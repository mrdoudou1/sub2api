package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"
)

// Studio result links may be short-lived signed CDN URLs without browser CORS.
// Use only anonymous HTTPS requests and the public-address dialer, including redirects.
var studioMediaClient = &http.Client{
	Timeout:   75 * time.Second,
	Transport: &http.Transport{DialContext: safeDialContext, DisableCompression: true, IdleConnTimeout: 30 * time.Second},
	CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) > 3 || !studioResultURL(req.URL) {
			return errors.New("invalid media redirect")
		}
		return nil
	},
}

func studioResultURL(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Hostname() != "" && (u.Port() == "" || u.Port() == "443") && !isBlockedHostname(u.Hostname())
}

// StudioRelay forwards custom keys only to the chosen public HTTPS endpoint.
var StudioRelay = &http.Client{
	Transport:     studioMediaClient.Transport,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func ValidStudioRelay(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Hostname() != "" && !isBlockedHostname(u.Hostname())
}
func ReadStudioResult(ctx context.Context, raw string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil || !studioResultURL(req.URL) {
		return nil, errors.New("invalid media URL")
	}
	res, err := studioMediaClient.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		return nil, errors.New("media unavailable")
	}
	return res.Body, nil
}
