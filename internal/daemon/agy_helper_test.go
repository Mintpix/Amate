//go:build !android && !ios

package daemon

import (
	"fmt"
	"os"
	"testing"
	"time"
)

// TestHelperAgyPTY impersonates an agy process inside the PTY on every
// desktop platform: it echoes input back and exits when it reads
// "QUIT".
func TestHelperAgyPTY(t *testing.T) {
	if os.Getenv("GO_AMATE_FAKE_AGY") != "1" {
		return
	}
	fakeAgyMain()
}

func fakeAgyMain() {
	if linger := os.Getenv("GO_AMATE_FAKE_LINGER"); linger != "" {
		fmt.Println("agy linger ready")
		spawnLingeringChild()
		if linger == "hold" {
			time.Sleep(10 * time.Minute)
		}
		os.Exit(0)
	}
	fmt.Println("agy ready")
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
			if s == "QUIT" {
				os.Exit(0)
			}
			fmt.Printf("echo: %s\r\n", s)
		} else {
			line = append(line, c)
		}
	}
}
