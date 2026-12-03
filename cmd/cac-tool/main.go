// Command cac-tool programs and debugs Cacophony products from a Raspberry Pi
// with the Cac helper HAT on it.
//
// Run with no subcommand it is the service: it serves the web page everything
// can be driven from, and runs the configured job when the HAT button is
// pressed, showing progress on the HAT's LEDs. The subcommands do the same
// jobs from a terminal.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/alexflint/go-arg"
	"periph.io/x/conn/v3/i2c/i2creg"
	"periph.io/x/host/v3"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/programmer"
)

var version = "<not set>"

type EEPROMVersionCmd struct {
	PCB string `arg:"--pcb,required" help:"PCB version, formatted as v#.#.#"`
	ID  uint64 `arg:"--id,required" help:"Device ID, matching the label on the box"`
}

type TC2EEPROMCmd struct {
	Main      string `arg:"--main,required" help:"Main PCB version, formatted as v#.#.#"`
	Power     string `arg:"--power,required" help:"Power PCB version, formatted as v#.#.#"`
	Touch     string `arg:"--touch,required" help:"Touch PCB version, formatted as v#.#.#"`
	Mic       string `arg:"--mic,required" help:"Microphone PCB version, formatted as v#.#.#"`
	AudioOnly bool   `arg:"--audio-only" help:"Device only makes audio recordings (no Lepton module)"`
}

type TC2Cmd struct {
	EEPROM *TC2EEPROMCmd `arg:"subcommand:eeprom" help:"Program the camera EEPROM"`
	Read   *struct{}     `arg:"subcommand:read" help:"Show everything on the camera EEPROM"`
}

type FlashCmd struct {
	Hex string `arg:"--hex" help:"Hex file to flash, defaults to the latest downloaded solar-battery-firmware release"`
}

type SerialCmd struct {
	Raw bool `arg:"--raw" help:"Also print the raw bytes as they arrive"`
	Pin int  `arg:"--pin" default:"-1" help:"GPIO to read instead of hat.serialRX from the config"`
}

type BatteryCmd struct {
	EEPROM *EEPROMVersionCmd `arg:"subcommand:eeprom" help:"Program the solar battery EEPROM"`
	Read   *struct{}         `arg:"subcommand:read" help:"Show everything on the solar battery EEPROM"`
	Flash  *FlashCmd         `arg:"subcommand:flash" help:"Flash the ATtiny1616 over UPDI"`
	Check  *struct{}         `arg:"subcommand:check" help:"Check the ATtiny1616 answers over UPDI, without changing anything"`
	Serial *SerialCmd        `arg:"subcommand:serial" help:"Read the battery's serial output"`
}

type TrapCmd struct {
	EEPROM *EEPROMVersionCmd `arg:"subcommand:eeprom" help:"Program the trap EEPROM"`
	Read   *struct{}         `arg:"subcommand:read" help:"Show everything on the trap EEPROM"`
}

type RP2040FlashCmd struct {
	ELF string `arg:"--elf" help:"ELF to flash, defaults to the one last uploaded on the web page"`
}

type RP2040LogsCmd struct {
	ELF string `arg:"--elf" help:"ELF that is on the RP2040, to decode defmt logs, defaults to the one last uploaded on the web page"`
	Raw bool   `arg:"--raw" help:"Print the log buffer as text, without decoding defmt"`
}

type RP2040Cmd struct {
	Flash *RP2040FlashCmd `arg:"subcommand:flash" help:"Flash the RP2040 over SWD"`
	Logs  *RP2040LogsCmd  `arg:"subcommand:logs" help:"Read the RP2040's RTT logs over SWD"`
}

type UpdateCmd struct {
	Self  bool `arg:"--self" help:"Also install a newer cac-tool if there is one"`
	Force bool `arg:"--force" help:"With --self, reinstall even if not newer"`
}

