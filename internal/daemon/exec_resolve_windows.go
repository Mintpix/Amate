//go:build windows

package daemon

import (
	"os"
	"path/filepath"
	"strings"
)

// resolveExplicitExecutable uses a configured override verbatim (no
// trimming, quote stripping, or PATH fallback); invalid configured
// values fail.
func resolveExplicitExecutable(name, override string) resolvedExec {
	if override == "" {
		return notFoundExec(name, override, "")
	}
	// Configured overrides must be drive-letter absolute local paths:
	// relative/bare values, drive-relative forms, UNC/device namespaces
	// and extra colons are rejected instead of being resolved against
	// the daemon cwd or SearchPath.
	if !isWindowsLocalDriveAbsPath(override) {
		return notFoundExec(name, override,
			"override must be an absolute local drive path (e.g. C:\\Tools\\pi.exe): "+override)
	}
	p := filepath.Clean(override)
	if !isWindowsLocalDriveAbsPath(p) {
		return notFoundExec(name, override, "non-local Windows executable path")
	}
	if !allowedWindowsExecExt(filepath.Ext(p)) {
		return notFoundExec(name, override, "unsupported executable extension for "+p)
	}
	if !isRegularFile(p) {
		return notFoundExec(name, override, "")
	}
	return resolveWindowsFile(p)
}

func searchExecutable(name string) resolvedExec {
	return searchNamedExecutable(name, name)
}

func searchNamedExecutable(name, lookup string) resolvedExec {
	return searchWindowsPath(name, lookup, os.Getenv("PATH"), isWindowsLocalDriveAbsPath, resolveWindowsFile)
}

// windowsShimLookup resolves the trusted system cmd.exe and node.exe
// from absolute PATH entries only.
func windowsShimLookup() shimLookup {
	return shimLookup{
		Node: func() string { return searchWindowsNode() },
		Cmd:  func() string { return windowsCmdExe() },
	}
}

func searchWindowsNode() string {
	for _, rawDir := range filepath.SplitList(os.Getenv("PATH")) {
		dir, ok := cleanWindowsPathEntry(rawDir, isWindowsLocalDriveAbsPath)
		if !ok {
			continue
		}
		cand := filepath.Join(dir, "node.exe")
		if isExecutableFile(cand) {
			return cand
		}
	}
	return ""
}

// windowsCmdExe returns only the trusted SystemRoot cmd.exe; it never
// searches PATH for a replacement command processor.
func windowsCmdExe() string {
	sysRoot := strings.TrimSpace(os.Getenv("SystemRoot"))
	if !isWindowsLocalDriveAbsPath(sysRoot) {
		return ""
	}
	cmd := filepath.Join(sysRoot, "System32", "cmd.exe")
	if isExecutableFile(cmd) {
		return cmd
	}
	return ""
}

func resolveWindowsFile(path string) resolvedExec {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext == ".cmd" || ext == ".bat" || ext == ".ps1" {
		data, rerr := os.ReadFile(path)
		if rerr == nil {
			return resolveWindowsShim(path, data, windowsShimLookup())
		}
		if ext == ".ps1" {
			return notFoundExec("agent", path,
				"PowerShell shim "+path+" is unreadable and PowerShell fallback is not permitted; configure the real executable path in Settings → Agents")
		}
		if err := validateWindowsShellArg(path); err != nil {
			return notFoundExec("agent", path,
				"batch shim "+path+" cannot be safely invoked via cmd.exe: "+err.Error()+"; configure the real executable path in Settings → Agents")
		}
		if cmd := windowsCmdExe(); cmd != "" {
			return resolvedExec{
				Path: path, CommandPath: cmd, CmdShim: path,
				Found: true, IsShim: true,
				Warning: "shim unreadable; safely invoking via trusted cmd.exe /d /s /c",
			}
		}
		return notFoundExec("agent", path, "batch shim "+path+" unreadable and trusted cmd.exe not found")
	}
	if !isRegularFile(path) {
		return notFoundExec("agent", path, "")
	}
	return directExec(path)
}
