//go:build windows

package daemon

import "testing"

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
