// Package cabletest checks the TC2030 pogo pin cable. The cable's RJ25 end
// stays in the HAT (J2) and its pogo end is pressed onto the test pads on the
// HAT (J3), each of which has a GPIO of its own. Every wire is then driven from
// one end and read at the other, which finds wires that are broken or touching.
//
// WC and TX are plain GPIOs, so they are driven high and low from the HAT end.
// The I2C and UART pins are never taken over as GPIOs, because the kernel
// drivers wouldn't get them back. Instead the drivers send traffic: I2C to an
// address nothing answers on (SDA, SCL), and bytes out of the UART (UPDI). The
// pads have to see the edges of it, without needing to understand it. As well
// as that, their pull ups and the UART's idle level should hold each pad high,
// and pulling one pad low shouldn't drag any other line down with it.
package cabletest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Line is a wire in the cable, in TC2030 pin order.
type Line int

const (
	WC Line = iota
	SDA
	TX
	SCL
	GND
	UPDI
	numLines
)

var lineNames = [numLines]string{"WC", "SDA", "TX", "SCL", "GND", "UPDI"}

func (l Line) String() string { return fmt.Sprintf("%d %s", int(l)+1, lineNames[l]) }

// Levels is what each test pad reads, true for high.
type Levels [numLines]bool

// Bench is the hardware: the test pads, and the two lines that can be driven
// from the HAT end.
type Bench interface {
	// Read reads the test pads. They are inputs pulled down, apart from GND
	// which is pulled up, so a pad with no wire reaching it reads the opposite
	// of what the line should be.
	Read() (Levels, error)
	// Drive sets the HAT end of the WC and TX lines.
	Drive(wc, tx bool) error
	// PullLow drives one test pad low, or with ok false lets it go again.
	PullLow(l Line, ok bool) error
	// Traffic sends something from the HAT end and counts the edges each pad
	// saw while it did.
	Traffic(t Traffic) (Edges, error)
}

// Traffic is something the HAT can send down the cable through a kernel
// driver.
type Traffic int

const (
	// I2CTraffic is transactions on the I2C bus, toggling SDA and SCL.
	I2CTraffic Traffic = iota
	// UARTTraffic is bytes out of the UART, which reach UPDI through R1.
	UARTTraffic
)

func (t Traffic) String() string {
	if t == I2CTraffic {
		return "I2C traffic"
	}
	return "UART traffic"
}

// lines the traffic should show up on.
func (t Traffic) lines() []Line {
	if t == I2CTraffic {
		return []Line{SDA, SCL}
	}
	return []Line{UPDI}
}

// Edges is how many rising and falling edges each pad saw.
type Edges [numLines]struct{ Rising, Falling int }

// minEdges is how many of each edge counts as the signal getting through.
// Edges come faster than the kernel can timestamp them all at I2C speeds, so
// plenty get missed, but a dead wire sees none.
const minEdges = 4

// ErrNotPlugged is returned when GND doesn't come through. That nearly always
// means the cable isn't on the test pads, so nothing else is tried: driving
// lines with a real board on the end would fight it.
var ErrNotPlugged = errors.New("GND isn't getting through. Press the cable's pogo end onto the test pads on the HAT (J3) and try again. If it is, the GND wire is broken")

// Idle is what every pad should read with WC and TX driven low.
var idle = Levels{WC: false, SDA: true, TX: false, SCL: true, GND: false, UPDI: true}

type step struct {
	name   string
	wc, tx bool
	pull   Line // -1 for none
	expect Levels
	// skip is the pulled pad, which isn't worth reading.
	skip Line
}

func steps() []step {
	s := []step{{name: "idle", pull: -1, skip: -1, expect: idle}}
	wcHigh := idle
	wcHigh[WC] = true
	s = append(s, step{name: "WC driven high", wc: true, pull: -1, skip: -1, expect: wcHigh})
	txHigh := idle
	txHigh[TX] = true
	s = append(s, step{name: "TX driven high", tx: true, pull: -1, skip: -1, expect: txHigh})
	for _, l := range []Line{SDA, SCL, UPDI} {
		s = append(s, step{name: lineNames[l] + " pulled low", pull: l, skip: l, expect: idle})
	}
	return s
}

// settle is long enough for the lines to follow through a metre of cable and
// the board's pull resistors.
const settle = 5 * time.Millisecond

