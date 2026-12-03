package programmer

import (
	"bytes"
	"context"
	"debug/elf"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// The firmware uploaded on the web page is kept here, with the name it was
// uploaded as next to it so the page can say which one it is.
const (
	rp2040ELF     = "rp2040/firmware.elf"
	rp2040ELFName = "rp2040/firmware.name"
)

// RP2040Firmware is the ELF to flash and to decode logs with: the one in the
// config if set, otherwise the last one uploaded.
func (p *Programmer) RP2040Firmware() string {
	if p.Conf.RP2040.Firmware != "" {
		return p.Conf.RP2040.Firmware
	}
	path := filepath.Join(p.Conf.StateDir, rp2040ELF)
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// RP2040FirmwareName is what to call the firmware on the page.
func (p *Programmer) RP2040FirmwareName() string {
	if p.Conf.RP2040.Firmware != "" {
		return filepath.Base(p.Conf.RP2040.Firmware) + " (from the config)"
	}
	path := p.RP2040Firmware()
	if path == "" {
		return ""
	}
	name, err := os.ReadFile(filepath.Join(p.Conf.StateDir, rp2040ELFName))
	if err != nil || len(name) == 0 {
		name = []byte(filepath.Base(path))
	}
	if info, err := os.Stat(path); err == nil {
		return fmt.Sprintf("%s, uploaded %s", name, info.ModTime().Format("2 Jan 15:04"))
	}
	return string(name)
}

// SaveRP2040Firmware keeps an uploaded ELF, checking it is one first.
func (p *Programmer) SaveRP2040Firmware(name string, data []byte) error {
	f, err := elf.NewFile(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("%s is not an ELF file", name)
	}
	machine := f.Machine
	f.Close()
	if machine != elf.EM_ARM {
		return fmt.Errorf("%s is for %s, not an RP2040", name, machine)
	}

	path := filepath.Join(p.Conf.StateDir, rp2040ELF)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	// Written to the side and moved into place, so a job reading it never
	// sees half a file.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	name = strings.TrimSpace(filepath.Base(name))
	return os.WriteFile(filepath.Join(p.Conf.StateDir, rp2040ELFName), []byte(name), 0644)
}

// LogMessage is a line of the RP2040's log output, or an error reading it.
type LogMessage struct {
	Time  time.Time `json:"time"`
	Line  string    `json:"line,omitempty"`
	Error string    `json:"error,omitempty"`
}

// retryLogsAfter is how long to wait before reattaching. The RP2040 resets
// and gets reprogrammed under the reader, so it never gives up while anyone
// is watching.
const retryLogsAfter = 5 * time.Second

// LogMonitor shares a log stream between everyone watching it on the web page.
// It only runs while someone is watching, and can be paused so a job can
// have the pins it reads through.
type LogMonitor struct {
	read func(ctx context.Context, line func(string)) error

	mu     sync.Mutex
	subs   map[chan LogMessage]struct{}
	cancel context.CancelFunc
	done   chan struct{}
	paused int
}

func NewLogMonitor(read func(ctx context.Context, line func(string)) error) *LogMonitor {
	return &LogMonitor{read: read, subs: map[chan LogMessage]struct{}{}}
}

// Subscribe starts reading if nobody else is, and returns the messages and a
// function to stop watching.
func (m *LogMonitor) Subscribe() (<-chan LogMessage, func()) {
	ch := make(chan LogMessage, 256)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	if m.paused > 0 {
		ch <- LogMessage{Time: time.Now(), Error: "paused while the RP2040 is programmed"}
	}
	m.startLocked()
	m.mu.Unlock()

	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		if len(m.subs) == 0 {
			m.stopLocked()
		}
		m.mu.Unlock()
	}
}

// Pause stops reading until the returned function is called, and waits for
// the reader to let go of the pins.
func (m *LogMonitor) Pause() func() {
	m.mu.Lock()
	m.paused++
	done := m.stopLocked()
	m.mu.Unlock()
	if done != nil {
		<-done
		m.broadcast(LogMessage{Time: time.Now(), Error: "paused while the RP2040 is programmed"})
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			m.mu.Lock()
			m.paused--
			m.startLocked()
			m.mu.Unlock()
		})
	}
}

func (m *LogMonitor) startLocked() {
	if m.cancel != nil || m.paused > 0 || len(m.subs) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.cancel, m.done = cancel, done
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			err := m.read(ctx, func(line string) {
				m.broadcast(LogMessage{Time: time.Now(), Line: line})
			})
			if ctx.Err() != nil {
				return
			}
			msg := "log reader stopped"
			if err != nil {
				msg = err.Error()
			}
			m.broadcast(LogMessage{Time: time.Now(), Error: msg + ", trying again"})
			select {
			case <-ctx.Done():
			case <-time.After(retryLogsAfter):
			}
		}
	}()
}

func (m *LogMonitor) stopLocked() chan struct{} {
	if m.cancel == nil {
		return nil
	}
	m.cancel()
	done := m.done
	m.cancel, m.done = nil, nil
	return done
}

func (m *LogMonitor) broadcast(msg LogMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for ch := range m.subs {
		select {
		case ch <- msg:
		default: // A slow browser misses lines rather than holding everyone up.
		}
	}
}
