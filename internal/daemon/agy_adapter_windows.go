//go:build windows

package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32                = windows.NewLazySystemDLL("kernel32.dll")
	procCreatePseudoConsole = kernel32.NewProc("CreatePseudoConsole")
	procResizePseudoConsole = kernel32.NewProc("ResizePseudoConsole")
	procClosePseudoConsole  = kernel32.NewProc("ClosePseudoConsole")
	procUpdateProcAttr      = kernel32.NewProc("UpdateProcThreadAttribute")
)

// winAgyProcess is the Windows ConPTY transport.
type winAgyProcess struct {
	hpc        uintptr
	inputWrite *os.File
	outputRead *os.File

	hpcMu        sync.Mutex
	closeInOnce  sync.Once
	closeOutOnce sync.Once

	writeMu     sync.Mutex
	win32Input  atomic.Bool
	modeProbeMu sync.Mutex
	modeProbe   []byte

	procMu   sync.Mutex
	proc     windows.Handle
	waitOnce sync.Once
	waitErr  error
}

// win32CtrlC is the ConPTY win32-input-mode key sequence for Ctrl+C:
// VK_C (67), scan code 46, UnicodeChar ETX (3), LEFT_CTRL_PRESSED (8).
const win32CtrlC = "\x1b[67;46;3;1;8;1_\x1b[67;46;3;0;8;1_"

func (p *winAgyProcess) ReadOutput(buf []byte) (int, error) {
	n, err := p.outputRead.Read(buf)
	if n > 0 && !p.win32Input.Load() {
		p.modeProbeMu.Lock()
		p.modeProbe = append(p.modeProbe, buf[:n]...)
		if bytes.Contains(p.modeProbe, []byte("\x1b[?9001h")) {
			p.win32Input.Store(true)
			p.modeProbe = nil
		} else if len(p.modeProbe) > 32 {
			p.modeProbe = append([]byte(nil), p.modeProbe[len(p.modeProbe)-32:]...)
		}
		p.modeProbeMu.Unlock()
	}
	return n, err
}

func writeAll(f *os.File, b []byte) error {
	for len(b) > 0 {
		n, err := f.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("short write to ConPTY input")
		}
		b = b[n:]
	}
	return nil
}

// WriteInput writes terminal input to the pseudoconsole. Once ConPTY
// has requested win32-input-mode (it emits CSI ?9001h at startup), ETX
// is emitted as a real Ctrl+C key sequence so cooked console programs
// receive CTRL_C_EVENT instead of a literal 0x03 byte.
func (p *winAgyProcess) WriteInput(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	if !p.win32Input.Load() || !bytes.ContainsRune(b, 0x03) {
		return writeAll(p.inputWrite, b)
	}
	for len(b) > 0 {
		i := bytes.IndexByte(b, 0x03)
		if i < 0 {
			return writeAll(p.inputWrite, b)
		}
		if i > 0 {
			if err := writeAll(p.inputWrite, b[:i]); err != nil {
				return err
			}
		}
		if err := writeAll(p.inputWrite, []byte(win32CtrlC)); err != nil {
			return err
		}
		b = b[i+1:]
	}
	return nil
}

func (p *winAgyProcess) Resize(cols, rows int) error {
	p.hpcMu.Lock()
	defer p.hpcMu.Unlock()
	if p.hpc == 0 {
		return errors.New("agy ConPTY closed")
	}
	hr, _, _ := procResizePseudoConsole.Call(p.hpc, coordValue(cols, rows))
	if int32(hr) < 0 {
		return fmt.Errorf("ResizePseudoConsole failed: HRESULT 0x%08x", uint32(hr))
	}
	return nil
}

func (p *winAgyProcess) closeInput()  { p.closeInOnce.Do(func() { _ = p.inputWrite.Close() }) }
func (p *winAgyProcess) closeOutput() { p.closeOutOnce.Do(func() { _ = p.outputRead.Close() }) }

// closeHPC serializes pseudoconsole destruction with ResizePTY and
// clears the owned handle before calling ClosePseudoConsole, so a
// concurrent resize can never touch a closed or recycled HPCON.
func (p *winAgyProcess) closeHPC() {
	p.hpcMu.Lock()
	defer p.hpcMu.Unlock()
	if p.hpc == 0 {
		return
	}
	hpc := p.hpc
	p.hpc = 0
	procClosePseudoConsole.Call(hpc)
}

func (p *winAgyProcess) CancelRead()  { p.closeOutput() }
func (p *winAgyProcess) CancelWrite() { p.closeInput() }
func (p *winAgyProcess) Close() {
	p.closeInput()
	p.closeOutput()
	p.closeHPC()
}

func (p *winAgyProcess) withProcess(fn func(windows.Handle)) {
	p.procMu.Lock()
	defer p.procMu.Unlock()
	if p.proc != 0 {
		fn(p.proc)
	}
}

func (p *winAgyProcess) Terminate() {
	p.withProcess(func(h windows.Handle) { _ = windows.TerminateProcess(h, 1) })
}

func (p *winAgyProcess) Kill() { p.Terminate() }

