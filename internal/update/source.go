package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	repo = "masteradmin-ch/blackup"
	// userAgent tells GitHub nothing about this device.
	userAgent     = "blackup"
	latestTimeout = 15 * time.Second
	latestMax     = 1 << 20
)

// Source is where releases come from.
type Source struct {
	// APIURL answers with the latest release (GitHub's JSON), BaseURL has
	// the files at <tag>/<name>.
	APIURL, BaseURL string
	HTTP            *http.Client
}

// DefaultSource is GitHub. A test instance (BLACKUP_HOME) may name another
// one in BLACKUP_UPDATE_URL; without BLACKUP_HOME that is ignored, so that a
// stray variable cannot redirect a real installation.
func DefaultSource(getenv func(string) string) Source {
	s := Source{
		APIURL:  "https://api.github.com/repos/" + repo + "/releases/latest",
		BaseURL: "https://github.com/" + repo + "/releases/download",
		HTTP:    &http.Client{CheckRedirect: noDowngrade},
	}
	if u := getenv("BLACKUP_UPDATE_URL"); u != "" && getenv("BLACKUP_HOME") != "" {
		u = strings.TrimSuffix(u, "/")
		s.APIURL, s.BaseURL = u+"/latest", u+"/download"
	}
	return s
}

func (s Source) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := s.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s answered with status %d", req.URL.Host, resp.StatusCode)
	}
	return resp, nil
}

// Latest asks for the tag of the latest release.
func (s Source) Latest(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()
	resp, err := s.get(ctx, s.APIURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, latestMax+1))
	if err != nil {
		return "", err
	}
	if len(b) > latestMax {
		return "", errors.New("the answer about the latest release is too large")
	}
	var rel struct {
		TagName    string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(b, &rel); err != nil {
		return "", fmt.Errorf("cannot read the answer about the latest release: %w", err)
	}
	v, ok := Parse(rel.TagName)
	if !ok || rel.Draft || rel.Prerelease {
		return "", fmt.Errorf("the latest release %q is not a finished version", rel.TagName)
	}
	return v.String(), nil
}
