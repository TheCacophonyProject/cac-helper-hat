package programmer

import (
	"context"
	"encoding/hex"
	"sync"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/battery"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/softuart"
)

// SerialMessage is something read from the target's serial output: a decoded
// battery status, the raw bytes as they came in, or an error.
type SerialMessage struct {
	Time   time.Time       `json:"time"`
	Status *battery.Status `json:"status,omitempty"`
	Raw    []byte          `json:"-"`
	RawHex string          `json:"raw,omitempty"`
	Error  string          `json:"error,omitempty"`
}

// Raw bytes are grouped into one message once the line goes quiet for this
// long, or after rawChunk bytes, so a status message mostly arrives as one.
const (
	rawQuiet = 50 * time.Millisecond
	rawChunk = 64
)

// ReadSerial reads the battery's serial output on a GPIO pin until ctx is
// done, calling fn with the raw bytes and each status decoded.
func ReadSerial(ctx context.Context, chip string, pin int, fn func(SerialMessage)) error {
	bytes := make(chan byte, 4096)
	errc := make(chan error, 1)
	rxCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		errc <- softuart.Receive(rxCtx, chip, pin, battery.Baud, func(b byte) {
			select {
			case bytes <- b:
			default: // Nobody keeping up, drop it.
			}
		})
	}()

	var framer battery.Framer
	var raw []byte
	quiet := time.NewTimer(time.Hour)
	defer quiet.Stop()
	flush := func() {
		if len(raw) > 0 {
			fn(SerialMessage{Time: time.Now(), Raw: raw, RawHex: hex.EncodeToString(raw)})
			raw = nil
		}
	}
	for {
		select {
		case err := <-errc:
			flush()
			return err
		case b := <-bytes:
			raw = append(raw, b)
			if s := framer.Feed(b); s != nil {
				flush()
				fn(SerialMessage{Time: time.Now(), Status: s})
			} else if len(raw) >= rawChunk {
				flush()
			}
			quiet.Reset(rawQuiet)
		case <-quiet.C:
			flush()
		}
	}
}

// SerialMonitor shares the serial output between everyone watching it on the
// web page. The pin is only read while someone is watching.
type SerialMonitor struct {
	chip string
	pin  int

	mu     sync.Mutex
	subs   map[chan SerialMessage]struct{}
	cancel context.CancelFunc
	last   *SerialMessage // Last status, so a new watcher sees something straight away.
}

func NewSerialMonitor(chip string, pin int) *SerialMonitor {
	return &SerialMonitor{chip: chip, pin: pin, subs: map[chan SerialMessage]struct{}{}}
}

// Subscribe starts reading if nobody else is, and returns the messages and a
// function to stop watching.
func (m *SerialMonitor) Subscribe() (<-chan SerialMessage, func()) {
	ch := make(chan SerialMessage, 64)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	if m.last != nil {
		ch <- *m.last
	}
	if m.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		m.cancel = cancel
		go m.run(ctx)
	}
	m.mu.Unlock()

	return ch, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.subs, ch)
		if len(m.subs) == 0 && m.cancel != nil {
			m.cancel()
			m.cancel = nil
		}
	}
}

func (m *SerialMonitor) run(ctx context.Context) {
	if m.pin < 0 {
		m.broadcast(SerialMessage{Time: time.Now(), Error: "no serial RX pin set in the config (hat.serialRX)"})
		return
	}
	err := ReadSerial(ctx, m.chip, m.pin, m.broadcast)
	if err != nil {
		m.broadcast(SerialMessage{Time: time.Now(), Error: err.Error()})
	}
}

func (m *SerialMonitor) broadcast(msg SerialMessage) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if msg.Status != nil {
		m.last = &msg
	}
	for ch := range m.subs {
		select {
		case ch <- msg:
		default: // A slow browser misses messages rather than holding everyone up.
		}
	}
}