func (p *winAgyProcess) Wait() error {
	p.waitOnce.Do(func() {
		p.procMu.Lock()
		h := p.proc
		p.procMu.Unlock()
		if h == 0 {
			p.waitErr = errors.New("agy process not started")
			return
		}
		if _, err := windows.WaitForSingleObject(h, windows.INFINITE); err != nil {
			p.waitErr = err
		} else {
			var code uint32
			if err := windows.GetExitCodeProcess(h, &code); err != nil {
				p.waitErr = err
			} else if code != 0 {
				p.waitErr = fmt.Errorf("exit status %d", code)
			}
		}
		p.procMu.Lock()
		if p.proc == h {
			p.proc = 0
		}
		p.procMu.Unlock()
		_ = windows.CloseHandle(h)
	})
	return p.waitErr
}

// ProcessExited closes the pseudoconsole while the drain goroutine is
// still reading so buffered output flushes and the reader reaches EOF.
func (p *winAgyProcess) ProcessExited() { p.closeHPC() }

// coordValue packs COORD {X: cols, Y: rows} into the low 32 bits used
// by the x64 Windows calling convention.
func coordValue(cols, rows int) uintptr {
	return uintptr(uint16(cols)) | uintptr(uint16(rows))<<16
}

// checkConPTYProcs verifies the required kernel32 entry points. Split
// from conPTYAvailable so tests can exercise the missing-procedure path.
func checkConPTYProcs(procs []*windows.LazyProc) error {
	for _, proc := range procs {
		if err := proc.Find(); err != nil {
			return err
		}
	}
	return nil
}

// conPTYAvailable reports whether this Windows build provides ConPTY.
func conPTYAvailable() error {
	return checkConPTYProcs([]*windows.LazyProc{
		procCreatePseudoConsole, procResizePseudoConsole,
		procClosePseudoConsole, procUpdateProcAttr,
	})
}

// conPTYHostWarning surfaces a HostInfo warning only on Windows builds
// that lack the ConPTY entry points.
func conPTYHostWarning() string {
	if err := conPTYAvailable(); err != nil {
		return "agy: ConPTY unavailable on this Windows version; agy sessions cannot start on this host"
	}
	return ""
}

func startAgyProcess(cmd *exec.Cmd, rows, cols int) (agyProcess, error) {
	proc, err := startWindowsConPTYProcess(cmd, cols, rows)
	if err != nil {
		return nil, err
	}
	return proc, nil
}

// startWindowsConPTYProcess is the shared ConPTY spawn used by both agy
// sessions and standalone Windows terminals.
func startWindowsConPTYProcess(cmd *exec.Cmd, cols, rows int) (*winAgyProcess, error) {
	// Probe the ConPTY entry points before touching the child process;
	// pre-1809 Windows reports a clear error instead of panicking.
	if err := conPTYAvailable(); err != nil {
		return nil, fmt.Errorf("ConPTY unavailable on this Windows version: %w", err)
	}

	inputR, inputW, outputR, outputW, err := conPTYPipes()
	if err != nil {
		return nil, err
	}

	var hpc uintptr
	hr, _, _ := procCreatePseudoConsole.Call(
		coordValue(cols, rows),
		uintptr(inputR.Fd()),
		uintptr(outputW.Fd()),
		0,
		uintptr(unsafe.Pointer(&hpc)),
	)
	if int32(hr) < 0 || hpc == 0 {
		closePipeFiles(inputR, inputW, outputR, outputW)
		return nil, fmt.Errorf("CreatePseudoConsole failed: HRESULT 0x%08x", uint32(hr))
	}
	// The pseudoconsole holds its own references; close the parent's
	// copies of the child-side ends promptly.
	_ = inputR.Close()
	_ = outputW.Close()

	cleanupFailed := func() {
		procClosePseudoConsole.Call(hpc)
		_ = inputW.Close()
		_ = outputR.Close()
	}

	si, cleanupAttr, err := newConPTYStartupInfo(hpc)
	if err != nil {
		cleanupFailed()
		return nil, err
	}
	defer cleanupAttr()

	app, cmdLine, cwd, envBlock, err := prepareConPTYCommand(cmd)
	if err != nil {
		cleanupFailed()
		return nil, err
	}
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT |
		windows.EXTENDED_STARTUPINFO_PRESENT |
		windows.CREATE_DEFAULT_ERROR_MODE)
	var pi windows.ProcessInformation
	err = windows.CreateProcess(
		app, cmdLine, nil, nil, false, flags,
		&envBlock[0], cwd, &si.StartupInfo, &pi,
	)
	if err != nil {
		cleanupFailed()
		return nil, fmt.Errorf("ConPTY CreateProcess: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	return &winAgyProcess{
		hpc:        hpc,
		inputWrite: inputW,
		outputRead: outputR,
		proc:       pi.Process,
	}, nil
}

