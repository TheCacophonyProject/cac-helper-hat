package softuart

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"syscall"
	"time"

	"github.com/warthog618/go-gpiocdev"
	"golang.org/x/sys/unix"
)

// How long after a frame should have ended before it is finished without an
// edge to mark it. It only delays the last byte of a burst.
const idleMargin = 30 * time.Millisecond

// Receive reads bytes from a UART on a GPIO pin and passes them to fn until
// ctx is cancelled. fn is called from a separate goroutine and shouldn't
// block for long.
func Receive(ctx context.Context, chip string, pin, baud int, fn func(byte)) error {
	var mu sync.Mutex
	dec := NewDecoder(baud, fn)
	var lastSeqno uint32
	lost := 0

	handler := func(evt gpiocdev.LineEvent) {
		level := 0
		if evt.Type == gpiocdev.LineEventRisingEdge {
			level = 1
		}
		mu.Lock()
		defer mu.Unlock()
		if lastSeqno != 0 && evt.LineSeqno != lastSeqno+1 {
			// The kernel's event buffer overflowed, so whatever frame was
			// in progress is garbage.
			lost++
			dec.Reset(level)
		} else {
			dec.Edge(evt.Timestamp, level)
		}
		lastSeqno = evt.LineSeqno
	}

	line, err := gpiocdev.RequestLine(chip, pin,
		gpiocdev.AsInput,
		gpiocdev.WithPullUp, // Idle high when nothing is plugged in.
		gpiocdev.WithBothEdges,
		gpiocdev.WithMonotonicEventClock,
		gpiocdev.WithEventBufferSize(1024),
		gpiocdev.WithConsumer("cac-tool-uart"),
		gpiocdev.WithEventHandler(handler),
	)
	if err != nil {
		if errors.Is(err, syscall.EBUSY) {
			return fmt.Errorf("GPIO%d is in use, is the serial output open somewhere else (e.g. the web page)? %w", pin, err)
		}
		return fmt.Errorf("opening GPIO%d on %s: %w", pin, chip, err)
	}
	defer line.Close()

	if v, err := line.Value(); err == nil {
		mu.Lock()
		dec.SetLevel(v)
		mu.Unlock()
	}

	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			mu.Lock()
			if lost > 0 || dec.FramingErrors > 0 {
				log.Printf("serial on GPIO%d: %d overflows, %d framing errors", pin, lost, dec.FramingErrors)
			}
			mu.Unlock()
			return nil
		case <-ticker.C:
			now, err := monotonicNow()
			if err != nil {
				return err
			}
			mu.Lock()
			dec.Idle(now, idleMargin)
			mu.Unlock()
		}
	}
}

// monotonicNow is CLOCK_MONOTONIC, the clock the edge events are stamped with.
func monotonicNow() (time.Duration, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &ts); err != nil {
		return 0, err
	}
	return time.Duration(ts.Nano()), nil
}
