package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"amate/internal/protocol"
)

func TestClientHostInfoAndFSDirs(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Errorf("missing auth on %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/host/info":
			json.NewEncoder(w).Encode(protocol.HostInfo{
				OS: "linux", Arch: "amd64", HomeDir: "/home/u", DefaultRoot: "/home/u",
				PiPath: "/usr/bin/pi", PiFound: true, AgyPath: "/usr/bin/agy", AgyFound: true,
			})
		case "/api/v1/fs/dirs":
			if got := r.URL.Query().Get("path"); got != "/home/u/my project" {
				t.Errorf("path query = %q", got)
			}
			json.NewEncoder(w).Encode(protocol.FSDirsResponse{
				Path: "/home/u/my project", Parent: "/home/u",
				Entries: []protocol.DirEntry{{Name: "repo", Path: "/home/u/my project/repo", IsGit: true}},
				Roots:   []protocol.DirRoot{{Name: "Home", Path: "/home/u"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ts.Close()

	c := New(ts.URL, "tok")
	info, err := c.HostInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if info.OS != "linux" || !info.PiFound || !info.AgyFound {
		t.Fatalf("host info: %+v", info)
	}
	dirs, err := c.FSDirs(context.Background(), "/home/u/my project")
	if err != nil {
		t.Fatal(err)
	}
	if dirs.Path != "/home/u/my project" || len(dirs.Entries) != 1 || !dirs.Entries[0].IsGit {
		t.Fatalf("fs dirs: %+v", dirs)
	}
}