type Args struct {
	Config  string      `arg:"--config" help:"Path to the config file"`
	Address string      `arg:"--address" help:"Address the web interface listens on, overrides the config"`
	TC2     *TC2Cmd     `arg:"subcommand:tc2" help:"Thermal camera"`
	Battery *BatteryCmd `arg:"subcommand:battery" help:"Solar battery"`
	Trap    *TrapCmd    `arg:"subcommand:trap" help:"Trap"`
	RP2040  *RP2040Cmd  `arg:"subcommand:rp2040" help:"RP2040 on the SWD header (camera, spool)"`
	Cable   *struct{}   `arg:"subcommand:cable" help:"Check the pogo pin cable, with its pogo end on the HAT's test pads"`
	Read    *struct{}   `arg:"subcommand:read" help:"Show everything on the connected EEPROM, whatever the board"`
	Update  *UpdateCmd  `arg:"subcommand:update" help:"Download the latest firmware releases"`
}

func (Args) Version() string { return version }

func (Args) Description() string {
	return "Programs and debugs Cacophony products from the Cac helper HAT.\n" +
		"With no subcommand it serves the web interface and watches the HAT button."
}

func main() {
	if err := runMain(); err != nil {
		log.Fatal(err)
	}
}

func runMain() error {
	args := Args{}
	parser := arg.MustParse(&args)

	// A product with no job given, e.g. "cac-tool battery", shows its help.
	names := parser.SubcommandNames()
	if len(names) == 1 && names[0] != "read" && names[0] != "update" && names[0] != "cable" {
		_ = parser.WriteHelpForSubcommand(os.Stdout, names...)
		os.Exit(2)
	}

	conf, err := config.Load(args.Config)
	if err != nil {
		return err
	}
	if args.Address != "" {
		conf.Web.Address = args.Address
	}

	if _, err := host.Init(); err != nil {
		return err
	}
	bus, err := i2creg.Open(conf.I2CBus)
	if err != nil {
		// Without I2C the EEPROM jobs can't run, but the others still can,
		// so carry on with a warning.
		log.Printf("could not open I2C: %v", err)
		bus = nil
	} else {
		defer bus.Close()
	}

	p := programmer.New(conf, bus, version)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch {
	case args.TC2 != nil:
		if args.TC2.Read != nil {
			return readEEPROM(p, prog.Camera)
		}
		return programCamera(ctx, p, args.TC2.EEPROM)
	case args.Battery != nil:
		return runBattery(ctx, p, args.Battery)
	case args.Trap != nil:
		if args.Trap.Read != nil {
			return readEEPROM(p, prog.Trap)
		}
		return programDevice(ctx, p, "trap", args.Trap.EEPROM)
	case args.RP2040 != nil:
		return runRP2040(ctx, p, args.RP2040)
	case args.Cable != nil:
		return p.CableTest(ctx, prog.LogStatus, nil)
	case args.Read != nil:
		return readEEPROM(p, "")
	case args.Update != nil:
		if err := p.UpdateAll(ctx, prog.LogStatus, nil); err != nil {
			return err
		}
		if args.Update.Self {
			return p.InstallSelfUpdate(ctx, prog.LogStatus, args.Update.Force)
		}
		return nil
	}
	return serve(ctx, p)
}

func runBattery(ctx context.Context, p *programmer.Programmer, c *BatteryCmd) error {
	switch {
	case c.EEPROM != nil:
		return programDevice(ctx, p, "battery", c.EEPROM)
	case c.Read != nil:
		return readEEPROM(p, prog.Battery)
	case c.Flash != nil:
		if c.Flash.Hex != "" {
			p.Conf.Attiny.Firmware = c.Flash.Hex
			p.Attiny.SetFirmware(c.Flash.Hex)
		}
		return p.ProgramAttiny(ctx, prog.LogStatus, nil)
	case c.Check != nil:
		if err := p.CheckAttiny(ctx, prog.LogStatus, nil); err != nil {
			return err
		}
		log.Println("ATtiny1616 answered")
		return nil
	case c.Serial != nil:
		return readSerial(ctx, p, c.Serial)
	}
	return nil
}

