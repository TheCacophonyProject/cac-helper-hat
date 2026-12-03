package programmer

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
)

func TestPauseStopsTheReaderAndResumeRestartsIt(t *testing.T) {
	var running, starts atomic.Int32
	m := NewLogMonitor(func(ctx context.Context, line func(string)) error {
		starts.Add(1)
		running.Add(1)
		defer running.Add(-1)
		line("hello")
		<-ctx.Done()
		return nil
	})
	msgs, stop := m.Subscribe()
	defer stop()
	waitFor(t, msgs, "hello")

	resume := m.Pause()
	if running.Load() != 0 {
		t.Fatal("reader still running after Pause returned")
	}
	waitFor(t, msgs, "paused")

	resume()
	waitFor(t, msgs, "hello")
	if starts.Load() != 2 {
		t.Fatalf("reader started %d times", starts.Load())
	}
	resume() // A second call does nothing.
}

func TestReaderOnlyRunsWhileWatched(t *testing.T) {
	var running atomic.Int32
	m := NewLogMonitor(func(ctx context.Context, line func(string)) error {
		running.Add(1)
		defer running.Add(-1)
		<-ctx.Done()
		return nil
	})
	_, stop := m.Subscribe()
	deadline := time.Now().Add(time.Second)
	for running.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	stop()
	for running.Load() != 0 && time.Now().Before(deadline.Add(time.Second)) {
		time.Sleep(time.Millisecond)
	}
	if running.Load() != 0 {
		t.Fatal("reader kept running with nobody watching")
	}
}

func waitFor(t *testing.T, msgs <-chan LogMessage, text string) {
	t.Helper()
	timeout := time.After(2 * time.Second)
	for {
		select {
		case m := <-msgs:
			if strings.Contains(m.Line+m.Error, text) {
				return
			}
		case <-timeout:
			t.Fatalf("no %q message", text)
		}
	}
}

func TestUploadedFirmwareMustBeAnARMELF(t *testing.T) {
	conf := config.Default()
	conf.StateDir = t.TempDir()
	p := New(conf, nil, "test")

	if err := p.SaveRP2040Firmware("notes.txt", []byte("hello")); err == nil {
		t.Fatal("accepted a text file")
	}
	// This test binary is an ELF, but not an ARM one (unless the tests are
	// run on a Pi).
	self, err := os.ReadFile("/proc/self/exe")
	if err != nil {
		t.Skip(err)
	}
	err = p.SaveRP2040Firmware("cac.elf", self)
	if err == nil {
		if p.RP2040Firmware() == "" || !strings.HasPrefix(p.RP2040FirmwareName(), "cac.elf") {
			t.Fatalf("saved firmware not picked up: %q", p.RP2040FirmwareName())
		}
		return
	}
	if !strings.Contains(err.Error(), "not an RP2040") {
		t.Fatalf("unexpected error: %v", err)
	}
	if p.RP2040Firmware() != "" {
		t.Fatal("rejected firmware was kept")
	}
}
