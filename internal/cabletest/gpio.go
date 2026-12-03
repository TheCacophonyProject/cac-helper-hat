package cabletest

import (
	"fmt"
	"sync"
	"time"

	"github.com/warthog618/go-gpiocdev"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
)

const consumer = "cac-tool cable test"

// GPIOBench is the real thing: the J3 test pads, plus the WC and TX lines
// driven from the HAT end.
type GPIOBench struct {
	pads   [numLines]*gpiocdev.Line
	wc, tx *gpiocdev.Line
	send   map[Traffic]func() error

	mu     sync.Mutex
	offset map[int]Line
	edges  Edges
}

// OpenGPIO requests the pins. send has what makes each kind of traffic. Close
// it when done to let the pins go.
func OpenGPIO(chip string, pads config.CableTest, wcPin, txPin int, send map[Traffic]func() error) (*GPIOBench, error) {
	b := &GPIOBench{send: send, offset: map[int]Line{}}
	pins := [numLines]int{WC: pads.WC, SDA: pads.SDA, TX: pads.TX, SCL: pads.SCL, GND: pads.GND, UPDI: pads.UPDI}
	for l, pin := range pins {
		if pin < 0 {
			b.Close()
			return nil, fmt.Errorf("no test pad pin set for %s, see hat.cableTest in the config", Line(l))
		}
		b.offset[pin] = Line(l)
		// Edge detection is only turned on while traffic is sent, but the
		// handler has to be there from the start.
		line, err := gpiocdev.RequestLine(chip, pin, gpiocdev.AsInput, padBias(Line(l)),
			gpiocdev.WithEventHandler(b.event), gpiocdev.WithConsumer(consumer))
		if err != nil {
			b.Close()
			return nil, fmt.Errorf("test pad %s (GPIO%d): %w", Line(l), pin, err)
		}
		b.pads[l] = line
	}
	if wcPin < 0 || txPin < 0 {
		b.Close()
		return nil, fmt.Errorf("the cable test needs hat.eepromWC and hat.serialRX set")
	}
	var err error
	if b.wc, err = gpiocdev.RequestLine(chip, wcPin, gpiocdev.AsOutput(0), gpiocdev.WithConsumer(consumer)); err != nil {
		b.Close()
		return nil, fmt.Errorf("driving WC (GPIO%d): %w", wcPin, err)
	}
	if b.tx, err = gpiocdev.RequestLine(chip, txPin, gpiocdev.AsOutput(0), gpiocdev.WithConsumer(consumer)); err != nil {
		b.Close()
		return nil, fmt.Errorf("driving TX (GPIO%d): %w. Stop reading the battery serial output first", txPin, err)
	}
	return b, nil
}

// GND is pulled up so it reads low only when the cable grounds it, the rest
// are pulled down so a pad with no wire reaching it can't read high.
func padBias(l Line) gpiocdev.LineBias {
	if l == GND {
		return gpiocdev.WithPullUp
	}
	return gpiocdev.WithPullDown
}

func (b *GPIOBench) Read() (Levels, error) {
	var out Levels
	for l, line := range b.pads {
		v, err := line.Value()
		if err != nil {
			return out, fmt.Errorf("reading %s: %w", Line(l), err)
		}
		out[l] = v == 1
	}
	return out, nil
}

func (b *GPIOBench) Drive(wc, tx bool) error {
	if err := b.wc.SetValue(bit(wc)); err != nil {
		return err
	}
	return b.tx.SetValue(bit(tx))
}

func (b *GPIOBench) PullLow(l Line, on bool) error {
	if on {
		return b.pads[l].Reconfigure(gpiocdev.AsOutput(0))
	}
	return b.pads[l].Reconfigure(gpiocdev.AsInput, padBias(l))
}

func (b *GPIOBench) event(e gpiocdev.LineEvent) {
	b.mu.Lock()
	defer b.mu.Unlock()
	l, ok := b.offset[e.Offset]
	if !ok {
		return
	}
	if e.Type == gpiocdev.LineEventRisingEdge {
		b.edges[l].Rising++
	} else {
		b.edges[l].Falling++
	}
}

// Edge events arrive through a goroutine in gpiocdev, so give them a moment
// to land after the traffic stops.
const eventsSettle = 20 * time.Millisecond

func (b *GPIOBench) Traffic(t Traffic) (Edges, error) {
	send := b.send[t]
	if send == nil {
		return Edges{}, fmt.Errorf("no way to send %s", t)
	}
	for _, line := range b.pads {
		if err := line.Reconfigure(gpiocdev.WithBothEdges); err != nil {
			return Edges{}, fmt.Errorf("watching for edges: %w", err)
		}
	}
	b.mu.Lock()
	b.edges = Edges{}
	b.mu.Unlock()

	err := send()
	time.Sleep(eventsSettle)
	for _, line := range b.pads {
		_ = line.Reconfigure(gpiocdev.WithoutEdges)
	}
	b.mu.Lock()
	edges := b.edges
	b.mu.Unlock()
	return edges, err
}

// Close lets every pin float again, so WC goes back to being held off by the
// board's pull down and TX can be read by the serial monitor.
func (b *GPIOBench) Close() {
	for _, line := range append(b.pads[:], b.wc, b.tx) {
		if line != nil {
			_ = line.Reconfigure(gpiocdev.AsInput, gpiocdev.WithBiasDisabled)
			line.Close()
		}
	}
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}
