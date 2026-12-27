//go:build !android && !ios

package daemon

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, mode); err != nil {
		t.Fatal(err)
	}
}

func assertPrefixArgs(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("prefix=%q want=%q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("prefix=%q want=%q", got, want)
		}
	}
}

func testLocalAbsPath(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	return !strings.HasPrefix(p, "//") && !strings.HasPrefix(p, `\\`) &&
		!strings.HasPrefix(p, `\??\`)
}

// Real npm-style pi.cmd wrapper: contains a decoy .exe in a comment and
// conditional probes; only the final forwarding line is an invocation.
func npmCmdShim(scriptRel string) string {
	return `@ECHO off
GOTO start
:find_dp0
SET dp0=%~dp0
EXIT /b
:start
SETLOCAL
CALL :find_dp0

REM "%~dp0\decoy.exe" %*
IF EXIST "%dp0%\decoy.exe" (
  SET "_unused=%dp0%\decoy.exe"
)

IF EXIST "%dp0%\node.exe" (
  SET "_prog=%dp0%\node.exe"
) ELSE (
  SET "_prog=node"
  SET PATHEXT=%PATHEXT:;.JS;=;%
)

endLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & "%_prog%" "%dp0%\` + scriptRel + `" --flag --url=https://example.com/a//b %*
`
}

func TestResolveWindowsShimNpmAdjacentNodeAndDecoy(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "pi", "dist", "cli.js")
	writeTestFile(t, script, []byte("console.log('pi')\n"), 0o644)
	decoy := filepath.Join(dir, "decoy.exe")
	writeTestFile(t, decoy, []byte("decoy"), 0o755)
	// Adjacent node.exe must win over PATH node; decoy must be ignored.
	adjacent := filepath.Join(dir, "node.exe")
	writeTestFile(t, adjacent, []byte("node"), 0o755)
	pathNode := filepath.Join(t.TempDir(), "node.exe")
	writeTestFile(t, pathNode, []byte("node"), 0o755)

	shim := filepath.Join(dir, "pi.cmd")
	res := resolveWindowsShim(shim, []byte(npmCmdShim("node_modules\\pi\\dist\\cli.js")), shimLookup{
		Node: func() string { return pathNode },
		Cmd:  func() string { return "/bin/sh" },
	})
	if !res.Found || !res.IsShim || !res.ShimResolved || res.CommandPath != adjacent {
		t.Fatalf("expected adjacent node %q, got %+v", adjacent, res)
	}
	assertPrefixArgs(t, res.PrefixArgs, []string{script, "--flag", "--url=https://example.com/a//b"})
	if res.CommandPath == decoy {
		t.Fatal("decoy exe must never be selected")
	}
}

func TestResolveWindowsShimNpmPathNode(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "pi", "dist", "cli.js")
	writeTestFile(t, script, []byte("console.log('pi')\n"), 0o644)
	pathNode := filepath.Join(t.TempDir(), "node.exe")
	writeTestFile(t, pathNode, []byte("node"), 0o755)
	shim := filepath.Join(dir, "pi.cmd")
	res := resolveWindowsShim(shim, []byte(npmCmdShim("node_modules\\pi\\dist\\cli.js")), shimLookup{
		Node: func() string { return pathNode },
		Cmd:  func() string { return "/bin/sh" },
	})
	if !res.Found || !res.ShimResolved || res.CommandPath != pathNode {
		t.Fatalf("expected PATH node %q, got %+v", pathNode, res)
	}
}

func TestResolveWindowsShimDirectExeNoSlashAndArgs(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir with spaces")
	target := filepath.Join(dir, "pi-target.exe")
	writeTestFile(t, target, []byte("exe"), 0o755)
	decoy := filepath.Join(dir, "decoy.exe")
	writeTestFile(t, decoy, []byte("decoy"), 0o755)
	shim := filepath.Join(dir, "pi.cmd")
	content := "@echo off\r\nREM \"%~dp0\\decoy.exe\" %*\r\n" +
		"\"%~dp0pi-target.exe\" --url=https://example.com/a//b --path=foo/../bar//baz run --flag %*\r\n"
	res := resolveWindowsShim(shim, []byte(content), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || !res.ShimResolved || res.CommandPath != target {
		t.Fatalf("res=%+v want %s", res, target)
	}
	assertPrefixArgs(t, res.PrefixArgs, []string{
		"--url=https://example.com/a//b",
		"--path=foo/../bar//baz",
		"run",
		"--flag",
	})
}

func TestResolveWindowsShimPS1BasedirAndPSScriptRoot(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "node_modules", "pi", "dist", "cli.js")
	writeTestFile(t, script, []byte("console.log('pi')\n"), 0o644)
	adjacent := filepath.Join(dir, "node.exe")
	writeTestFile(t, adjacent, []byte("node"), 0o755)
	shim := filepath.Join(dir, "pi.ps1")
	content := `#!/usr/bin/env pwsh
$basedir=Split-Path $MyInvocation.MyCommand.Definition -Parent
$exe=".exe"
if ($MyInvocation.ExpectingInput) {
  $input | & "$basedir/node$exe"  "$basedir/node_modules/pi/dist/cli.js" $args
} else {
  & "$basedir/node$exe"  "$basedir/node_modules/pi/dist/cli.js" $args
}
`
	res := resolveWindowsShim(shim, []byte(content), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || !res.ShimResolved || res.CommandPath != adjacent {
		t.Fatalf("ps1 basedir res=%+v", res)
	}
	assertPrefixArgs(t, res.PrefixArgs, []string{script})

	target := filepath.Join(dir, "bin", "pi.exe")
	writeTestFile(t, target, []byte("exe"), 0o755)
	psShim := filepath.Join(dir, "direct.ps1")
	direct := "& \"$PSScriptRoot/bin/pi.exe\" run $args\n"
	res = resolveWindowsShim(psShim, []byte(direct), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || !res.ShimResolved || res.CommandPath != target {
		t.Fatalf("ps1 PSScriptRoot res=%+v want %s", res, target)
	}
	assertPrefixArgs(t, res.PrefixArgs, []string{"run"})
	res = resolveWindowsShim(psShim, []byte("& \"$PSScriptRoot/bin/pi.exe\" run @args\n"), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || !res.ShimResolved || res.CommandPath != target {
		t.Fatalf("ps1 @args res=%+v want %s", res, target)
	}
	assertPrefixArgs(t, res.PrefixArgs, []string{"run"})
}

func TestResolveWindowsShimMissingTargetFallsBackSafely(t *testing.T) {
	dir := t.TempDir()
	// Decoy exists but is only in a comment; missing target must not
	// be replaced by the decoy.
	writeTestFile(t, filepath.Join(dir, "decoy.exe"), []byte("decoy"), 0o755)
	shim := filepath.Join(dir, "pi.cmd")
	content := "REM \"%~dp0\\decoy.exe\" %*\r\n\"%~dp0\\missing.exe\" %*\r\n"
	res := resolveWindowsShim(shim, []byte(content), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || !res.IsShim || res.ShimResolved {
		t.Fatalf("missing target should fall back to cmd wrapper: %+v", res)
	}
	if res.CommandPath != "/bin/sh" || res.CmdShim != shim {
		t.Fatalf("unsafe fallback target: %+v", res)
	}
	if res.Warning == "" || strings.Contains(strings.ToLower(res.Warning), "bypass") {
		t.Fatalf("fallback warning: %q", res.Warning)
	}

	// Unresolved PowerShell shims must fail explicitly, never execute
	// with ExecutionPolicy Bypass.
	psShim := filepath.Join(dir, "pi.ps1")
	res = resolveWindowsShim(psShim, []byte("Write-Host hi\n"), shimLookup{})
	if res.Found {
		t.Fatalf("unresolved ps1 must not resolve: %+v", res)
	}
	if !strings.Contains(res.Warning, "configure the real executable path") {
		t.Fatalf("ps1 warning: %q", res.Warning)
	}
	if strings.Contains(strings.ToLower(res.Warning), "bypass") {
		t.Fatalf("ps1 fallback must not use ExecutionPolicy Bypass: %q", res.Warning)
	}
}

func TestResolveWindowsShimRejectsRelativeTargets(t *testing.T) {
	daemonDir := t.TempDir()
	writeTestFile(t, filepath.Join(daemonDir, "tools", "pi.exe"), []byte("exe"), 0o755)
	writeTestFile(t, filepath.Join(daemonDir, "cli.js"), []byte("js"), 0o644)
	t.Chdir(daemonDir)

	shimDir := t.TempDir()
	writeTestFile(t, filepath.Join(shimDir, "node.exe"), []byte("node"), 0o755)
	writeTestFile(t, filepath.Join(shimDir, "cli.js"), []byte("js"), 0o644)
	look := shimLookup{Cmd: func() string { return "/bin/sh" }}

	// Relative .exe target exists under daemon cwd but must not resolve.
	shim := filepath.Join(shimDir, "rel.cmd")
	res := resolveWindowsShim(shim, []byte("\"tools/pi.exe\" %*\r\n"), look)
	if !res.Found || res.ShimResolved || res.CmdShim != shim {
		t.Fatalf("relative exe target must fall back, not resolve: %+v", res)
	}
	// Relative node entry script must not resolve against daemon cwd.
	shim = filepath.Join(shimDir, "reljs.cmd")
	res = resolveWindowsShim(shim, []byte("\"%~dp0\\node.exe\" \"cli.js\" %*\r\n"), look)
	if !res.Found || res.ShimResolved || res.CmdShim != shim {
		t.Fatalf("relative node script must fall back, not resolve: %+v", res)
	}
	// Explicit ./node.exe is relative and must not be normalized into a
	// bare node.exe PATH/adjacent lookup, even with a valid absolute
	// entry script.
	shim = filepath.Join(shimDir, "reldot.cmd")
	content := "\"./node.exe\" \"" + filepath.Join(shimDir, "cli.js") + "\" %*\r\n"
	res = resolveWindowsShim(shim, []byte(content), look)
	if !res.Found || res.ShimResolved || res.CmdShim != shim {
		t.Fatalf("./node.exe must not resolve as bare node: %+v", res)
	}
}

func TestResolveWindowsShimNodeRequiresEntryScript(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "node.exe"), []byte("node"), 0o755)
	writeTestFile(t, filepath.Join(dir, "later.js"), []byte("js"), 0o644)
	shim := filepath.Join(dir, "pi.cmd")
	content := "\"%~dp0\\node.exe\" \"%~dp0\\missing-entry.js\" \"%~dp0\\later.js\" %*\r\n"
	res := resolveWindowsShim(shim, []byte(content), shimLookup{Cmd: func() string { return "/bin/sh" }})
	if !res.Found || res.ShimResolved || res.CmdShim != shim {
		t.Fatalf("missing entry script with later existing JS must not resolve: %+v", res)
	}
}

func TestResolveWindowsShimRejectsPartialOrMisorderedForwarding(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "pi.exe")
	writeTestFile(t, target, []byte("exe"), 0o755)
	look := shimLookup{Cmd: func() string { return "/bin/sh" }}
	for _, content := range []string{
		"\"%~dp0\\pi.exe\" %1\r\n",
		"\"%~dp0\\pi.exe\" %* --fixed\r\n",
		"\"%~dp0\\pi.exe\" %* %*\r\n",
	} {
		shim := filepath.Join(dir, "pi.cmd")
		res := resolveWindowsShim(shim, []byte(content), look)
		if !res.Found || res.ShimResolved || res.CmdShim != shim {
			t.Fatalf("content %q must fall back: %+v", content, res)
		}
	}
	psShim := filepath.Join(dir, "pi.ps1")
	for _, content := range []string{
		"& \"$PSScriptRoot/pi.exe\" $input\n",
		"& \"$PSScriptRoot/pi.exe\" $args --fixed\n",
	} {
		res := resolveWindowsShim(psShim, []byte(content), look)
		if res.Found || !strings.Contains(res.Warning, "configure the real executable path") {
			t.Fatalf("ps1 content %q must fail unresolved: %+v", content, res)
		}
	}
}

func TestResolveAgentExecutableOverrideAndEnv(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix PATH/env resolver semantics")
	}
	exe := filepath.Join(t.TempDir(), "fake-pi.exe")
	writeTestFile(t, exe, []byte("bin"), 0o755)
	t.Setenv("AMATE_PI_BIN", exe)
	res := resolveAgentExecutable("pi", "")
	if !res.Found || res.CommandPath != exe || res.IsShim {
		t.Fatalf("env override res=%+v", res)
	}
	// Explicit option takes precedence over environment.
	other := filepath.Join(t.TempDir(), "other-pi.exe")
	writeTestFile(t, other, []byte("bin"), 0o755)
	res = resolveAgentExecutable("pi", other)
	if !res.Found || res.CommandPath != other {
		t.Fatalf("explicit override res=%+v", res)
	}
	// A non-executable regular file is not a valid override and must
	// not fall back to PATH/another program.
	t.Setenv("PATH", filepath.Dir(exe)+string(os.PathListSeparator)+os.Getenv("PATH"))
	nonExec := filepath.Join(t.TempDir(), "pi-not-exec")
	writeTestFile(t, nonExec, []byte("bin"), 0o644)
	res = resolveAgentExecutable("pi", nonExec)
	if res.Found || res.Warning == "" {
		t.Fatalf("non-executable override must fail without fallback: %+v", res)
	}
	missing := filepath.Join(t.TempDir(), "missing-pi")
	res = resolveAgentExecutable("pi", missing)
	if res.Found || res.Warning == "" || !strings.Contains(res.Warning, "not found") {
		t.Fatalf("missing override res=%+v", res)
	}
	// A bare configured override is not treated as a PATH lookup and
	// must not fall back to an executable found on PATH.
	t.Chdir(t.TempDir())
	res = resolveAgentExecutable("pi", "pi")
	if res.Found {
		t.Fatalf("bare override must not resolve via PATH fallback: %+v", res)
	}
}

func TestBuildWindowsCmdShimCommandLine(t *testing.T) {
	line, err := buildWindowsCmdShimCommandLine(
		`C:\Windows\System32\cmd.exe`,
		`C:\My Tools\pi.cmd`,
		[]string{"--mode", "rpc", "a b", "x&y|z<q>", ""},
	)
	if err != nil {
		t.Fatal(err)
	}
	want := `"C:\Windows\System32\cmd.exe" /d /s /c ""C:\My Tools\pi.cmd" "--mode" "rpc" "a b" "x&y|z<q>" """`
	if line != want {
		t.Fatalf("line:\n%s\nwant:\n%s", line, want)
	}
	for _, bad := range []string{"a\"b", "a%b", "a!b", "a\nb", "a\rb", "a\x00b"} {
		if _, err := buildWindowsCmdShimCommandLine(`C:\Windows\System32\cmd.exe`, `C:\Tools\pi.cmd`, []string{bad}); err == nil {
			t.Fatalf("argument %q should be rejected", bad)
		}
	}
	if _, err := buildWindowsCmdShimCommandLine(`C:\Windows\System32\cmd.exe`, `C:\bad%path\pi.cmd`, nil); err == nil {
		t.Fatal("unsafe shim path should be rejected")
	}
}

func TestWindowsLocalDrivePathValidation(t *testing.T) {
	for _, valid := range []string{`C:\Tools`, `D:/Tools`, `c:\`, `C:/`} {
		if !isWindowsLocalDriveAbsPath(valid) {
			t.Fatalf("%q should be a valid local drive path", valid)
		}
	}
	for _, invalid := range []string{
		`\\server\share`, `//server/share`, `\\.\pipe\x`, `\\?\C:\Windows`,
		`\??\C:\Windows`, `C:relative`, `C:`, `\Tools`, `relative/path`,
		"", `C:\foo:bar`, `/tmp`,
	} {
		if isWindowsLocalDriveAbsPath(invalid) {
			t.Fatalf("%q should be rejected as non-local", invalid)
		}
	}
}

