// Package appupdate checks the latest public release for builds that
// cannot self-install updates (mobile, development, package-manager
// installs). Packaged desktop builds use the signed in-app updater.
package appupdate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const latestReleaseURL = "https://api.github.com/repos/Mintpix/Amate/releases/latest"

// Release is a newer public release found on GitHub.
type Release struct {
	Version     string
	Notes       string
	URL         string
	PublishedAt time.Time
}

// Checker queries the GitHub latest-release endpoint and compares its
// version with the running app version.
type Checker struct {
	Client  *http.Client
	APIURL  string
	Current string
}

type githubRelease struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
}

// Check returns the newer release, or nil when the app is up to date.
func (c *Checker) Check(ctx context.Context) (*Release, error) {
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	url := c.APIURL
	if url == "" {
		url = latestReleaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Amate/"+c.Current)
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("update service returned HTTP %d: %s",
			resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("parse release: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		return nil, nil
	}
	version := strings.TrimPrefix(strings.TrimSpace(rel.TagName), "v")
	if version == "" {
		return nil, fmt.Errorf("release has no version")
	}
	if CompareVersions(version, c.Current) <= 0 {
		return nil, nil
	}
	return &Release{Version: version, Notes: rel.Body, URL: rel.HTMLURL,
		PublishedAt: rel.PublishedAt}, nil
}

// CompareVersions compares dotted numeric release versions after
// stripping a leading v and any pre-release/build suffix. It returns
// -1, 0 or 1. Unparsable segments compare as 0.
func CompareVersions(a, b string) int {
	as := versionParts(a)
	bs := versionParts(b)
	n := max(len(as), len(bs))
	for i := range n {
		var av, bv int
		if i < len(as) {
			av = as[i]
		}
		if i < len(bs) {
			bv = bs[i]
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}
	return 0
}

func versionParts(v string) []int {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	var out []int
	for part := range strings.SplitSeq(v, ".") {
		n, _ := strconv.Atoi(part)
		out = append(out, n)
	}
	return out
}
