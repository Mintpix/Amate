package ui

import (
	"context"
	"sync"
	"testing"
	"time"

	"amate/internal/protocol"

	"github.com/egoist/mygo/ui"
)

type node4RunConfigBackend struct {
	Backend
	mu      sync.Mutex
	configs []protocol.RunConfig
	calls   []protocol.RunConfigRunRequest
	runFn   func(ctx context.Context, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error)
	started chan struct{}
}

func (b *node4RunConfigBackend) RunConfigs(_ context.Context, _ string) (protocol.RunConfigsResponse, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return protocol.RunConfigsResponse{RepoRoot: "/repo", Configs: append([]protocol.RunConfig(nil), b.configs...)}, nil
}

func (b *node4RunConfigBackend) RunConfigRun(ctx context.Context, _ string, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error) {
	b.mu.Lock()
	b.calls = append(b.calls, req)
	if req.Trust && req.Approve {
		for i := range b.configs {
			if b.configs[i].Source == req.Source && b.configs[i].ID == req.ID && b.configs[i].Fingerprint == req.Fingerprint {
				b.configs[i].Trusted = true
			}
		}
	}
	fn := b.runFn
	if b.started != nil {
		select {
		case b.started <- struct{}{}:
		default:
		}
	}
	b.mu.Unlock()
	if fn != nil {
		return fn(ctx, req)
	}
	return protocol.RunConfigRunResult{
		Source: req.Source, ID: req.ID, Command: "go test ./...", Cwd: "/repo",
		Output: "build ok\n", ExitCode: 0,
	}, nil
}

func (b *node4RunConfigBackend) requests() []protocol.RunConfigRunRequest {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]protocol.RunConfigRunRequest(nil), b.calls...)
}

func runConfigTestApp(t *testing.T, backend *node4RunConfigBackend) (*App, *ThreadView) {
	t.Helper()
	app := NewApp()
	app.SetBackend(backend)
	app.async = true
	app.started = true
	app.newWorkCtx()
	t.Cleanup(app.Close)
	thread := newThreadView(NewSessionThread(protocol.SessionInfo{ID: "s-run", Agent: protocol.AgentPi}))
	app.views["s-run"] = thread
	return app, thread
}

func TestNode4RunConfigsConfirmTrustAndNarrow(t *testing.T) {
	backend := &node4RunConfigBackend{configs: []protocol.RunConfig{
		{ID: "build", Name: "Build", Source: "repo", Command: "go test ./...", Cwd: ".", TimeoutSeconds: 120, Fingerprint: "fp-build"},
		{ID: "serve", Name: "Serve", Source: "local", Command: "go run .", Cwd: "web", TimeoutSeconds: 0, Fingerprint: "fp-serve", Trusted: true},
	}}
	app, thread := runConfigTestApp(t, backend)
	tt := newTester(t, func() {
		app.ctx = ui.Current()
		ui.Column().Style().Children(func() { app.runConfigsPanel(thread) })
	}, 390, 600)
	tt.Frame()
	app.loadRunConfigs(thread)
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Run configurations") && textsHave(tt, "Run Build") && textsHave(tt, "Run Serve")
	})
	for _, label := range []string{"Run configurations", "Repo", "Local", "Unapproved", "Trusted", "Run Build", "Run Serve"} {
		rectInside(t, tt, label, 390, 600)
	}
	if !textsHave(tt, "go run .") || !textsHave(tt, "go test ./...") {
		t.Fatalf("run config commands missing: %v", tt.Texts())
	}
	click(t, tt, "Run Build")
	waitUI(t, tt, func() bool { return textsHave(tt, "Confirm run configuration") })
	for _, label := range []string{"Confirm run configuration", "Source: Repo", "Command: go test ./...", "Run configuration", "Cancel"} {
		rectInside(t, tt, label, 390, 600)
	}
	click(t, tt, "Trust this configuration")
	click(t, tt, "Run configuration")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Result: build") && textsHave(tt, "build ok") && textsHave(tt, "Exit code 0")
	})
	reqs := backend.requests()
	if len(reqs) != 1 || !reqs[0].Approve || !reqs[0].Trust || reqs[0].Fingerprint != "fp-build" {
		t.Fatalf("run requests = %+v", reqs)
	}
	waitUI(t, tt, func() bool {
		backend.mu.Lock()
		defer backend.mu.Unlock()
		return backend.configs[0].Trusted
	})
	waitUI(t, tt, func() bool {
		count := 0
		for _, text := range tt.Texts() {
			if text == "Trusted" {
				count++
			}
		}
		return count == 2
	})
	if textsHave(tt, "Unapproved") {
		t.Fatalf("reloaded config still unapproved: %v", tt.Texts())
	}
}

