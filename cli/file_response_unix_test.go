//go:build unix

package cli

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A FIFO is not a regular file, so it is written to, not replaced.
func TestOutputFileFIFOIsWrittenTo(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "out.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no mkfifo:", err)
	}
	got := make(chan string, 1)
	go func() {
		r, err := os.Open(fifo)
		if err != nil {
			got <- "open: " + err.Error()
			return
		}
		defer r.Close()
		data, _ := io.ReadAll(r)
		got <- string(data)
	}()
	if err := writeOutputFile(fifo, bytes.NewBufferString("new\n").WriteTo); err != nil {
		t.Fatal(err)
	}
	select {
	case data := <-got:
		if data != "new\n" {
			t.Errorf("reader got %q, want %q", data, "new\n")
		}
	case <-time.After(5 * time.Second):
		// The reader still waits for a writer: the FIFO was replaced, not written.
		_ = os.WriteFile(fifo, nil, 0o600)
		t.Fatal("nothing was written to the FIFO")
	}
	if info, err := os.Lstat(fifo); err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		t.Errorf("out.fifo is no longer a FIFO: %v %v", info.Mode(), err)
	}
}
