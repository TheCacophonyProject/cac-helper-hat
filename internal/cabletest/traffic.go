package cabletest

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
	"periph.io/x/conn/v3/i2c"
)

// trafficAddress is an I2C address nothing on the HAT or a board answers to
// (the OLED is 0x3C, EEPROMs 0x50). It goes out as 10101010, so SDA toggles
// on every bit, and every transaction is just NACKed.
const trafficAddress = 0x55

// SendI2C clocks a run of transactions out on the bus. They all fail, since
// nothing answers, which is fine: the edges are all that matter.
func SendI2C(bus i2c.Bus) func() error {
	return func() error {
		if bus == nil {
			return errors.New("no I2C bus")
		}
		for range 20 {
			_ = bus.Tx(trafficAddress, []byte{0x55}, nil)
		}
		return nil
	}
}

// SendUART writes 0x55 bytes out of the UART used for UPDI. At 9600 baud
// each one is ten edges, slow enough for every edge to be seen.
func SendUART(port string) func() error {
	return func() error {
		f, err := os.OpenFile(port, os.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK, 0)
		if err != nil {
			return fmt.Errorf("opening %s: %w", port, err)
		}
		defer f.Close()
		fd := int(f.Fd())
		t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err != nil {
			return fmt.Errorf("%s: %w", port, err)
		}
		// Raw 8N1 at 9600.
		t.Iflag &^= unix.IGNBRK | unix.BRKINT | unix.PARMRK | unix.ISTRIP | unix.INLCR | unix.IGNCR | unix.ICRNL | unix.IXON
		t.Oflag &^= unix.OPOST
		t.Lflag &^= unix.ECHO | unix.ECHONL | unix.ICANON | unix.ISIG | unix.IEXTEN
		t.Cflag &^= unix.CSIZE | unix.PARENB | unix.CSTOPB | unix.CBAUD
		t.Cflag |= unix.CS8 | unix.CREAD | unix.CLOCAL | unix.B9600
		t.Ispeed, t.Ospeed = unix.B9600, unix.B9600
		if err := unix.IoctlSetTermios(fd, unix.TCSETS, t); err != nil {
			return fmt.Errorf("%s: %w", port, err)
		}
		data := make([]byte, 16)
		for i := range data {
			data[i] = 0x55
		}
		if _, err := f.Write(data); err != nil {
			return fmt.Errorf("writing to %s: %w", port, err)
		}
		// Wait for it to go out: TCSBRK with a non zero argument is tcdrain.
		if err := unix.IoctlSetInt(fd, unix.TCSBRK, 1); err != nil {
			time.Sleep(time.Duration(len(data)) * 2 * time.Millisecond)
		}
		// The bytes echo back on RX through R1, drop them.
		_ = unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH)
		return nil
	}
}
