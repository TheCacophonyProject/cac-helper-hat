package prog

import (
	"bufio"
	"context"
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
)

// RP2040 programs an RP2040 and reads its logs over SWD, through the 3 pin
// JST SH header on the HAT, using openocd. It works the same way as the
// camera does it in tc2-hat-rp2040 and tc2-agent.
type RP2040 struct {
	conf     config.RP2040
	stateDir string
}

func NewRP2040(conf config.RP2040, stateDir string) *RP2040 {
	return &RP2040{conf: conf, stateDir: stateDir}
}

// Same settings as the camera's /etc/cacophony/raspberrypi-swd.cfg, which
// works with the openocd that apt installs.
const swdInterface = `# Written by cac-tool from the rp2040 section of its config.
adapter driver bcm2835gpio
bcm2835gpio_speed_coeffs 146203 36
bcm2835gpio_swd_nums %d %d
transport select swd
adapter speed %d
`

// interfaceConfig writes the openocd interface file for the configured pins
// and returns its path.
func (r *RP2040) interfaceConfig() (string, error) {
	if r.conf.SWCLK < 0 || r.conf.SWDIO < 0 {
		return "", errors.New("no SWD pins set, see rp2040.swclk and rp2040.swdio in the config")
	}
	if err := os.MkdirAll(r.stateDir, 0755); err != nil {
		return "", err
	}
	path := filepath.Join(r.stateDir, "rp2040-swd.cfg")
	data := fmt.Sprintf(swdInterface, r.conf.SWCLK, r.conf.SWDIO, max(r.conf.Speed, 1))
	return path, os.WriteFile(path, []byte(data), 0644)
}

func (r *RP2040) openocdArgs(cfg string, commands ...string) []string {
	args := []string{"-f", cfg, "-f", "target/rp2040.cfg"}
	for _, c := range commands {
		args = append(args, "-c", c)
	}
	return args
}

// openocd prints these as it goes, which is enough for a progress bar.
var flashSteps = []struct {
	marker   string
	progress float64
	status   string
}{
	{"** Programming Started **", 0.1, "Writing flash"},
	{"** Programming Finished **", 0.6, ""},
	{"** Verify Started **", 0.65, "Verifying"},
	{"** Verified OK **", 0.95, ""},
	{"** Resetting Target **", 1, "Resetting"},
}

// Flash writes elfPath to the RP2040's flash, verifies it and resets it.
func (r *RP2040) Flash(ctx context.Context, elfPath string, status StatusFunc, progress Progress) error {
	if err := CheckELF(elfPath); err != nil {
		return err
	}
	cfg, err := r.interfaceConfig()
	if err != nil {
		return err
	}
	status("Flashing %s", filepath.Base(elfPath))
	// openocd narrates everything on stderr. Keep the lines that say how it
	// is going, and turn the markers into progress.
	quiet := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		for _, step := range flashSteps {
			if strings.Contains(line, step.marker) {
				if progress != nil {
					progress(step.progress)
				}
				if step.status != "" {
					status("%s", step.status)
				}
				return
			}
		}
		if strings.HasPrefix(line, "Error") || strings.HasPrefix(line, "Warn") || strings.HasPrefix(line, "**") {
			status("%s", line)
		}
	}
	err = runCommand(ctx, quiet, "openocd", r.openocdArgs(cfg,
		fmt.Sprintf("program {%s} verify reset exit", elfPath))...)
	if err != nil {
		return fmt.Errorf("%w\nCheck the SWD cable is plugged into the HAT (J103) and the RP2040 is powered", err)
	}
	status("Flashed and verified")
	return nil
}

// CheckELF makes sure path is an ARM ELF, so a wrong file is caught before
// openocd gets to it.
func CheckELF(path string) error {
	if path == "" {
		return errors.New("no RP2040 firmware, upload an .elf on the RP2040 tab or use --elf")
	}
	f, err := elf.Open(path)
	if err != nil {
		return fmt.Errorf("%s is not an ELF file: %w", path, err)
	}
	defer f.Close()
	if f.Machine != elf.EM_ARM {
		return fmt.Errorf("%s is for %s, not an RP2040", path, f.Machine)
	}
	return nil
}

// Where openocd looks for the RTT control block when there is no ELF to say
// where it is: all of the RP2040's RAM.
const (
	rp2040RAM     = 0x20000000
	rp2040RAMSize = 0x42000
	// Size of the SEGGER RTT control block, when its address is known.
	rttBlockSize = 0x30
)

// rttTarget works out where the log buffer is, and whether the logs are defmt
// frames that need decoding with the ELF or plain text.
func rttTarget(elfPath string, raw bool) (addr, size uint64, defmt bool, err error) {
	if elfPath == "" {
		return rp2040RAM, rp2040RAMSize, false, nil
	}
	f, err := elf.Open(elfPath)
	if err != nil {
		return 0, 0, false, fmt.Errorf("%s is not an ELF file: %w", elfPath, err)
	}
	defer f.Close()
	defmt = f.Section(".defmt") != nil && !raw
	syms, err := f.Symbols()
	if err == nil {
		for _, s := range syms {
			if s.Name == "_SEGGER_RTT" {
				return s.Value, rttBlockSize, defmt, nil
			}
		}
	}
	// The address moves between builds, so it's worth having, but openocd
	// can still find it by searching.
	return rp2040RAM, rp2040RAMSize, defmt, nil
}

