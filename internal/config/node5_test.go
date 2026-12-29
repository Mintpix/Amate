package config

import (
	"strings"
	"testing"
)

func TestProxyValidationAndPersistence(t *testing.T) {
	for _, tc := range []struct {
		mode, raw string
		wantMode  string
		wantURL   string
		wantErr   bool
	}{
		{"system", "http://ignored:1", "system", "", false},
		{"", "", "system", "", false},
		{"none", "http://ignored:1", "none", "", false},
		{"manual", " http://127.0.0.1:8080 ", "manual", "http://127.0.0.1:8080", false},
		{"manual", "socks5://localhost:1080", "manual", "socks5://localhost:1080", false},
		{"manual", "https://proxy.local:8443", "manual", "https://proxy.local:8443", false},
		{"manual", "", "manual", "", true},
		{"manual", "ftp://user:secret@host", "manual", "", true},
		{"manual", "http://user:secret@host:8080", "manual", "", true},
		{"manual", "http://host:8080/path", "manual", "", true},
		{"manual", "http://host:8080?q=1", "manual", "", true},
		{"manual", "http://host:8080\nX: y", "manual", "", true},
	} {
		mode, gotURL, err := ValidateProxy(tc.mode, tc.raw)
		if (err != nil) != tc.wantErr {
			t.Errorf("ValidateProxy(%q,%q) err=%v wantErr=%v", tc.mode, tc.raw, err, tc.wantErr)
			continue
		}
		if err != nil {
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("error leaked credential: %v", err)
			}
			continue
		}
		if mode != tc.wantMode || gotURL != tc.wantURL {
			t.Errorf("ValidateProxy(%q,%q)=(%q,%q), want (%q,%q)", tc.mode, tc.raw, mode, gotURL, tc.wantMode, tc.wantURL)
		}
	}

	path := t.TempDir() + "/config.json"
	st := OpenPath(path)
	if err := st.SetProxy("manual", "socks5://127.0.0.1:1080"); err != nil {
		t.Fatal(err)
	}
	mode, u := OpenPath(path).Proxy()
	if mode != "manual" || u != "socks5://127.0.0.1:1080" {
		t.Fatalf("persisted proxy = %q %q", mode, u)
	}
	if err := st.SetProxy("manual", "ftp://secret@proxy"); err == nil {
		t.Fatal("expected invalid proxy rejection")
	}
	if mode, u := st.Proxy(); mode != "manual" || u != "socks5://127.0.0.1:1080" {
		t.Fatalf("invalid save changed proxy: %q %q", mode, u)
	}
}

func TestSSHMetadataIsolationAndDiscoveryReplay(t *testing.T) {
	path := t.TempDir() + "/config.json"
	st := OpenPath(path)
	rec := SSHHostRecord{Alias: "devbox", HostName: "192.168.1.20", User: "alice", Port: "2222", Source: "ssh-config"}
	if err := st.AddSSHHost(rec); err != nil {
		t.Fatal(err)
	}
	if got := OpenPath(path).SSHHosts(); len(got) != 1 || got[0] != rec {
		t.Fatalf("ssh hosts = %#v", got)
	}
	host, err := st.UpsertAndActivate(HostConfig{Name: "devbox", URL: "http://192.168.1.20:7777", Token: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetHostDiscovery(host.ID, &rec); err != nil {
		t.Fatal(err)
	}
	reloaded := OpenPath(path)
	hosts := reloaded.Hosts()
	if len(hosts) != 1 || hosts[0].URL != "http://192.168.1.20:7777" || hosts[0].LastDiscovery == nil || hosts[0].LastDiscovery.Alias != "devbox" {
		t.Fatalf("hosts = %#v", hosts)
	}
	if len(reloaded.SSHHosts()) != 1 {
		t.Fatalf("discovery list lost: %#v", reloaded.SSHHosts())
	}
}

func TestPrivacyDefaultsAppliedOnceAndResetPreservesData(t *testing.T) {
	path := t.TempDir() + "/config.json"
	st := OpenPath(path)
	if err := st.ApplyInitialPrivacyDefaults(); err != nil {
		t.Fatal(err)
	}
	if !st.AppLockEnabled() || !st.PrivacyOnBackground() {
		t.Fatal("mobile privacy defaults not applied")
	}
	if err := st.SetAppLockEnabled(false); err != nil {
		t.Fatal(err)
	}
	if err := st.ApplyInitialPrivacyDefaults(); err != nil {
		t.Fatal(err)
	}
	if st.AppLockEnabled() {
		t.Fatal("privacy defaults reapplied over explicit user setting")
	}
	_ = st.AddSSHHost(SSHHostRecord{Alias: "box"})
	if err := st.SetKeepAwake(true); err != nil {
		t.Fatal(err)
	}
	if err := st.ResetPreferences(); err != nil {
		t.Fatal(err)
	}
	if st.PrivacyOnBackground() || st.AppLockEnabled() || st.KeepAwake() || len(st.SSHHosts()) != 1 {
		t.Fatalf("reset preferences state: privacy=%v lock=%v keep=%v ssh=%d", st.PrivacyOnBackground(), st.AppLockEnabled(), st.KeepAwake(), len(st.SSHHosts()))
	}
	// The mobile default marker survives reset, so explicit choices stay off.
	if err := st.ApplyInitialPrivacyDefaults(); err != nil {
		t.Fatal(err)
	}
	if st.AppLockEnabled() || st.PrivacyOnBackground() {
		t.Fatal("privacy defaults must not reapply after reset")
	}
}
