package sshconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMetadataOnlyConcreteHosts(t *testing.T) {
	cfg := `
# comment
Host devbox
  HostName 192.168.1.20
  User alice
  Port 2222
  IdentityFile ~/.ssh/devbox_key

Host *.example.com web?
  HostName wildcard.example.com
  User ignored

Host negated !bad
  HostName bad.example.com

Host multi alias
  HostName ignored.example.com

Match exec "true"
  HostName ignored

Include other_config

Host fresh
  HostName nas.local
  User bob
  Port = 22
`
	hosts, err := Parse(strings.NewReader(cfg), "test-config")
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(hosts) != 2 {
		t.Fatalf("hosts = %#v, want 2", hosts)
	}
	if hosts[0] != (Host{Alias: "devbox", HostName: "192.168.1.20", User: "alice", Port: "2222", Source: "test-config"}) {
		t.Fatalf("host0 = %#v", hosts[0])
	}
	if hosts[1] != (Host{Alias: "fresh", HostName: "nas.local", User: "bob", Port: "22", Source: "test-config"}) {
		t.Fatalf("host1 = %#v", hosts[1])
	}
	for _, h := range hosts {
		if strings.Contains(h.HostName, "key") || strings.Contains(h.Source, ".ssh/") {
			t.Fatalf("unexpected key metadata: %#v", h)
		}
	}
}

func TestParseInvalidPortsAndFields(t *testing.T) {
	cfg := "Host a\n HostName bad host\n User ok\n Port 99999\nHost b\n HostName valid\n Port 22x\n"
	hosts, err := Parse(strings.NewReader(cfg), "x")
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 2 {
		t.Fatalf("hosts = %#v", hosts)
	}
	if hosts[0].HostName != "" || hosts[0].Port != "" || hosts[0].User != "ok" {
		t.Fatalf("host0 = %#v", hosts[0])
	}
	if hosts[1].Port != "" || hosts[1].HostName != "valid" {
		t.Fatalf("host1 = %#v", hosts[1])
	}
}

func TestParseFileSkipsDotPathsAndBoundsSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config")
	if err := os.WriteFile(path, []byte("Host box\n HostName 10.0.0.2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	hosts, err := ParseFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(hosts) != 1 || hosts[0].Alias != "box" {
		t.Fatalf("hosts = %#v", hosts)
	}
	if _, err := ParseFile(dir + string(os.PathSeparator) + "." + string(os.PathSeparator) + "config"); err == nil {
		t.Fatal("expected dot path rejection")
	}
	big := filepath.Join(dir, "big")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", maxFileBytes+10)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ParseFile(big); err == nil {
		t.Fatal("expected size error above 256 KiB")
	}
	if _, err := ParseFile(dir); err == nil {
		t.Fatal("expected non-regular file rejection")
	}
}
