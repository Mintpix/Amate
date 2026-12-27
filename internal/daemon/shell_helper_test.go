//go:build !android && !ios

package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestHelperTerminalShell impersonates a shell process: prints a banner,
// echoes each line as "echo: <line>", exits on "exit". It is shared by
// Unix PTY sessions and Windows pipe-backed terminal shells.
func TestHelperTerminalShell(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_SHELL") != "1" {
		return
	}
	fakeShellMain()
}

func fakeShellMain() {
	if marker := os.Getenv("GO_AMATE_FAKE_MARKER"); marker != "" {
		_ = os.WriteFile(marker, []byte("started"), 0o600)
	}
	switch os.Getenv("GO_AMATE_FAKE_MODE") {
	case "linger":
		fmt.Print("linger-parent\r\n")
		spawnLingeringChild()
		os.Exit(0)
	case "lingerhold":
		fmt.Print("linger-hold\r\n")
		spawnLingeringChild()
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	case "lingerchild":
		ignoreSIGHUP()
		if p := os.Getenv("GO_AMATE_FAKE_PIDFILE"); p != "" {
			_ = os.WriteFile(p, []byte(strconv.Itoa(os.Getpid())), 0o600)
		}
		time.Sleep(2 * time.Minute)
		os.Exit(0)
	case "burst":
		fmt.Print("burst-start\r\n")
		for i := 0; i < 400; i++ {
			fmt.Printf("burst-line-%03d %s\r\n", i, strings.Repeat("x", 64))
		}
		fmt.Print("burst-end\r\n")
		os.Exit(0)
	case "block":
		fmt.Print("block-ready\r\n")
		time.Sleep(10 * time.Minute)
		os.Exit(0)
	}
	fmt.Print("shell ready\r\n")
	buf := make([]byte, 1)
	var line []byte
	for {
		if _, err := os.Stdin.Read(buf); err != nil {
			os.Exit(0)
		}
		c := buf[0]
		if c == '\r' || c == '\n' {
			s := string(line)
			line = line[:0]
			if s == "exit" {
				os.Exit(0)
			}
			fmt.Printf("echo: %s\r\n", s)
		} else {
			line = append(line, c)
		}
	}
}

// spawnLingeringChild starts a child that inherits this process's PTY
// slave stdio, ignores SIGHUP, records its PID, and sleeps. The parent
// waits until the child is ready (has ignored SIGHUP) and then exits,
// leaving only the descendant holding the slave open.
func spawnLingeringChild() {
	pidFile := os.Getenv("GO_AMATE_FAKE_PIDFILE")
	child := exec.Command(os.Args[0], "-test.run", "TestHelperTerminalShell")
	child.Env = append(os.Environ(),
		"GO_AMATE_FAKE_SHELL=1",
		"GO_AMATE_FAKE_MODE=lingerchild",
		"GO_AMATE_FAKE_PIDFILE="+pidFile,
	)
	child.Stdin = os.Stdin
	child.Stdout = os.Stdout
	child.Stderr = os.Stderr
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "spawn lingering child:", err)
		os.Exit(1)
	}
	deadline := time.Now().Add(3 * time.Second)
	for pidFile != "" && time.Now().Before(deadline) {
		if data, err := os.ReadFile(pidFile); err == nil && len(data) > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = child.Process.Kill()
	os.Exit(1)
}
