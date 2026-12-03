// Package programmer holds the jobs the programmer can run against a board.
// It is deliberately free of any user interface so the web handlers, and the
// command line, can both drive it.
package programmer

import (
	"context"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"

	"periph.io/x/conn/v3/i2c"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/cabletest"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/hat"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/releases"
)

// BatteryFirmwareRepo is where the ATtiny firmware comes from.
const BatteryFirmwareRepo = "solar-battery-firmware"

// Programmer ties the config, the board connections and the downloaded
// firmware together.
type Programmer struct {
	Conf   *config.Config
	Bus    i2c.Bus
	State  *State
	Store  *releases.Store
	Attiny *prog.AttinyProgrammer
	RP2040 *prog.RP2040
	Serial *SerialMonitor
	// RP2040Logs shares the RP2040's log output with the web page.
	RP2040Logs *LogMonitor
	Version    string

	// I2CLock is held by anything that needs the I2C bus left alone: the
	// cable test holds SDA and SCL low, which would garble anything else.
	I2CLock sync.Mutex
}

// New builds a Programmer from the config. bus may be nil, in which case the
// EEPROM jobs report that there is no I2C rather than failing at start up.
func New(conf *config.Config, bus i2c.Bus, version string) *Programmer {
	p := &Programmer{
		Conf:    conf,
		Bus:     bus,
		State:   LoadState(conf.StateDir),
		Store:   releases.NewStore(conf.StateDir, conf.Releases.GithubToken),
		Attiny:  prog.NewAttiny(conf.Attiny),
		RP2040:  prog.NewRP2040(conf.RP2040, conf.StateDir),
		Serial:  NewSerialMonitor(conf.HAT.GPIOChip, conf.HAT.SerialRX),
		Version: version,
	}
	p.RP2040Logs = NewLogMonitor(func(ctx context.Context, line func(string)) error {
		return p.RP2040.Logs(ctx, p.RP2040Firmware(), false, line)
	})
	return p
}

//
// Jobs
//

// ProgramCameraEEPROM writes the camera EEPROM from the current state.
func (p *Programmer) ProgramCameraEEPROM(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	if err := prog.CheckClock(); err != nil {
		return err
	}
	c := p.State.Camera
	status("Writing camera EEPROM")
	data := prog.CameraData{
		MainPCB:   c.MainPCB.SemVer,
		PowerPCB:  c.PowerPCB.SemVer,
		TouchPCB:  c.TouchPCB.SemVer,
		MicPCB:    c.MicPCB.SemVer,
		AudioOnly: c.AudioOnly,
	}.Bytes()
	if err := p.writeEEPROM(ctx, data, status, progress); err != nil {
		return err
	}
	status("EEPROM written and verified")
	return nil
}

// ProgramDeviceEEPROM writes a battery or trap EEPROM. On success the device
// ID steps up by one so the next board off the line is ready to go.
func (p *Programmer) ProgramDeviceEEPROM(ctx context.Context, kind string, status prog.StatusFunc, progress prog.Progress) error {
	d, err := p.State.Device(kind)
	if err != nil {
		return err
	}
	if err := prog.CheckClock(); err != nil {
		return err
	}
	if d.ID == 0 {
		return fmt.Errorf("set the device ID first")
	}
	status("Writing %s EEPROM, ID %d", kind, d.ID)
	data := prog.SimpleData{PCB: d.PCB.SemVer, ID: d.ID}.Bytes()
	if err := p.writeEEPROM(ctx, data, status, progress); err != nil {
		return err
	}
	d.ID++
	p.Save()
	status("EEPROM written and verified, next ID is %d", d.ID)
	return nil
}

// writeEEPROM writes and verifies the EEPROM with the write control pin on
// the cable held low, which newer boards need before they accept a write.
func (p *Programmer) writeEEPROM(ctx context.Context, data []byte, status prog.StatusFunc, progress prog.Progress) error {
	release, err := hat.EEPROMWriteEnable(p.Conf.HAT.GPIOChip, p.Conf.HAT.EEPROMWC)
	if err != nil {
		status("Could not drive the EEPROM WC pin, trying anyway: %v", err)
	}
	defer release()
	return prog.WriteEEPROM(ctx, p.Bus, data, progress)
}

// ProgramAttiny flashes the ATtiny1616 on a solar battery.
func (p *Programmer) ProgramAttiny(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	if err := p.refreshAttinyFirmware(); err != nil {
		return err
	}
	status("Programming %s", p.Attiny.Firmware())
	return p.Attiny.Program(ctx, status, progress)
}

// CheckAttiny pings the chip over UPDI without changing anything on it.
func (p *Programmer) CheckAttiny(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	return p.Attiny.Ping(ctx, status)
}

// FlashRP2040 programs the RP2040 over SWD. The page stops reading its logs
// while this runs, since both need the SWD pins.
func (p *Programmer) FlashRP2040(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	resume := p.RP2040Logs.Pause()
	defer resume()
	return p.RP2040.Flash(ctx, p.RP2040Firmware(), status, progress)
}

