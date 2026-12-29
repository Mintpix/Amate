//go:build !android && !ios

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"amate/internal/appupdate"
	"amate/internal/client"
)

type updateStatus struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	URL       string `json:"url,omitempty"`
	Notes     string `json:"notes,omitempty"`
}

// errUpdateAvailable maps the read-only update check to exit code 1 without
// printing a failure message.
var errUpdateAvailable = errors.New("update available")

// checkUpdateURL is overridden by tests to point at a local release server.
var checkUpdateURL = ""

func checkUpdate(ctx context.Context, current, apiURL string, out io.Writer) (bool, error) {
	hc, err := client.HTTPClientFor("https://api.github.com", "system", "", 10*time.Second, nil)
	if err != nil {
		return false, err
	}
	checker := &appupdate.Checker{Client: hc, APIURL: apiURL, Current: current}
	rel, err := checker.Check(ctx)
	if err != nil {
		return false, fmt.Errorf("check update: %w", err)
	}
	st := updateStatus{Current: current, Latest: current}
	if rel != nil {
		st.Latest = rel.Version
		st.Available = true
		st.URL = rel.URL
		st.Notes = rel.Notes
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(st); err != nil {
		return false, err
	}
	return st.Available, nil
}