type node4RunGitBackend struct {
	*mockBackend
	rc *node4RunConfigBackend
}

func (b *node4RunGitBackend) RunConfigs(ctx context.Context, id string) (protocol.RunConfigsResponse, error) {
	return b.rc.RunConfigs(ctx, id)
}

func (b *node4RunGitBackend) RunConfigRun(ctx context.Context, id string, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error) {
	return b.rc.RunConfigRun(ctx, id, req)
}

func TestNode4RunConfigsLoadWithGitPane(t *testing.T) {
	a, m := seedApp(t)
	rc := &node4RunConfigBackend{configs: []protocol.RunConfig{{
		ID: "build", Name: "Build", Source: "repo", Command: "go test ./...", Cwd: ".",
		TimeoutSeconds: 60, Fingerprint: "fp-build",
	}}}
	a.SetBackend(&node4RunGitBackend{mockBackend: m, rc: rc})
	tt := newTester(t, a.View, 1280, 800)
	tt.Frame()
	selectSession(t, tt, a, "s-1")
	click(t, tt, "Git")
	waitUI(t, tt, func() bool {
		return textsHave(tt, "Run configurations") && textsHave(tt, "Run Build")
	})
}

func TestNode4RunConfigsCancelAndLifecycle(t *testing.T) {
	started := make(chan struct{}, 1)
	canceled := make(chan error, 2)
	backend := &node4RunConfigBackend{
		configs: []protocol.RunConfig{{
			ID: "serve", Name: "Serve", Source: "repo", Command: "serve --dev", Cwd: ".",
			TimeoutSeconds: 60, Fingerprint: "fp-serve", Trusted: true,
		}},
		started: started,
		runFn: func(ctx context.Context, req protocol.RunConfigRunRequest) (protocol.RunConfigRunResult, error) {
			<-ctx.Done()
			canceled <- ctx.Err()
			return protocol.RunConfigRunResult{}, ctx.Err()
		},
	}
	app, thread := runConfigTestApp(t, backend)
	tt := newTester(t, func() {
		app.ctx = ui.Current()
		ui.Column().Style().Children(func() { app.runConfigsPanel(thread) })
	}, 1280, 800)
	tt.Frame()
	app.loadRunConfigs(thread)
	waitUI(t, tt, func() bool { return textsHave(tt, "Run Serve") })
	click(t, tt, "Run Serve")
	waitUI(t, tt, func() bool { return textsHave(tt, "Confirm run configuration") })
	if textsHave(tt, "Trust this configuration") {
		t.Fatal("already trusted config requested trust again")
	}
	click(t, tt, "Run configuration")
	waitUI(t, tt, func() bool { return thread.RunConfigRunningKey.Peek() == runConfigKey("repo", "serve") })
	waitUI(t, tt, func() bool { return textsHave(tt, "Cancel run") })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("run did not start")
	}
	click(t, tt, "Cancel run")
	waitUI(t, tt, func() bool { return textsHave(tt, "Run canceled") && thread.RunConfigRunningKey.Peek() == "" })
	select {
	case err := <-canceled:
		if err == nil {
			t.Fatal("canceled run returned nil context error")
		}
	case <-time.After(time.Second):
		t.Fatal("Cancel run did not cancel command context")
	}

	started = make(chan struct{}, 1)
	backend.mu.Lock()
	backend.started = started
	backend.mu.Unlock()
	click(t, tt, "Run Serve")
	waitUI(t, tt, func() bool { return textsHave(tt, "Confirm run configuration") })
	click(t, tt, "Run configuration")
	waitUI(t, tt, func() bool { return thread.RunConfigRunningKey.Peek() == runConfigKey("repo", "serve") })
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("second run did not start")
	}
	app.stopWork()
	select {
	case err := <-canceled:
		if err == nil {
			t.Fatal("stopWork returned nil context error")
		}
	case <-time.After(time.Second):
		t.Fatal("stopWork did not cancel active run configuration")
	}
	if thread.RunConfigRunningKey.Peek() != "" || app.runConfigCancel != nil || app.runConfigSession != "" {
		t.Fatalf("run state not cleared on stopWork: key=%q cancel=%v session=%q",
			thread.RunConfigRunningKey.Peek(), app.runConfigCancel != nil, app.runConfigSession)
	}
	reqs := backend.requests()
	if len(reqs) != 2 {
		t.Fatalf("run requests = %+v", reqs)
	}
	for _, req := range reqs {
		if !req.Approve || req.Trust || req.Fingerprint != "fp-serve" {
			t.Fatalf("unexpected request: %+v", req)
		}
	}
}
