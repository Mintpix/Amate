//go:build windows

package daemon

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestBuildAgentCommandWindowsCmdShimCmdLine(t *testing.T) {
	const cmdExe = `C:\Windows\System32\cmd.exe`
	const shim = `C:\Program Files\pi\pi.cmd`
	res := resolvedExec{
		Path:        shim,
		CommandPath: cmdExe,
		CmdShim:     shim,
		Found:       true,
		IsShim:      true,
	}
	cmd, err := buildAgentCommand(res, []string{"--mode", "rpc", "arg with spaces"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.Path != cmdExe {
		t.Fatalf("cmd.Path = %q want %q", cmd.Path, cmdExe)
	}
	if cmd.SysProcAttr == nil {
		t.Fatal("expected SysProcAttr with CmdLine")
	}
	want := `"C:\Windows\System32\cmd.exe" /d /s /c ""C:\Program Files\pi\pi.cmd" "--mode" "rpc" "arg with spaces""`
	if cmd.SysProcAttr.CmdLine != want {
		t.Fatalf("CmdLine:\n%s\nwant:\n%s", cmd.SysProcAttr.CmdLine, want)
	}
	if cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("cmd shim lacks CREATE_NO_WINDOW: flags=%#x", cmd.SysProcAttr.CreationFlags)
	}
	if _, err := buildAgentCommand(res, []string{"bad%arg"}); err == nil {
		t.Fatal("unsafe cmd.exe argument must be rejected")
	}

	direct := resolvedExec{
		CommandPath: `C:\Tools\pi.exe`,
		PrefixArgs:  []string{"--mode", "rpc"},
		Found:       true,
	}
	cmd, err = buildAgentCommand(direct, []string{"--flag"})
	if err != nil {
		t.Fatal(err)
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		t.Fatalf("direct command must not set CmdLine: %q", cmd.SysProcAttr.CmdLine)
	}
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("direct agent command lacks CREATE_NO_WINDOW: %+v", cmd.SysProcAttr)
	}
	wantArgs := []string{`C:\Tools\pi.exe`, "--mode", "rpc", "--flag"}
	if len(cmd.Args) != len(wantArgs) {
		t.Fatalf("args = %q want %q", cmd.Args, wantArgs)
	}
	for i := range wantArgs {
		if cmd.Args[i] != wantArgs[i] {
			t.Fatalf("args = %q want %q", cmd.Args, wantArgs)
		}
	}
}

func TestWindowsGitCommandNoConsole(t *testing.T) {
	cmd := newGitCommand(context.Background(), t.TempDir(), "status", "--short")
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Fatalf("git command lacks CREATE_NO_WINDOW: %+v", cmd.SysProcAttr)
	}
	if cmd.Dir == "" {
		t.Fatal("git command lost its working directory")
	}
}

// TestHelperNoConsoleChild reports whether it inherited a console.
func TestHelperNoConsoleChild(t *testing.T) {
	if os.Getenv("GO_AMATE_NO_CONSOLE_HELPER") != "1" {
		return
	}
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow")
	hwnd, _, _ := proc.Call()
	fmt.Printf("console=%v\n", hwnd != 0)
	os.Exit(0)
}

// A GUI-style agent launch runs the child with no console window even
// when the parent test process has one.
func TestWindowsNoConsoleAgentChild(t *testing.T) {
	res := resolvedExec{CommandPath: os.Args[0], Found: true}
	cmd, err := buildAgentCommand(res, []string{"-test.run", "^TestHelperNoConsoleChild$"})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "GO_AMATE_NO_CONSOLE_HELPER=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("helper failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "console=false") {
		t.Fatalf("child still attached to a console: %q", out)
	}
}
