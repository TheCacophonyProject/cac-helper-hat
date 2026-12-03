package main

import (
	"context"
	"fmt"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/display"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/hat"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/programmer"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/web"
)

// What the LEDs show. The same as the old battery-programmer, so anyone used
// to that knows what they mean.
var (
	ledReady   = hat.Pattern{Colour: hat.Red, Interval: 500 * time.Millisecond}
	ledRunning = hat.Pattern{Colour: hat.Blue, Interval: 500 * time.Millisecond}
	ledDone    = hat.Pattern{Colour: hat.Green}
	ledFailed  = hat.Pattern{Colour: hat.White, Interval: 250 * time.Millisecond}
)

const (
	showDoneFor   = 3 * time.Second
	showFailedFor = 10 * time.Second
	// While ready, the display swaps between what the button does and the
	// address of the web page.
	idleSwap = 4 * time.Second
)

// serve runs the web interface, the HAT button, the status LEDs and the
// display.
func serve(ctx context.Context, p *programmer.Programmer) error {
	conf := p.Conf.HAT
	srv := web.NewServer(p)

	if a := conf.ButtonAction; a != "" && !slices.Contains(srv.JobNames(), a) {
		return fmt.Errorf("hat.buttonAction %q isn't a job, use one of: %s", a, strings.Join(srv.JobNames(), ", "))
	}

	// The HAT hardware is a nice to have here: the web page works without it,
	// so problems are logged rather than stopping the service.
	leds, err := hat.OpenLEDs(conf.GPIOChip, conf.LEDRed, conf.LEDGreen, conf.LEDBlue)
	if err != nil {
		log.Print(err)
	}
	go leds.Run(ctx)

	var oled *display.OLED
	if conf.OLED.Enabled {
		if oled, err = display.Open(p.Bus, conf.OLED.Rotate, &p.I2CLock); err != nil {
			log.Print(err)
		}
	}
	go oled.Run(ctx)

	go showJobs(ctx, srv, leds, oled, conf.ButtonAction)

	go func() {
		err := hat.WatchButton(ctx, conf.GPIOChip, conf.Button, func() {
			if conf.ButtonAction == "" {
				return
			}
			log.Printf("Button pressed, running %s", conf.ButtonAction)
			if err := srv.StartJob(conf.ButtonAction); err != nil {
				log.Printf("Button: %v", err)
			}
		})
		if err != nil {
			log.Print(err)
		}
	}()

	p.UpdateOnStart()
	return srv.ListenAndServe(ctx, p.Conf.Web.Address)
}

// showJobs keeps the LEDs and the display in step with the job runner,
// whether the job was started from the button or the page.
func showJobs(ctx context.Context, srv *web.Server, leds *hat.LEDs, oled *display.OLED, buttonAction string) {
	runner := srv.Runner()
	idle := 0
	showReady := func() {
		leds.Set(ledReady)
		screen := display.Screen{Title: "Ready", Progress: -1}
		if buttonAction != "" {
			screen.Title = srv.JobTitle(buttonAction)
		}
		ip := programmer.IPAddress()
		if buttonAction != "" && (idle%2 == 0 || ip == "") {
			screen.Line = "Press the button"
		} else if ip != "" {
			screen.Line = ip
		}
		idle++
		oled.Show(screen)
	}

	changed := runner.Changed()
	for {
		job := runner.Snapshot()

		var revert, swap <-chan time.Time
		last := ""
		if n := len(job.Lines); n > 0 {
			last = job.Lines[n-1]
		}
		switch {
		case job.Running:
			leds.Set(ledRunning)
			oled.Show(display.Screen{Title: job.Name, Line: last, Progress: max(job.Progress, 0)})
		case job.ID == 0:
			showReady()
			swap = time.After(idleSwap)
		case job.Error != "":
			leds.Set(ledFailed)
			oled.Show(display.Screen{Title: "FAILED " + job.Name, Line: job.Error, Progress: -1})
			revert = time.After(showFailedFor)
		default:
			leds.Set(ledDone)
			oled.Show(display.Screen{Title: "Done " + job.Name, Line: last, Progress: 1})
			revert = time.After(showDoneFor)
		}

		select {
		case <-ctx.Done():
			return
		case <-changed:
			changed = runner.Changed()
		case <-swap:
		case <-revert:
			// Back to ready until something changes.
			if !waitShowingReady(ctx, changed, showReady) {
				return
			}
			changed = runner.Changed()
		}
	}
}

// waitShowingReady keeps the ready screen up until changed fires. It returns
// false if ctx finished first.
func waitShowingReady(ctx context.Context, changed <-chan struct{}, showReady func()) bool {
	for {
		showReady()
		select {
		case <-ctx.Done():
			return false
		case <-changed:
			return true
		case <-time.After(idleSwap):
		}
	}
}
