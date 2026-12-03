package prog

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
)

// AttinyProgrammer flashes the ATtiny1616 on the solar battery over UPDI using
// pymcuprog on the Pi's UART.
type AttinyProgrammer struct {
	conf config.Attiny
}

func NewAttiny(conf config.Attiny) *AttinyProgrammer {
	return &AttinyProgrammer{conf: conf}
}

// Firmware is the hex file that will be programmed.
func (p *AttinyProgrammer) Firmware() string { return p.conf.Firmware }

// SetFirmware points the programmer at a different hex file, used after a new
// release has been downloaded.
func (p *AttinyProgrammer) SetFirmware(path string) { p.conf.Firmware = path }

// Ping checks the chip can be talked to before doing anything destructive.
func (p *AttinyProgrammer) Ping(ctx context.Context, status StatusFunc) error {
	return p.run(ctx, status, "ping")
}

// Program erases the chip, writes any configured fuses and then the firmware,
// verifying as it goes.
func (p *AttinyProgrammer) Program(ctx context.Context, status StatusFunc, progress Progress) error {
	if p.conf.Firmware == "" {
		return fmt.Errorf("no ATtiny firmware selected")
	}
	if _, err := os.Stat(p.conf.Firmware); err != nil {
		return fmt.Errorf("firmware %s: %w", p.conf.Firmware, err)
	}

	steps := []struct {
		name string
		fn   func() error
	}{
		{"Checking chip", func() error { return p.run(ctx, status, "ping") }},
		{"Erasing", func() error { return p.run(ctx, status, "erase") }},
		{"Writing fuses", func() error { return p.writeFuses(ctx, status) }},
		{"Writing firmware", func() error {
			return p.run(ctx, status, "write", "--verify", "-f", p.conf.Firmware)
		}},
	}
	for i, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		status("%s", step.name)
		if progress != nil {
			progress(float64(i) / float64(len(steps)))
		}
		if err := step.fn(); err != nil {
			return err
		}
	}
	if progress != nil {
		progress(1)
	}
	return nil
}

func (p *AttinyProgrammer) writeFuses(ctx context.Context, status StatusFunc) error {
	if len(p.conf.Fuses) == 0 {
		return nil
	}
	offsets := make([]int, 0, len(p.conf.Fuses))
	for offset := range p.conf.Fuses {
		offsets = append(offsets, offset)
	}
	sort.Ints(offsets)
	for _, offset := range offsets {
		value := p.conf.Fuses[offset]
		err := p.run(ctx, status, "write", "-m", "fuses",
			"-o", fmt.Sprintf("%d", offset),
			"-l", fmt.Sprintf("0x%02X", value))
		if err != nil {
			return fmt.Errorf("writing fuse %d: %w", offset, err)
		}
	}
	return nil
}

func (p *AttinyProgrammer) run(ctx context.Context, status StatusFunc, args ...string) error {
	base := []string{"-d", p.conf.Device, "-t", "uart", "-u", p.conf.Port}
	return runCommand(ctx, status, "pymcuprog", append(base, args...)...)
}