func conPTYPipes() (inputR, inputW, outputR, outputW *os.File, err error) {
	inputR, inputW, err = os.Pipe()
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("ConPTY input pipe: %w", err)
	}
	outputR, outputW, err = os.Pipe()
	if err != nil {
		_ = inputR.Close()
		_ = inputW.Close()
		return nil, nil, nil, nil, fmt.Errorf("ConPTY output pipe: %w", err)
	}
	return inputR, inputW, outputR, outputW, nil
}

func closePipeFiles(files ...*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}

func newConPTYStartupInfo(hpc uintptr) (windows.StartupInfoEx, func(), error) {
	attrList, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return windows.StartupInfoEx{}, func() {}, fmt.Errorf("ConPTY attribute list: %w", err)
	}
	hr, _, callErr := procUpdateProcAttr.Call(
		uintptr(unsafe.Pointer(attrList.List())),
		0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		hpc,
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if hr == 0 {
		attrList.Delete()
		return windows.StartupInfoEx{}, func() {}, fmt.Errorf("UpdateProcThreadAttribute failed: %w", callErr)
	}
	// Ask CreateProcess to skip copying the parent's standard handles.
	// Without STARTF_USESTDHANDLES and null handles, a console child
	// whose parent has redirected stdio (CI, IDE, pipe) can inherit
	// those pipes instead of the pseudoconsole console handles.
	si := windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb:    uint32(unsafe.Sizeof(windows.StartupInfoEx{})),
			Flags: windows.STARTF_USESTDHANDLES,
		},
		ProcThreadAttributeList: attrList.List(),
	}
	return si, attrList.Delete, nil
}

func prepareConPTYCommand(cmd *exec.Cmd) (*uint16, *uint16, *uint16, []uint16, error) {
	app, err := windows.UTF16PtrFromString(cmd.Path)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("ConPTY executable path: %w", err)
	}
	cmdLine := windows.ComposeCommandLine(cmd.Args)
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.CmdLine != "" {
		cmdLine = cmd.SysProcAttr.CmdLine
	}
	cmdLinePtr, err := windows.UTF16PtrFromString(cmdLine)
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("ConPTY command line: %w", err)
	}
	var cwd *uint16
	if cmd.Dir != "" {
		cwd, err = windows.UTF16PtrFromString(cmd.Dir)
		if err != nil {
			return nil, nil, nil, nil, fmt.Errorf("ConPTY working directory: %w", err)
		}
	}
	if cmd.Env != nil {
		// Validate the raw environment before cmd.Environ: Go's
		// Environ silently drops NUL-containing entries, and malformed
		// entries must fail the spawn instead of changing the child's
		// environment unnoticed.
		for i, entry := range cmd.Env {
			if _, err := winEnvKey(entry); err != nil {
				return nil, nil, nil, nil, fmt.Errorf("ConPTY environment entry %d: %w", i, err)
			}
		}
	}
	envBlock, err := buildWindowsEnvBlock(cmd.Environ())
	if err != nil {
		return nil, nil, nil, nil, fmt.Errorf("ConPTY environment: %w", err)
	}
	return app, cmdLinePtr, cwd, envBlock, nil
}

// winEnvKey extracts the key from a Windows environment entry, allowing
// the special single-leading-'=' drive-cwd keys while rejecting entries
// without a key/value separator. Errors intentionally omit the entry so
// secret values are never echoed into logs or UI diagnostics.
func winEnvKey(e string) (string, error) {
	if strings.IndexByte(e, 0) >= 0 {
		return "", errors.New("environment entry contains NUL")
	}
	i := strings.IndexByte(e, '=')
	if i == 0 {
		next := strings.IndexByte(e[1:], '=')
		if next < 0 {
			return "", errors.New("invalid environment entry")
		}
		i = next + 1
	}
	if i <= 0 {
		return "", errors.New("invalid environment entry")
	}
	return e[:i], nil
}

// buildWindowsEnvBlock validates and encodes an environment list
// produced by cmd.Environ() (which already applied case-insensitive
// last-value-wins deduplication on Windows) into a sorted double-NUL
// UTF-16 block.
func buildWindowsEnvBlock(env []string) ([]uint16, error) {
	type entry struct{ key, raw string }
	entries := make([]entry, 0, len(env))
	for _, e := range env {
		key, err := winEnvKey(e)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry{key: strings.ToLower(key), raw: e})
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	if len(entries) == 0 {
		return []uint16{0, 0}, nil
	}
	var out []uint16
	for _, e := range entries {
		u, err := windows.UTF16FromString(e.raw)
		if err != nil {
			return nil, err
		}
		out = append(out, u...)
	}
	out = append(out, 0) // extra NUL terminates the block
	return out, nil
}

// quoteHookCommand wraps a hook executable path for agy's hook command
// on Windows. The desktop executable handles "hook" before MyGo starts,
// because Amate.exe and amate.exe collide case-insensitively.
func quoteHookCommand(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, "") + `"`
}

func defaultHookForwarderExecutable() (string, error) {
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), "amate.exe")
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand, nil
		}
	}
	if path, err := exec.LookPath("amate.exe"); err == nil {
		return path, nil
	}
	return "", errors.New("amate hook forwarder binary not found (need sibling amate.exe or amate.exe on PATH)")
}