// CableTest checks the pogo pin cable, with its pogo end pressed onto the
// test pads on the HAT.
func (p *Programmer) CableTest(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	hat := p.Conf.HAT
	bench, err := cabletest.OpenGPIO(hat.GPIOChip, hat.CableTest, hat.EEPROMWC, hat.SerialRX,
		map[cabletest.Traffic]func() error{
			cabletest.I2CTraffic:  cabletest.SendI2C(p.Bus),
			cabletest.UARTTraffic: cabletest.SendUART(p.Conf.Attiny.Port),
		})
	if err != nil {
		return err
	}
	defer bench.Close()
	p.I2CLock.Lock()
	defer p.I2CLock.Unlock()

	status("Testing the cable")
	res, err := cabletest.Run(ctx, bench, status)
	if err != nil {
		return err
	}
	if !res.OK() {
		return fmt.Errorf("cable failed on %s", res.Failed())
	}
	status("Every wire got through")
	return nil
}

// ReadEEPROM decodes the EEPROM of the connected board and lists every
// value. device is what the board should be, or "" for any. A bad CRC returns
// the values along with the error.
func (p *Programmer) ReadEEPROM(device prog.Device) (string, error) {
	p.I2CLock.Lock()
	defer p.I2CLock.Unlock()
	c, err := prog.ReadContents(p.Bus)
	if c == nil {
		return "", err
	}
	return c.Report(device), err
}

// EEPROMPresent reports whether a board is answering on the bus.
func (p *Programmer) EEPROMPresent() bool {
	p.I2CLock.Lock()
	defer p.I2CLock.Unlock()
	return prog.EEPROMPresent(p.Bus)
}

//
// Firmware
//

// UpdateAll refreshes every firmware the programmer can flash.
func (p *Programmer) UpdateAll(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
	var errs []string
	repos := []string{BatteryFirmwareRepo}
	for i, repo := range repos {
		if _, err := p.Store.Update(ctx, repo, assetMatcher(repo), status); err != nil {
			errs = append(errs, err.Error())
		}
		if progress != nil {
			progress(float64(i+1) / float64(len(repos)))
		}
	}
	if err := p.RefreshFirmware(); err != nil {
		errs = append(errs, err.Error())
	}
	// A failed check for a new cac-tool shouldn't fail the firmware update.
	if rel, newer, err := p.CheckSelfUpdate(ctx); err != nil {
		status("Could not check for a new cac-tool: %v", err)
	} else if newer {
		status("cac-tool %s is available (running %s), install it with: sudo cac-tool update --self", rel.TagName, p.Version)
	} else {
		status("cac-tool is up to date (%s)", p.Version)
	}
	if len(errs) > 0 {
		return fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return nil
}

// UpdateRepo refreshes one repo's firmware.
func (p *Programmer) UpdateRepo(ctx context.Context, repo string, status prog.StatusFunc) error {
	if _, err := p.Store.Update(ctx, repo, assetMatcher(repo), status); err != nil {
		return err
	}
	return p.RefreshFirmware()
}

// RefreshFirmware points the programmers at whatever has been downloaded,
// unless the config names a file explicitly.
func (p *Programmer) RefreshFirmware() error {
	return p.refreshAttinyFirmware()
}

func (p *Programmer) refreshAttinyFirmware() error {
	if p.Conf.Attiny.Firmware != "" {
		return nil // Explicitly configured, leave it alone.
	}
	hex := p.Store.FindFile(BatteryFirmwareRepo, ".hex")
	if hex == "" {
		return fmt.Errorf("no battery firmware downloaded, check for updates")
	}
	p.Attiny.SetFirmware(hex)
	return nil
}

// FirmwareVersions is what is currently downloaded, for showing on the page.
func (p *Programmer) FirmwareVersions() map[string]string {
	return map[string]string{
		BatteryFirmwareRepo: p.Store.Current(BatteryFirmwareRepo),
		"rp2040":            p.RP2040FirmwareName(),
	}
}

// UpdateOnStart pulls new firmware in the background so the programmer is
// ready without anyone asking it to check.
func (p *Programmer) UpdateOnStart() {
	if err := p.RefreshFirmware(); err != nil {
		log.Printf("firmware not ready: %v", err)
	}
	if !p.Conf.Releases.CheckOnStart {
		return
	}
	go func() {
		if err := p.UpdateAll(context.Background(), prog.LogStatus, nil); err != nil {
			log.Printf("checking for updates: %v", err)
		}
	}()
}

func (p *Programmer) Save() {
	if err := p.State.Save(); err != nil {
		log.Printf("saving state: %v", err)
	}
}

//
// Helpers
//

func assetMatcher(repo string) func(string) bool {
	switch repo {
	case BatteryFirmwareRepo:
		return func(name string) bool { return strings.HasSuffix(name, ".hex") }
	default:
		return func(string) bool { return false }
	}
}

// IPAddress is shown on the page so someone can find the Pi again, and so the
// address to bookmark is obvious.
func IPAddress() string {
	out, err := exec.Command("hostname", "-I").Output()
	if err != nil {
		return ""
	}
	fields := strings.Fields(string(out))
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// Reboot and Shutdown let the operator power the Pi down properly from the
// page rather than pulling the plug.
func Reboot() error   { return exec.Command("systemctl", "reboot").Run() }
func Shutdown() error { return exec.Command("systemctl", "poweroff").Run() }