func TestSearchWindowsPathSkipsRelativeAndInvalidCandidates(t *testing.T) {
	dir1, dir2 := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(dir1, "pi.ps1"), []byte("not a safe target"), 0o644)
	writeTestFile(t, filepath.Join(dir1, "pi.txt"), []byte("bad ext"), 0o644)
	writeTestFile(t, filepath.Join(dir2, "pi.exe"), []byte("exe"), 0o755)
	// A relative PATH entry must be ignored even if it contains pi.exe.
	relDir := t.TempDir()
	writeTestFile(t, filepath.Join(relDir, "pi.exe"), []byte("relative"), 0o755)
	pathEnv := strings.Join([]string{".", "relative-bin", dir1, dir2}, string(os.PathListSeparator))
	var seen []string
	res := searchWindowsPath("pi", "pi", pathEnv, testLocalAbsPath, func(cand string) resolvedExec {
		seen = append(seen, cand)
		if strings.HasSuffix(strings.ToLower(cand), ".exe") {
			return directExec(cand)
		}
		return resolvedExec{Warning: "unresolved candidate"}
	})
	if !res.Found || res.CommandPath != filepath.Join(dir2, "pi.exe") {
		t.Fatalf("search result=%+v", res)
	}
	for _, c := range seen {
		if !filepath.IsAbs(c) || strings.Contains(c, "pi.txt") {
			t.Fatalf("relative/invalid candidate examined: %v", seen)
		}
	}
	// If an earlier invalid candidate cannot resolve, search continues.
	pathEnv = strings.Join([]string{dir1, dir2}, string(os.PathListSeparator))
	res = searchWindowsPath("pi", "pi", pathEnv, testLocalAbsPath, resDir2ExeOrWarning)
	if !res.Found || res.CommandPath != filepath.Join(dir2, "pi.exe") {
		t.Fatalf("later usable candidate was masked: %+v", res)
	}
}

