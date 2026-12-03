package softuart

import (
	"bytes"
	"testing"
	"time"
)

type edge struct {
	t     time.Duration
	level int
}

// encode turns bytes into the edges an 8N1 UART would make, starting at t0 with
// gap idle bits between bytes. skew stretches every bit, to model a sender
// whose clock is off.
func encode(data []byte, baud int, t0 time.Duration, gap int, skew float64) ([]edge, time.Duration) {
	bit := time.Duration(float64(time.Second/time.Duration(baud)) * (1 + skew))
	var edges []edge
	level := 1
	t := t0
	set := func(l int) {
		if l != level {
			edges = append(edges, edge{t, l})
			level = l
		}
		t += bit
	}
	for _, b := range data {
		set(0)
		for i := range 8 {
			set(int(b>>i) & 1)
		}
		set(1)
		for range gap {
			set(1)
		}
	}
	return edges, t
}

func decode(t *testing.T, edges []edge, end time.Duration, baud int) ([]byte, *Decoder) {
	t.Helper()
	var got []byte
	d := NewDecoder(baud, func(b byte) { got = append(got, b) })
	for _, e := range edges {
		d.Edge(e.t, e.level)
	}
	d.Idle(end+time.Second, idleMargin)
	return got, d
}

func TestDecodeAllBytes(t *testing.T) {
	data := make([]byte, 256)
	for i := range data {
		data[i] = byte(i)
	}
	for _, gap := range []int{0, 1, 5} {
		edges, end := encode(data, 9600, time.Second, gap, 0)
		got, d := decode(t, edges, end, 9600)
		if !bytes.Equal(got, data) {
			t.Fatalf("gap %d: got % x\nwant % x", gap, got, data)
		}
		if d.FramingErrors != 0 {
			t.Fatalf("gap %d: %d framing errors", gap, d.FramingErrors)
		}
	}
}

// The ATtiny runs off its internal oscillator, so allow for a few percent.
func TestDecodeClockSkew(t *testing.T) {
	data := []byte{0x90, 0x00, 0xFF, 0x55, 0xAA, 0x0F, 0xF0, 0x80, 0x01}
	for _, skew := range []float64{-0.04, -0.02, 0.02, 0.04} {
		edges, end := encode(data, 9600, 0, 0, skew)
		got, _ := decode(t, edges, end, 9600)
		if !bytes.Equal(got, data) {
			t.Errorf("skew %+.0f%%: got % x want % x", skew*100, got, data)
		}
	}
}

// Timestamp jitter from interrupt latency shouldn't matter at 9600 baud.
func TestDecodeJitter(t *testing.T) {
	data := []byte("battery status 0123456789")
	edges, end := encode(data, 9600, 0, 0, 0)
	for i := range edges {
		j := time.Duration((i*7919)%21-10) * time.Microsecond // ±10µs
		edges[i].t += j
	}
	got, _ := decode(t, edges, end, 9600)
	if !bytes.Equal(got, data) {
		t.Fatalf("got %q want %q", got, data)
	}
}

// A byte ending in 1 bits has no edge after it, so it only comes out once the
// line has been idle long enough, and not before.
func TestIdleFinishesLastByte(t *testing.T) {
	edges, end := encode([]byte{0xFF}, 9600, 0, 0, 0)
	var got []byte
	d := NewDecoder(9600, func(b byte) { got = append(got, b) })
	for _, e := range edges {
		d.Edge(e.t, e.level)
	}
	d.Idle(end, idleMargin)
	if len(got) != 0 {
		t.Fatalf("byte emitted before the margin passed")
	}
	d.Idle(end+idleMargin, idleMargin)
	if !bytes.Equal(got, []byte{0xFF}) {
		t.Fatalf("got % x want ff", got)
	}
}

func TestGlitchIgnored(t *testing.T) {
	var got []byte
	d := NewDecoder(9600, func(b byte) { got = append(got, b) })
	d.Edge(0, 0)
	d.Edge(5*time.Microsecond, 1) // Far shorter than half a bit.
	d.Idle(time.Second, idleMargin)
	if len(got) != 0 || d.FramingErrors != 0 {
		t.Fatalf("glitch decoded as % x (%d framing errors)", got, d.FramingErrors)
	}
}

func TestBreakIsFramingError(t *testing.T) {
	var got []byte
	d := NewDecoder(9600, func(b byte) { got = append(got, b) })
	d.Edge(0, 0) // Line held low.
	d.Idle(time.Second, idleMargin)
	if len(got) != 0 || d.FramingErrors != 1 {
		t.Fatalf("got % x, %d framing errors, want none and 1", got, d.FramingErrors)
	}
}
