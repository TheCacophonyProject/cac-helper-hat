// Package display draws on the HAT's 0.91" 128x32 OLED: two lines of text and
// a progress bar, so what the HAT is doing can be seen without the web page.
package display

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"periph.io/x/conn/v3/i2c"
	"periph.io/x/devices/v3/ssd1306"
	"periph.io/x/devices/v3/ssd1306/image1bit"
)

// Screen is what to show.
type Screen struct {
	Title string
	Line  string
	// Progress from 0 to 1 draws a bar along the bottom, below 0 hides it.
	Progress float64
}

const (
	width  = 128
	height = 32
	// basicfont's 7x13 fits two lines of 18 characters with room for a bar.
	maxChars = width / 7
	// Drawing a frame over I2C takes a while, so a chatty job doesn't get
	// every status line drawn.
	minInterval = 100 * time.Millisecond
)

// OLED is the display. A nil *OLED does nothing, so callers don't need to
// check whether there is one.
type OLED struct {
	dev  *ssd1306.Dev
	lock sync.Locker

	mu      sync.Mutex
	pending *Screen
	wake    chan struct{}
}

// Open sets the display up. lock is held while drawing, so anything that
// needs the I2C bus quiet (the cable test pulls SDA low) can stop it.
func Open(bus i2c.Bus, rotate bool, lock sync.Locker) (*OLED, error) {
	if bus == nil {
		return nil, fmt.Errorf("OLED: no I2C bus")
	}
	lock.Lock()
	dev, err := ssd1306.NewI2C(bus, &ssd1306.Opts{
		W:                width,
		H:                height,
		Sequential:       true,
		MirrorVertical:   rotate,
		MirrorHorizontal: rotate,
	})
	lock.Unlock()
	if err != nil {
		return nil, fmt.Errorf("OLED: %w", err)
	}
	return &OLED{dev: dev, lock: lock, wake: make(chan struct{}, 1)}, nil
}

// Show changes what is on the display. It returns straight away, the drawing
// happens in Run.
func (o *OLED) Show(s Screen) {
	if o == nil {
		return
	}
	o.mu.Lock()
	o.pending = &s
	o.mu.Unlock()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

// Run draws until ctx is done, then blanks the display.
func (o *OLED) Run(ctx context.Context) {
	if o == nil {
		<-ctx.Done()
		return
	}
	defer func() {
		o.lock.Lock()
		_ = o.dev.Halt()
		o.lock.Unlock()
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		}
		o.mu.Lock()
		s := o.pending
		o.pending = nil
		o.mu.Unlock()
		if s == nil {
			continue
		}
		img := Render(*s)
		o.lock.Lock()
		_ = o.dev.Draw(img.Bounds(), img, image.Point{})
		o.lock.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-time.After(minInterval):
		}
	}
}

// Render draws a screen into a frame for the display.
func Render(s Screen) *image1bit.VerticalLSB {
	img := image1bit.NewVerticalLSB(image.Rect(0, 0, width, height))
	d := font.Drawer{Dst: img, Src: &image.Uniform{C: image1bit.On}, Face: basicfont.Face7x13}
	text := func(str string, baseline int) {
		d.Dot = fixed.P(0, baseline)
		d.DrawString(fit(str))
	}
	text(s.Title, 11)
	text(s.Line, 24)
	if s.Progress >= 0 {
		filled := int(min(s.Progress, 1) * width)
		for x := range width {
			for y := 28; y < height; y++ {
				// An outline, filled up to the progress.
				edge := y == 28 || y == height-1 || x == 0 || x == width-1
				if edge || x < filled {
					img.SetBit(x, y, image1bit.On)
				}
			}
		}
	}
	return img
}

// fit cuts a line to what fits, keeping the start, which is what says what it
// is about.
func fit(s string) string {
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	return string(r[:maxChars-1]) + "~"
}
