//go:build !android && !ios

package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"amate/internal/protocol"
)

func TestSkillEndpointsInstallAndReportStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	ts, _ := testServer(t, "tok")
	var st protocol.SkillStatus
	if code := getJSON(t, ts.URL+"/api/v1/skill/status", "tok", &st); code != http.StatusOK {
		t.Fatalf("status code = %d", code)
	}
	wantPath := filepath.Join(home, ".agents", "skills", "amate", "SKILL.md")
	if st.Status != "missing" || st.Path != wantPath {
		t.Fatalf("initial status = %+v", st)
	}
	resp, body := post(t, ts.URL+"/api/v1/skill/install", "tok", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("install status = %d body=%s", resp.StatusCode, body)
	}
	if code := getJSON(t, ts.URL+"/api/v1/skill/status", "tok", &st); code != http.StatusOK {
		t.Fatalf("status code after install = %d", code)
	}
	if st.Status != "installed" || st.Path != wantPath {
		t.Fatalf("installed status = %+v", st)
	}
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("installed file missing: %v", err)
	}
}
