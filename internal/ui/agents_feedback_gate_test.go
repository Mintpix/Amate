package ui

import (
	"path/filepath"
	"testing"

	"amate/internal/config"
	"amate/internal/protocol"
)

func TestAgentsTabShowsSavedFeedback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	store := config.OpenPath(path)
	m := newMock()
	m.hostInfo = protocol.HostInfo{OS: "linux", Arch: "amd64", PiPath: "/usr/bin/pi", PiFound: true}
	a := NewApp()
	a.SetConfigStore(store)
	a.SetLocalEndpoint("http://127.0.0.1:51234", "loctok")
	a.SetEndpoint("http://127.0.0.1:7777", "tok")
	a.SetBackend(m)
	a.newWorkCtx()
	t.Cleanup(a.Close)
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	waitUI(t, tt, func() bool { return a.online.Peek() })
	called := 0
	a.SetOnAgentPathsChange(func(string, string) { called++ })
	click(t, tt, "Settings")
	click(t, tt, "Agents")
	typeInto(t, tt, "pi executable override", "/tmp/new-pi")
	typeInto(t, tt, "agy executable override", "/tmp/new-agy")
	click(t, tt, "Save agent paths")
	waitUI(t, tt, func() bool { return textsHave(tt, "Agent paths saved") })
	if called != 1 {
		t.Fatalf("runtime callback called %d times, want 1", called)
	}
	if pi, agy := store.AgentPaths(); pi != "/tmp/new-pi" || agy != "/tmp/new-agy" {
		t.Fatalf("saved agent paths = %q/%q", pi, agy)
	}
}
