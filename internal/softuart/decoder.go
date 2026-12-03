// Package softuart receives a UART (8N1) on a plain GPIO pin.
//
// The Pi's one good UART is used for UPDI, so the target's TX pin is read by
// timestamping its edges instead. The kernel stamps every edge in the
// interrupt handler, so the timing doesn't depend on when Go gets around to
// reading the events, only on the buffer not overflowing. That is plenty for
// the 9600 baud the battery talks at (104µs a bit).
package softuart

import "time"

// Decoder turns a line's edges into bytes. It knows nothing about GPIO, so it
// can be fed from a test.
//
// Each frame is timed from the falling edge of its start bit, and each bit is
// sampled at its centre using the level the line was at then.
type Decoder struct {
	bit  time.Duration
	emit func(byte)

	level   int // Line level since the last edge.
	inFrame bool
	start   time.Duration // Timestamp of the start bit's falling edge.
	next    int           // Next bit to sample: 0 start, 1-8 data, 9 stop.
	value   byte

	// FramingErrors counts frames whose stop bit wasn't high, usually from
	// the wrong baud rate or noise.
	FramingErrors int
}

const frameBits = 10 // Start, 8 data, stop.

// NewDecoder makes a decoder for the baud rate. emit is called with each
// byte received.
func NewDecoder(baud int, emit func(byte)) *Decoder {
	return &Decoder{
		bit:   time.Second / time.Duration(baud),
		emit:  emit,
		level: 1, // UART idles high.
	}
}

// SetLevel sets the line level without it counting as an edge. Use it for the
// level read when the line is first opened.
func (d *Decoder) SetLevel(level int) {
	d.level = level
}

// Reset drops any half received frame, for when events were lost.
func (d *Decoder) Reset(level int) {
	d.inFrame = false
	d.level = level
}

// Edge is called for every edge, with the edge's timestamp and the level the
// line changed to. Timestamps only need to be consistent with each other.
func (d *Decoder) Edge(t time.Duration, level int) {
	d.sampleBefore(t)
	d.level = level
	if !d.inFrame && level == 0 {
		d.inFrame = true
		d.start = t
		d.next = 0
		d.value = 0
	}
}

// Idle finishes a frame that has no edge after it. A byte ending in 1 bits
// leaves the line high through the stop bit, so nothing else marks its end.
//
// now must be on the same clock as the edge timestamps. Edges are delivered a
// little after they happen, so the frame is only finished once its end is at
// least margin in the past; an edge that hasn't been delivered by then is
// treated as lost.
func (d *Decoder) Idle(now, margin time.Duration) {
	if !d.inFrame {
		return
	}
	end := d.start + frameBits*d.bit
	if now-margin >= end {
		d.sampleBefore(end)
	}
}

// sampleBefore samples every bit of the current frame whose centre is before
// t. The line was at d.level for all of them, as there has been no edge since.
func (d *Decoder) sampleBefore(t time.Duration) {
	for d.inFrame && d.next < frameBits {
		centre := d.start + time.Duration(d.next)*d.bit + d.bit/2
		if centre >= t {
			return
		}
		switch {
		case d.next == 0:
			if d.level != 0 {
				// The start bit didn't last, so it was a glitch.
				d.inFrame = false
				return
			}
		case d.next <= 8:
			if d.level == 1 {
				d.value |= 1 << (d.next - 1)
			}
		default: // Stop bit.
			d.inFrame = false
			if d.level == 1 {
				d.emit(d.value)
			} else {
				d.FramingErrors++
			}
		}
		d.next++
	}
}
