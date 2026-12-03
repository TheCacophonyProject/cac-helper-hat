// Package hat drives the helper HAT's own hardware: the button, the status
// LEDs and the EEPROM write control pin. Pins are requested through the GPIO
// character device, so nothing else needs to be running.
package hat

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/warthog618/go-gpiocdev"
)

const consumer = "cac-tool"

// EEPROMWriteEnable drives the EEPROM write control pin low so the EEPROM
// accepts writes. Call the returned function when done; it lets the pin float
// again so the board's own pull up protects the EEPROM. A pin of -1 does
// nothing.
func EEPROMWriteEnable(chip string, pin int) (func(), error) {
	if pin < 0 {
		return func() {}, nil
	}
	line, err := gpiocdev.RequestLine(chip, pin, gpiocdev.AsOutput(0), gpiocdev.WithConsumer(consumer))
	if err != nil {
		return func() {}, fmt.Errorf("driving EEPROM WC (GPIO%d): %w", pin, err)
	}
	return func() {
		_ = line.Reconfigure(gpiocdev.AsInput)
		line.Close()
	}, nil
}

// WatchButton calls fn each time the button is pressed, until ctx is done.
// The button pulls the pin to ground.
func WatchButton(ctx context.Context, chip string, pin int, fn func()) error {
	if pin < 0 {
		<-ctx.Done()
		return nil
	}
	presses := make(chan struct{}, 1)
	line, err := gpiocdev.RequestLine(chip, pin,
		gpiocdev.AsInput,
		gpiocdev.WithPullUp,
		gpiocdev.WithFallingEdge,
		gpiocdev.WithDebounce(20*time.Millisecond),
		gpiocdev.WithConsumer(consumer),
		gpiocdev.WithEventHandler(func(gpiocdev.LineEvent) {
			select {
			case presses <- struct{}{}:
			default:
			}
		}),
	)
	if err != nil {
		return fmt.Errorf("button (GPIO%d): %w", pin, err)
	}
	defer line.Close()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-presses:
			fn()
		}
	}
}

// Colour is which of the red, green and blue LEDs are on.
type Colour struct{ R, G, B bool }

var (
	Off   = Colour{}
	Red   = Colour{R: true}
	Green = Colour{G: true}
	Blue  = Colour{B: true}
	White = Colour{true, true, true}
)

// Pattern flashes a colour on and off. An Interval of 0 means solid.
type Pattern struct {
	Colour   Colour
	Interval time.Duration
}

// LEDs are the HAT's status LEDs.
type LEDs struct {
	lines   *gpiocdev.Lines
	mu      sync.Mutex
	pattern Pattern
	changed chan struct{}
}

// OpenLEDs requests the LED pins. Any pin of -1 means there are no LEDs, and a
// LEDs that does nothing is returned.
func OpenLEDs(chip string, red, green, blue int) (*LEDs, error) {
	l := &LEDs{changed: make(chan struct{}, 1)}
	if red < 0 || green < 0 || blue < 0 {
		return l, nil
	}
	lines, err := gpiocdev.RequestLines(chip, []int{red, green, blue},
		gpiocdev.AsOutput(0, 0, 0), gpiocdev.WithConsumer(consumer))
	if err != nil {
		return l, fmt.Errorf("status LEDs: %w", err)
	}
	l.lines = lines
	return l, nil
}

// Set changes the pattern shown.
func (l *LEDs) Set(p Pattern) {
	l.mu.Lock()
	l.pattern = p
	l.mu.Unlock()
	select {
	case l.changed <- struct{}{}:
	default:
	}
}

// Run shows the patterns until ctx is done, then turns the LEDs off.
func (l *LEDs) Run(ctx context.Context) {
	if l.lines == nil {
		<-ctx.Done()
		return
	}
	defer func() {
		l.show(Off)
		l.lines.Close()
	}()
	on := false
	for {
		l.mu.Lock()
		p := l.pattern
		l.mu.Unlock()

		var tick <-chan time.Time
		if p.Interval > 0 {
			on = !on
			tick = time.After(p.Interval)
		} else {
			on = true
		}
		if on {
			l.show(p.Colour)
		} else {
			l.show(Off)
		}

		select {
		case <-ctx.Done():
			return
		case <-l.changed:
			on = false // Start the new pattern with the LEDs on.
		case <-tick:
		}
	}
}

func (l *LEDs) show(c Colour) {
	v := func(b bool) int {
		if b {
			return 1
		}
		return 0
	}
	_ = l.lines.SetValues([]int{v(c.R), v(c.G), v(c.B)})
}
