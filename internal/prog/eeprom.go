// Package prog holds the things the programmer can actually do to a board.
package prog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/TheCacophonyProject/tc2-hat-controller/eeprom"
	"periph.io/x/conn/v3/i2c"
)

// The EEPROM chips used only accept a write within a single 16 byte page.
const eepromPageLength = 16

// ErrNoChip is returned when nothing answers at the EEPROM address, which
// nearly always means the board isn't plugged in properly.
var ErrNoChip = errors.New("no EEPROM found, check the board is connected")

// ErrNoBus is returned when the I2C bus could not be opened at start up.
var ErrNoBus = errors.New("no I2C bus available")

// Progress reports how far through a job we are, 0 to 1.
type Progress func(float64)

// WriteEEPROM writes data from address 0 and reads it back to check it.
func WriteEEPROM(ctx context.Context, bus i2c.Bus, data []byte, progress Progress) error {
	if bus == nil {
		return ErrNoBus
	}
	if !EEPROMPresent(bus) {
		return ErrNoChip
	}
	for i := 0; i < len(data); i += eepromPageLength {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(i+eepromPageLength, len(data))
		page := append([]byte{byte(i)}, data[i:end]...)
		if err := bus.Tx(eeprom.EEPROM_ADDRESS, page, nil); err != nil {
			return fmt.Errorf("%w\nOn v0.7.0 and later the EEPROM WC pad must be pulled to ground to allow writing", err)
		}
		// The chip is busy for up to 5ms after a page write.
		time.Sleep(10 * time.Millisecond)
		if progress != nil {
			progress(float64(end) / float64(len(data)) * 0.8)
		}
	}

	readBack, err := ReadEEPROM(bus, len(data))
	if err != nil {
		return err
	}
	if !bytes.Equal(data, readBack) {
		return errors.New("data read back from the EEPROM doesn't match what was written")
	}
	if progress != nil {
		progress(1)
	}
	return nil
}

// ReadEEPROM reads length bytes from address 0.
func ReadEEPROM(bus i2c.Bus, length int) ([]byte, error) {
	if bus == nil {
		return nil, ErrNoBus
	}
	data := make([]byte, 0, length)
	for i := 0; i < length; i += eepromPageLength {
		readLen := min(eepromPageLength, length-i)
		r := make([]byte, readLen)
		if err := bus.Tx(eeprom.EEPROM_ADDRESS, []byte{byte(i)}, r); err != nil {
			return nil, err
		}
		data = append(data, r...)
		time.Sleep(time.Millisecond)
	}
	return data, nil
}

// EEPROMPresent reports whether a chip acknowledges at the EEPROM address.
func EEPROMPresent(bus i2c.Bus) bool {
	if bus == nil {
		return false
	}
	return bus.Tx(eeprom.EEPROM_ADDRESS, []byte{0}, make([]byte, 1)) == nil
}

// CameraData is everything programmed into a camera's EEPROM.
type CameraData struct {
	MainPCB   eeprom.SemVer
	PowerPCB  eeprom.SemVer
	TouchPCB  eeprom.SemVer
	MicPCB    eeprom.SemVer
	AudioOnly bool
}

// Bytes builds the EEPROM payload. The ID is generated and the time comes from
// the system clock, so the clock needs to be right (see CheckClock).
func (d CameraData) Bytes() []byte {
	e := &eeprom.EepromDataV2{
		Version:       2,
		MainPCB:       d.MainPCB,
		PowerPCB:      d.PowerPCB,
		TouchPCB:      d.TouchPCB,
		MicrophonePCB: d.MicPCB,
		AudioOnly:     d.AudioOnly,
		ID:            eeprom.GenerateRandomID(),
		Time:          time.Now().Truncate(time.Second),
	}
	return e.WriteData()
}

// SimpleData is the EEPROM layout used by the battery and the trap: one PCB
// version plus an ID that the operator types in to match the box.
type SimpleData struct {
	PCB eeprom.SemVer
	ID  uint64
}

func (d SimpleData) Bytes() []byte {
	e := &eeprom.EepromDataV1{
		Version: 1,
		Major:   d.PCB.Major,
		Minor:   d.PCB.Minor,
		Patch:   d.PCB.Patch,
		ID:      d.ID,
		Time:    time.Now().Truncate(time.Second),
	}
	return e.WriteData()
}

// CheckClock fails if the system clock hasn't been set, because the time goes
// into the EEPROM and can't be corrected later.
func CheckClock() error {
	if time.Now().Year() < 2024 {
		return errors.New("system clock is not set, connect to the internet for NTP")
	}
	return nil
}
