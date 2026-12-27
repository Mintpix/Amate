//go:build !android && !ios && !windows

package daemon

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

func TestFSDirsPreservesTrailingWhitespaceUnix(t *testing.T) {
	home := canonicalHostHome(t)
	name := "trailing space "
	dir := filepath.Join(home, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ts := hostTestServer(t, "tok", "", "")
	res := decodeFSDirs(t, getWithToken(t, ts.URL+"/api/v1/fs/dirs?path="+url.QueryEscape(dir), "tok"))
	if res.Path != dir || res.Parent != home {
		t.Fatalf("trailing-space path = %+v, want path %q parent %q", res, dir, home)
	}
}
