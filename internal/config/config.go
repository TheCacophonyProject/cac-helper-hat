// Package config holds the runtime configuration of the programmer: where the
// boards are connected and how to reach the tools used to program them.
package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v2"
)

// DefaultPath is where the config is read from when no other path is given.
const DefaultPath = "/etc/cacophony/cac-tool.yaml"

// DefaultStateDir is where downloaded firmware and other generated files live.
const DefaultStateDir = "/var/lib/cac-tool"

type Config struct {
	I2CBus   string   `yaml:"i2cBus"`
	StateDir string   `yaml:"stateDir"`
	Web      Web      `yaml:"web"`
	Attiny   Attiny   `yaml:"attiny"`
	RP2040   RP2040   `yaml:"rp2040"`
	Releases Releases `yaml:"releases"`
	HAT      HAT      `yaml:"hat"`
}

// HAT is how the helper HAT is wired to the Pi. Pins are BCM GPIO numbers,
// -1 turns that function off.
type HAT struct {
	// GPIO chip the pins are on. gpiochip0 on a Pi 3 or Zero 2 W.
	GPIOChip string `yaml:"gpioChip"`
	// Button that runs ButtonAction, so a job can be run without a terminal.
	Button int `yaml:"button"`
	// ButtonAction is the job the button runs, e.g. "battery-flash". See the
	// README for the job names. Empty means the button does nothing.
	ButtonAction string `yaml:"buttonAction"`
	// Status LEDs.
	LEDRed   int `yaml:"ledRed"`
	LEDGreen int `yaml:"ledGreen"`
	LEDBlue  int `yaml:"ledBlue"`
	// EEPROMWC drives the EEPROM write control pin on the cable low while an
	// EEPROM is written.
	EEPROMWC int `yaml:"eepromWC"`
	// SerialRX reads the target's TX pin with a software UART.
	SerialRX int `yaml:"serialRX"`
	// OLED is the little display showing what the HAT is doing.
	OLED OLED `yaml:"oled"`
	// CableTest is the TC2030 test pads (J3) the cable's pogo end is plugged
	// into to check it.
	CableTest CableTest `yaml:"cableTest"`
}

// OLED is the 128x32 SSD1306 on the I2C bus, at address 0x3C.
type OLED struct {
	Enabled bool `yaml:"enabled"`
	// Rotate turns the picture upside down.
	Rotate bool `yaml:"rotate"`
}

// CableTest is the GPIO each test pad on J3 is wired to, named after the
// signal on that pin of the TC2030 cable.
type CableTest struct {
	WC   int `yaml:"wc"`
	SDA  int `yaml:"sda"`
	TX   int `yaml:"tx"`
	SCL  int `yaml:"scl"`
	GND  int `yaml:"gnd"`
	UPDI int `yaml:"updi"`
}

// Web is the built in web server the whole thing is driven from.
type Web struct {
	// Address to listen on. Port 80 means the operator only has to type the
	// Pi's hostname.
	Address string `yaml:"address"`
}

type Attiny struct {
	// Device name passed to pymcuprog, e.g. "attiny1616".
	Device string `yaml:"device"`
	// UART used for UPDI programming.
	Port string `yaml:"port"`
	// Firmware is the .hex to program. Left empty the newest downloaded
	// release is used.
	Firmware string `yaml:"firmware"`
	// Fuses to write before the firmware, keyed by fuse offset.
	Fuses map[int]byte `yaml:"fuses"`
}

// RP2040 is programming and reading logs from an RP2040 over SWD, through
// the 3 pin JST SH header (J103), with openocd.
type RP2040 struct {
	// SWD pins, BCM GPIO numbers.
	SWCLK int `yaml:"swclk"`
	SWDIO int `yaml:"swdio"`
	// SWD clock in kHz.
	Speed int `yaml:"speed"`
	// Firmware is the .elf to flash and to decode logs with. Left empty the
	// one last uploaded on the web page is used.
	Firmware string `yaml:"firmware"`
	// RTTPort is the local port openocd serves the RTT log buffer on.
	RTTPort int `yaml:"rttPort"`
}

type Releases struct {
	// Check for new firmware releases on start up.
	CheckOnStart bool `yaml:"checkOnStart"`
	// Optional token, only needed if the GitHub rate limit becomes a problem.
	GithubToken string `yaml:"githubToken"`
}

func Default() *Config {
	return &Config{
		I2CBus:   "",
		StateDir: DefaultStateDir,
		Web: Web{
			Address: ":80",
		},
		Attiny: Attiny{
			Device: "attiny1616",
			Port:   "/dev/serial0",
		},
		RP2040: RP2040{
			SWCLK:   25,
			SWDIO:   24,
			Speed:   1000,
			RTTPort: 19021,
		},
		Releases: Releases{
			CheckOnStart: true,
		},
		HAT: HAT{
			GPIOChip:     "gpiochip0",
			Button:       21,
			ButtonAction: "battery-flash",
			LEDRed:       11,
			LEDGreen:     10,
			LEDBlue:      9,
			EEPROMWC:     4,
			SerialRX:     17,
			OLED:         OLED{Enabled: true},
			CableTest: CableTest{
				WC:   13,
				SDA:  16,
				TX:   12,
				SCL:  20,
				GND:  6,
				UPDI: 26,
			},
		},
	}
}

// Load reads the config from path, falling back to the defaults for anything
// that isn't set. A missing file is not an error, the defaults are used.
func Load(path string) (*Config, error) {
	c := Default()
	if path == "" {
		path = DefaultPath
	}
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return nil, err
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if c.Web.Address == "" {
		c.Web.Address = ":80"
	}
	if c.StateDir == "" {
		c.StateDir = DefaultStateDir
	}
	return c, nil
}