func runRP2040(ctx context.Context, p *programmer.Programmer, c *RP2040Cmd) error {
	switch {
	case c.Flash != nil:
		if c.Flash.ELF != "" {
			p.Conf.RP2040.Firmware = c.Flash.ELF
		}
		return p.FlashRP2040(ctx, prog.LogStatus, nil)
	case c.Logs != nil:
		elf := p.RP2040Firmware()
		if c.Logs.ELF != "" {
			elf = c.Logs.ELF
		}
		if elf == "" && !c.Logs.Raw {
			log.Print("No ELF, so searching RAM for the log buffer and printing it as text")
		}
		log.Print("Reading the RP2040 logs over SWD, Ctrl-C to stop")
		// Keep going through resets and reprogramming, like the page does.
		for {
			err := p.RP2040.Logs(ctx, elf, c.Logs.Raw, func(line string) { fmt.Println(line) })
			if ctx.Err() != nil {
				return nil
			}
			log.Printf("%v, trying again", err)
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(5 * time.Second):
			}
		}
	}
	return nil
}

// readEEPROM prints everything on the EEPROM. A bad CRC still prints what was
// read before failing.
func readEEPROM(p *programmer.Programmer, device prog.Device) error {
	report, err := p.ReadEEPROM(device)
	if report != "" {
		fmt.Println(report)
	}
	return err
}

func readSerial(ctx context.Context, p *programmer.Programmer, c *SerialCmd) error {
	pin := p.Conf.HAT.SerialRX
	if c.Pin >= 0 {
		pin = c.Pin
	}
	if pin < 0 {
		return fmt.Errorf("no serial pin, set hat.serialRX in the config or use --pin")
	}
	log.Printf("Reading the battery serial output on GPIO%d, Ctrl-C to stop", pin)
	return programmer.ReadSerial(ctx, p.Conf.HAT.GPIOChip, pin, func(m programmer.SerialMessage) {
		switch {
		case m.Status != nil:
			fmt.Printf("%s %s\n", m.Time.Format("15:04:05"), m.Status)
		case c.Raw && len(m.Raw) > 0:
			fmt.Printf("%s raw % x\n", m.Time.Format("15:04:05"), m.Raw)
		}
	})
}

func programCamera(ctx context.Context, p *programmer.Programmer, c *TC2EEPROMCmd) error {
	fields := []struct {
		name  string
		value string
		dst   *programmer.SemVer
	}{
		{"--main", c.Main, &p.State.Camera.MainPCB},
		{"--power", c.Power, &p.State.Camera.PowerPCB},
		{"--touch", c.Touch, &p.State.Camera.TouchPCB},
		{"--mic", c.Mic, &p.State.Camera.MicPCB},
	}
	for _, f := range fields {
		v, err := programmer.ParseSemVer(f.value)
		if err != nil {
			return fmt.Errorf("%s: %w", f.name, err)
		}
		f.dst.SemVer = v
	}
	p.State.Camera.AudioOnly = c.AudioOnly
	return p.ProgramCameraEEPROM(ctx, prog.LogStatus, nil)
}

func programDevice(ctx context.Context, p *programmer.Programmer, kind string, c *EEPROMVersionCmd) error {
	d, err := p.State.Device(kind)
	if err != nil {
		return err
	}
	v, err := programmer.ParseSemVer(c.PCB)
	if err != nil {
		return fmt.Errorf("--pcb: %w", err)
	}
	if c.ID == 0 {
		return fmt.Errorf("--id must be more than 0")
	}
	d.PCB.SemVer = v
	d.ID = c.ID
	return p.ProgramDeviceEEPROM(ctx, kind, prog.LogStatus, nil)
}
