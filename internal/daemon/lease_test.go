//go:build !android && !ios

package daemon

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestHelperStoreLeaseHolder is a subprocess helper: it holds the store
// lease until stdin closes, then releases it and exits.
func TestHelperStoreLeaseHolder(t *testing.T) {
	dir := os.Getenv("GO_AMATE_LEASE_DIR")
	if dir == "" {
		return
	}
	owned, release, err := acquireStoreLease(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERR", err)
		os.Exit(2)
	}
	if !owned {
		fmt.Fprintln(os.Stderr, "BUSY")
		os.Exit(3)
	}
	fmt.Println("READY")
	_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	release()
}

// The data-directory lease is exclusive across processes, and the OS
// releases it when the owning process exits (including SIGKILL).
func TestStoreLeaseExcludesOtherProcess(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperStoreLeaseHolder$")
	cmd.Env = append(os.Environ(), "GO_AMATE_LEASE_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	if got := <-ready; got != "READY" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		t.Fatalf("lease holder did not start: %q stderr=%s", got, stderr.String())
	}
	owned, release, err := acquireStoreLease(dir)
	if err != nil {
		t.Fatalf("contended acquire errored: %v", err)
	}
	if owned {
		release()
		_ = stdin.Close()
		_ = cmd.Wait()
		t.Fatal("acquired a lease held by another process")
	}
	// Kill the owner without a graceful release; the OS lock must
	// disappear so the next manager can claim the store.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	owned, release, err = acquireStoreLease(dir)
	if err != nil || !owned {
		t.Fatalf("lease unavailable after owner death: owned=%v err=%v", owned, err)
	}
	release()
}
