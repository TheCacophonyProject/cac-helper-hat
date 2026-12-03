package cabletest

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// cable simulates the HAT, the cable and the test pads well enough to check
// the diagnosis: each wire joins its HAT end to its pad unless broken, and a
// short joins two wires together.
type cable struct {
	broken  map[Line]bool
	shorts  [][2]Line
	plugged bool

	wc, tx bool
	pulled map[Line]bool
}

func newCable() *cable {
	return &cable{broken: map[Line]bool{}, pulled: map[Line]bool{}, plugged: true}
}

func (c *cable) Drive(wc, tx bool) error       { c.wc, c.tx = wc, tx; return nil }
func (c *cable) PullLow(l Line, on bool) error { c.pulled[l] = on; return nil }

// Nodes 0-5 are the HAT ends of the wires, 6-11 the pads.
type drive struct{ strongLow, strongHigh, pullUp, traffic bool }

// nets works out what is driving each pad, with the traffic t on its lines
// (or t < 0 for none).
func (c *cable) nets(t Traffic) [numLines]*drive {
	parent := make([]int, 2*numLines)
	for i := range parent {
		parent[i] = i
	}
	var find func(int) int
	find = func(i int) int {
		if parent[i] != i {
			parent[i] = find(parent[i])
		}
		return parent[i]
	}
	join := func(a, b int) { parent[find(a)] = find(b) }
	for l := range numLines {
		if c.plugged && !c.broken[l] {
			join(int(l), int(numLines+l))
		}
	}
	for _, s := range c.shorts {
		join(int(s[0]), int(s[1]))
	}

	nets := map[int]*drive{}
	at := func(n int) *drive {
		r := find(n)
		if nets[r] == nil {
			nets[r] = &drive{}
		}
		return nets[r]
	}
	if c.wc {
		at(int(WC)).strongHigh = true
	} else {
		at(int(WC)).strongLow = true
	}
	if c.tx {
		at(int(TX)).strongHigh = true
	} else {
		at(int(TX)).strongLow = true
	}
	at(int(GND)).strongLow = true
	at(int(SDA)).pullUp = true
	at(int(SCL)).pullUp = true
	at(int(UPDI)).pullUp = true // UART TX through 1k.
	for l, on := range c.pulled {
		if on {
			at(int(numLines + l)).strongLow = true
		}
	}
	if t >= 0 {
		for _, l := range t.lines() {
			at(int(l)).traffic = true
		}
	}
	var out [numLines]*drive
	for l := range numLines {
		out[l] = at(int(numLines + l))
	}
	return out
}

func (c *cable) Read() (Levels, error) {
	var out Levels
	for l, d := range c.nets(-1) {
		switch {
		case d.strongLow:
			out[l] = false
		case d.strongHigh, d.pullUp:
			out[l] = true
		default:
			out[l] = Line(l) == GND // Nothing on the net, so the pad's own pull.
		}
	}
	return out, nil
}

// Traffic toggles its lines, unless something stronger holds them still.
func (c *cable) Traffic(t Traffic) (Edges, error) {
	var out Edges
	for l, d := range c.nets(t) {
		if d.traffic && !d.strongLow && !d.strongHigh {
			out[l].Rising, out[l].Falling = 10, 10
		}
	}
	return out, nil
}

func run(t *testing.T, c *cable) Result {
	t.Helper()
	res, err := Run(context.Background(), c, func(string, ...any) {})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestGoodCable(t *testing.T) {
	if res := run(t, newCable()); !res.OK() {
		t.Fatalf("good cable failed: %v", res.Problems)
	}
}

func TestEachBrokenWireIsFound(t *testing.T) {
	for l := range numLines {
		if l == GND {
			continue // Covered by TestNotPlugged.
		}
		c := newCable()
		c.broken[l] = true
		res := run(t, c)
		if res.Failed() != l.String() {
			t.Errorf("broken %s: reported %q, %v", l, res.Failed(), res.Problems)
		}
	}
}

func TestShortsAreFound(t *testing.T) {
	pairs := [][2]Line{{WC, SDA}, {SDA, TX}, {TX, SCL}, {SCL, UPDI}, {SDA, SCL}, {WC, TX}, {SDA, UPDI}}
	for _, p := range pairs {
		c := newCable()
		c.shorts = [][2]Line{p}
		res := run(t, c)
		for _, l := range p {
			if len(res.Problems[l]) == 0 {
				t.Errorf("short %s-%s: %s not reported, got %v", p[0], p[1], l, res.Problems)
			}
		}
	}
}

func TestShortBetweenSDAAndUPDIIsFoundByTraffic(t *testing.T) {
	c := newCable()
	c.shorts = [][2]Line{{SDA, UPDI}}
	var edges Edges
	edges, _ = c.Traffic(UARTTraffic)
	if edges[SDA].Rising == 0 {
		t.Fatal("simulation: the short should carry UART traffic onto SDA")
	}
	res := Result{Problems: map[Line][]string{}}
	checkTraffic(&res, UARTTraffic, edges)
	if len(res.Problems[SDA]) == 0 {
		t.Fatalf("SDA picking up UART traffic not reported: %v", res.Problems)
	}
}

func TestQuietLineIsNoSignal(t *testing.T) {
	res := Result{Problems: map[Line][]string{}}
	var edges Edges
	edges[SDA].Rising, edges[SDA].Falling = 12, 12
	checkTraffic(&res, I2CTraffic, edges) // SCL saw nothing.
	if res.Failed() != SCL.String() {
		t.Fatalf("expected only SCL to fail, got %v", res.Problems)
	}
}

func TestShortToGNDIsFound(t *testing.T) {
	c := newCable()
	c.shorts = [][2]Line{{UPDI, GND}}
	res := run(t, c)
	if len(res.Problems[UPDI]) == 0 {
		t.Fatalf("UPDI shorted to GND not reported: %v", res.Problems)
	}
}

func TestNotPlugged(t *testing.T) {
	c := newCable()
	c.plugged = false
	_, err := Run(context.Background(), c, func(string, ...any) {})
	if !errors.Is(err, ErrNotPlugged) {
		t.Fatalf("expected ErrNotPlugged, got %v", err)
	}
	if c.wc || c.tx {
		t.Fatal("left lines driven high")
	}
}

func TestReportListsEveryLine(t *testing.T) {
	var lines []string
	c := newCable()
	c.broken[TX] = true
	if _, err := Run(context.Background(), c, func(f string, a ...any) {
		lines = append(lines, f)
	}); err != nil {
		t.Fatal(err)
	}
	if len(lines) != int(numLines) {
		t.Fatalf("expected a line per wire, got %d", len(lines))
	}
	if !strings.Contains(strings.Join(lines, "\n"), "FAIL") {
		t.Fatal("no failure reported")
	}
}