// How long openocd gets to find the log buffer. It can't while something
// else is using the SWD pins, or while the RP2040 is held in reset.
const rttAttachTimeout = 30 * time.Second

// Logs streams the RP2040's RTT log output, one line at a time, until ctx is
// done or the link drops (the RP2040 resetting does that).
//
// Firmware built with defmt (like the camera's) is decoded with defmt-print
// and the ELF that is flashed. Anything else, or with raw set, is passed
// through as text. With no ELF the whole of RAM is searched for the buffer.
func (r *RP2040) Logs(ctx context.Context, elfPath string, raw bool, line func(string)) error {
	addr, size, defmt, err := rttTarget(elfPath, raw)
	if err != nil {
		return err
	}
	if defmt {
		if _, err := exec.LookPath("defmt-print"); err != nil {
			return errors.New("defmt-print is not installed (cargo install defmt-print), or read the logs raw")
		}
	}
	cfg, err := r.interfaceConfig()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	port := r.conf.RTTPort
	cmd := exec.CommandContext(ctx, "openocd", r.openocdArgs(cfg,
		"init",
		// Left polling, openocd re-examines the cores every time the firmware
		// resets, which floods the output and the SWD pins.
		"poll off",
		fmt.Sprintf(`rtt setup %#x %#x "SEGGER RTT"`, addr, size),
		"rtt polling_interval 20",
		"rtt start",
		fmt.Sprintf("rtt server start %d 0", port),
	)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return errors.New("openocd is not installed")
		}
		return err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	var attached, broken atomic.Bool
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		watchOpenOCD(stderr, &attached, &broken, line)
	}()

	// openocd opens the port even when it never finds the buffer, so wait for
	// it to say it has.
	deadline := time.Now().Add(rttAttachTimeout)
	for !attached.Load() {
		select {
		case <-ctx.Done():
			return nil
		case <-exited:
			return errors.New("openocd stopped, check the SWD cable is plugged into the HAT (J103) and the RP2040 is powered")
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return errors.New("openocd could not find the RP2040's log buffer (SWD busy, the RP2040 in reset, or no RTT in the firmware)")
		}
	}

	conn, err := dialRTT(ctx, port)
	if err != nil {
		return err
	}
	defer conn.Close()
	go func() {
		<-ctx.Done()
		conn.Close()
	}()

	var src io.Reader = conn
	if defmt {
		dec := exec.CommandContext(ctx, "defmt-print", "-e", elfPath)
		dec.Stdin = conn
		out, err := dec.StdoutPipe()
		if err != nil {
			return err
		}
		dec.Stderr = dec.Stdout // Decode errors say the ELF doesn't match, worth seeing.
		if err := dec.Start(); err != nil {
			return err
		}
		defer func() {
			cancel()
			_ = dec.Wait()
		}()
		src = out
	}

	lines := make(chan string)
	readErr := make(chan error, 1)
	go func() {
		s := bufio.NewScanner(src)
		for s.Scan() {
			select {
			case lines <- strings.TrimRight(s.Text(), "\r"):
			case <-ctx.Done():
				return
			}
		}
		readErr <- s.Err()
	}()

	check := time.NewTicker(time.Second)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case l := <-lines:
			line(l)
		case <-readErr:
			if ctx.Err() != nil {
				return nil
			}
			return errors.New("the RTT connection closed")
		case <-exited:
			return errors.New("openocd stopped")
		case <-check.C:
			// The socket goes quiet rather than closing when the RP2040
			// resets, so watch what openocd says instead.
			if broken.Load() {
				return errors.New("lost the RP2040's log buffer, it probably reset")
			}
		}
	}
}

// watchOpenOCD reads openocd's stderr, noting when it finds the log buffer and
// when it loses it, and passes on errors and warnings without repeats.
func watchOpenOCD(r io.Reader, attached, broken *atomic.Bool, line func(string)) {
	s := bufio.NewScanner(r)
	previous := ""
	for s.Scan() {
		l := strings.TrimSpace(s.Text())
		switch {
		case strings.Contains(l, "Control block found"):
			attached.Store(true)
		case strings.HasPrefix(l, "Error:") && strings.Contains(l, "rtt:"):
			broken.Store(true)
		case !strings.HasPrefix(l, "Error:") && !strings.HasPrefix(l, "Warn :"):
			continue
		}
		if l != previous {
			line("openocd: " + l)
			previous = l
		}
	}
}

func dialRTT(ctx context.Context, port int) (net.Conn, error) {
	// openocd binds IPv4 only, so not "localhost".
	address := fmt.Sprintf("127.0.0.1:%d", port)
	deadline := time.Now().Add(10 * time.Second)
	for {
		var d net.Dialer
		conn, err := d.DialContext(ctx, "tcp", address)
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil || time.Now().After(deadline) {
			return nil, fmt.Errorf("could not reach openocd's RTT server: %w", err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}