func resDir2ExeOrWarning(cand string) resolvedExec {
	if strings.HasSuffix(strings.ToLower(cand), ".exe") {
		return directExec(cand)
	}
	return resolvedExec{Warning: "unresolved candidate"}
}

func TestSearchWindowsPathPrefersResolvedOverFallback(t *testing.T) {
	dirExe := t.TempDir()
	writeTestFile(t, filepath.Join(dirExe, "pi.exe"), []byte("exe"), 0o755)
	dirCmd := t.TempDir()
	writeTestFile(t, filepath.Join(dirCmd, "pi.cmd"), []byte("unresolved"), 0o644)
	resolve := func(cand string) resolvedExec {
		switch {
		case strings.HasSuffix(strings.ToLower(cand), ".exe"):
			return directExec(cand)
		case strings.HasSuffix(strings.ToLower(cand), ".cmd"):
			return resolvedExec{CommandPath: "/bin/sh", CmdShim: cand, Found: true, IsShim: true, Warning: "fallback"}
		}
		return resolvedExec{}
	}
	// A shell-wrapper fallback in an earlier directory must not mask a
	// directly resolved executable in a later directory.
	pathEnv := strings.Join([]string{dirCmd, dirExe}, string(os.PathListSeparator))
	res := searchWindowsPath("pi", "pi", pathEnv, testLocalAbsPath, resolve)
	if !res.Found || res.ShimResolved || res.CommandPath != filepath.Join(dirExe, "pi.exe") {
		t.Fatalf("shell fallback masked later executable: %+v", res)
	}
	// If only the wrapper exists, it is returned after trying all dirs.
	res = searchWindowsPath("pi", "pi", dirCmd, testLocalAbsPath, resolve)
	if !res.Found || res.ShimResolved || res.CmdShim != filepath.Join(dirCmd, "pi.cmd") {
		t.Fatalf("safe fallback should be returned when alone: %+v", res)
	}
}
