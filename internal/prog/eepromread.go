package prog

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/TheCacophonyProject/tc2-hat-controller/eeprom"
	"github.com/TheCacophonyProject/tc2-hat-controller/i2crequest"
	"periph.io/x/conn/v3/i2c"
)

// Device is a kind of board, which says which EEPROM layout it should have.
type Device string

const (
	Camera  Device = "camera"
	Battery Device = "battery"
	Trap    Device = "trap"
)

// Layout is the EEPROM data version each device is programmed with.
func (d Device) Layout() byte {
	if d == Camera {
		return 2
	}
	return 1
}

// Lengths of each layout, including the first byte and the CRC.
var layoutLength = map[byte]int{
	1: 1 + 1 + 3 + 8 + 4 + 2,
	2: 1 + 1 + 3*4 + 1 + 8 + 4 + 2,
}

// Contents is everything on a programmed EEPROM.
type Contents struct {
	Layout byte
	// The PCB version, for layout 1.
	PCB eeprom.SemVer
	// The four PCB versions and audio only, for layout 2.
	MainPCB, PowerPCB, TouchPCB, MicPCB eeprom.SemVer
	AudioOnly                           bool

	ID   uint64
	Time time.Time

	CRC, CalculatedCRC uint16
	Raw                []byte
}

func (c *Contents) CRCOK() bool { return c.CRC == c.CalculatedCRC }

// ReadContents reads and decodes the EEPROM. A bad CRC still returns what was
// read, along with the error, so it can be looked at.
func ReadContents(bus i2c.Bus) (*Contents, error) {
	if bus == nil {
		return nil, ErrNoBus
	}
	if !EEPROMPresent(bus) {
		return nil, ErrNoChip
	}
	header, err := ReadEEPROM(bus, 2)
	if err != nil {
		return nil, err
	}
	length, ok := layoutLength[header[1]]
	if header[0] != eeprom.EEPROM_FIRST_BYTE || !ok {
		length = 2
	}
	data, err := ReadEEPROM(bus, length)
	if err != nil {
		return nil, err
	}
	return DecodeEEPROM(data)
}

// DecodeEEPROM decodes the bytes read from address 0.
func DecodeEEPROM(data []byte) (*Contents, error) {
	if len(data) < 2 {
		return nil, errors.New("too little data")
	}
	if data[0] == 0xFF && data[1] == 0xFF {
		return nil, errors.New("EEPROM is blank")
	}
	if data[0] != eeprom.EEPROM_FIRST_BYTE {
		return nil, fmt.Errorf("bad first byte %#02X, expected %#02X, so this isn't a programmed EEPROM", data[0], eeprom.EEPROM_FIRST_BYTE)
	}
	c := &Contents{Layout: data[1], Raw: data}
	length, ok := layoutLength[c.Layout]
	if !ok {
		return nil, fmt.Errorf("unknown EEPROM layout version %d", c.Layout)
	}
	if len(data) < length {
		return nil, fmt.Errorf("expected %d bytes, got %d", length, len(data))
	}
	semver := func(b []byte) eeprom.SemVer { return eeprom.SemVer{Major: b[0], Minor: b[1], Patch: b[2]} }
	rest := data[2:]
	switch c.Layout {
	case 1:
		c.PCB = semver(rest[0:3])
		rest = rest[3:]
	case 2:
		c.MainPCB = semver(rest[0:3])
		c.PowerPCB = semver(rest[3:6])
		c.TouchPCB = semver(rest[6:9])
		c.MicPCB = semver(rest[9:12])
		c.AudioOnly = rest[12] == 1
		rest = rest[13:]
	}
	c.ID = binary.BigEndian.Uint64(rest[0:8])
	c.Time = time.Unix(int64(binary.BigEndian.Uint32(rest[8:12])), 0)
	c.CRC = binary.BigEndian.Uint16(rest[12:14])
	c.CalculatedCRC = i2crequest.CalculateCRC(data[:length-2])
	c.Raw = data[:length]
	if !c.CRCOK() {
		return c, fmt.Errorf("CRC doesn't match (stored 0x%04X, calculated 0x%04X), the data may be corrupt", c.CRC, c.CalculatedCRC)
	}
	return c, nil
}

// Report lists every value, one per line. With a device given, it also says
// if the layout isn't the one that device is programmed with.
func (c *Contents) Report(d Device) string {
	var b strings.Builder
	row := func(name, format string, args ...any) {
		fmt.Fprintf(&b, "%-12s %s\n", name, fmt.Sprintf(format, args...))
	}
	v := func(s eeprom.SemVer) string { return fmt.Sprintf("v%d.%d.%d", s.Major, s.Minor, s.Patch) }

	layout := fmt.Sprintf("v%d", c.Layout)
	if d != "" && c.Layout != d.Layout() {
		layout += fmt.Sprintf(" (a %s should have v%d, is this the right board?)", d, d.Layout())
	}
	row("Layout", "%s", layout)
	switch c.Layout {
	case 1:
		row("PCB", "%s", v(c.PCB))
	case 2:
		row("Main PCB", "%s", v(c.MainPCB))
		row("Power PCB", "%s", v(c.PowerPCB))
		row("Touch PCB", "%s", v(c.TouchPCB))
		row("Mic PCB", "%s", v(c.MicPCB))
		audio := "no"
		if c.AudioOnly {
			audio = "yes (no Lepton module)"
		}
		row("Audio only", "%s", audio)
	}
	row("ID", "%d (%#x)", c.ID, c.ID)
	row("Programmed", "%s", c.Time.Local().Format("2006-01-02 15:04:05 MST"))
	if c.CRCOK() {
		row("CRC", "0x%04X ok", c.CRC)
	} else {
		row("CRC", "0x%04X BAD, calculated 0x%04X", c.CRC, c.CalculatedCRC)
	}
	row("Raw", "% x", c.Raw)
	return strings.TrimRight(b.String(), "\n")
}