// Result says what went wrong with each line, empty if the cable is good.
type Result struct {
	Problems map[Line][]string
}

func (r Result) OK() bool { return len(r.Problems) == 0 }

// Failed lists the bad lines, e.g. "2 SDA, 4 SCL".
func (r Result) Failed() string {
	var names []string
	for l := range numLines {
		if len(r.Problems[l]) > 0 {
			names = append(names, l.String())
		}
	}
	return strings.Join(names, ", ")
}

func (r *Result) add(l Line, format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	if slices.Contains(r.Problems[l], msg) {
		return
	}
	r.Problems[l] = append(r.Problems[l], msg)
}

// Run checks every line, reporting each step to status.
func Run(ctx context.Context, b Bench, status func(format string, args ...any)) (Result, error) {
	res := Result{Problems: map[Line][]string{}}
	var base Levels
	defer func() {
		_ = b.Drive(false, false)
	}()

	for i, st := range steps() {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		if err := b.Drive(st.wc, st.tx); err != nil {
			return res, err
		}
		if st.pull >= 0 {
			if err := b.PullLow(st.pull, true); err != nil {
				return res, err
			}
		}
		time.Sleep(settle)
		got, err := b.Read()
		if st.pull >= 0 {
			if rerr := b.PullLow(st.pull, false); err == nil {
				err = rerr
			}
		}
		if err != nil {
			return res, err
		}
		if i == 0 {
			if got[GND] {
				return res, ErrNotPlugged
			}
			base = got
		}
		check(&res, st, got, base)
	}

	for _, t := range []Traffic{I2CTraffic, UARTTraffic} {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		edges, err := b.Traffic(t)
		if err != nil {
			return res, fmt.Errorf("sending %s: %w", t, err)
		}
		checkTraffic(&res, t, edges)
	}

	for l := range numLines {
		if p := res.Problems[l]; len(p) > 0 {
			status("%-7s FAIL %s", l, strings.Join(p, "; "))
		} else {
			status("%-7s ok", l)
		}
	}
	return res, nil
}

func level(b bool) string {
	if b {
		return "high"
	}
	return "low"
}

// check turns a step's reading into problems with particular wires. base is
// what the idle step read, so a wire that is already wrong at idle isn't
// blamed again in every step after.
func check(res *Result, st step, got, base Levels) {
	if st.name == "idle" {
		for l := range numLines {
			switch {
			case got[l] == idle[l]:
			case l == GND:
				res.add(l, "no connection")
			case idle[l]:
				res.add(l, "no signal: should idle high but read low")
			default:
				res.add(l, "read high while driven low, shorted to a high line")
			}
		}
		return
	}
	for l := range numLines {
		if l == st.skip {
			continue
		}
		driven := st.pull < 0 && st.expect[l] != idle[l]
		switch {
		case driven && got[l] != st.expect[l]:
			res.add(l, "no signal: driven %s from the HAT but the pad read %s", level(st.expect[l]), level(got[l]))
		case driven || got[l] == base[l]:
		case st.pull >= 0:
			res.add(l, "shorted to %s: changed when %s was pulled low", lineNames[st.pull], lineNames[st.pull])
			res.add(st.pull, "shorted to %s", lineNames[l])
		default:
			// Something changed that wasn't driven: two wires are touching.
			from := WC
			if st.tx {
				from = TX
			}
			res.add(l, "shorted to %s: changed when %s", lineNames[from], st.name)
			res.add(from, "shorted to %s", lineNames[l])
		}
	}
}

// checkTraffic makes sure the traffic arrived on its own lines and nowhere
// else.
func checkTraffic(res *Result, t Traffic, edges Edges) {
	active := t.lines()
	for l := range numLines {
		e := edges[l]
		seen := e.Rising >= minEdges && e.Falling >= minEdges
		switch {
		case slices.Contains(active, l) && !seen:
			res.add(l, "no signal: saw %d rising and %d falling edges during %s", e.Rising, e.Falling, t)
		case !slices.Contains(active, l) && seen:
			names := make([]string, len(active))
			for i, a := range active {
				names[i] = lineNames[a]
			}
			res.add(l, "picked up the %s, shorted to %s", t, strings.Join(names, " or "))
		}
	}
}
