package prog

import (
	"context"
	"strings"
	"testing"

	"github.com/TheCacophonyProject/tc2-hat-controller/eeprom"
	"periph.io/x/conn/v3/physic"
)

// fakeEEPROM is a stand in for the 24C02 style chip on the boards.
type fakeEEPROM struct {
	mem     [256]byte
	present bool
}

func newFakeEEPROM() *fakeEEPROM {
	f := &fakeEEPROM{present: true}
	for i := range f.mem {
		f.mem[i] = 0xFF
	}
	return f
}

func (f *fakeEEPROM) String() string { return "fake" }

func (f *fakeEEPROM) SetSpeed(physic.Frequency) error { return nil }

func (f *fakeEEPROM) Tx(addr uint16, w, r []byte) error {
	if !f.present || addr != eeprom.EEPROM_ADDRESS {
		return errNoAck
	}
	if len(w) == 0 {
		return errNoAck
	}
	offset := int(w[0])
	if len(w) > 1 {
		copy(f.mem[offset:], w[1:])
	}
	if len(r) > 0 {
		copy(r, f.mem[offset:])
	}
	return nil
}

var errNoAck = errNoAckType{}

type errNoAckType struct{}

func (errNoAckType) Error() string { return "no ack" }

func TestReadBackEveryCameraValue(t *testing.T) {
	bus := newFakeEEPROM()
	data := CameraData{
		MainPCB:   eeprom.SemVer{Major: 1, Minor: 2, Patch: 3},
		PowerPCB:  eeprom.SemVer{Major: 4, Minor: 5, Patch: 6},
		TouchPCB:  eeprom.SemVer{Major: 7, Minor: 8, Patch: 9},
		MicPCB:    eeprom.SemVer{Major: 10, Minor: 11, Patch: 12},
		AudioOnly: true,
	}.Bytes()
	if err := WriteEEPROM(context.Background(), bus, data, nil); err != nil {
		t.Fatal(err)
	}
	c, err := ReadContents(bus)
	if err != nil {
		t.Fatal(err)
	}
	if c.Layout != 2 || c.MainPCB.Minor != 2 || c.PowerPCB.Patch != 6 || c.TouchPCB.Major != 7 ||
		c.MicPCB.Patch != 12 || !c.AudioOnly || c.ID == 0 || !c.CRCOK() {
		t.Fatalf("decoded wrong: %+v", c)
	}
	report := c.Report(Camera)
	for _, want := range []string{"Main PCB     v1.2.3", "Power PCB    v4.5.6", "Touch PCB    v7.8.9",
		"Mic PCB      v10.11.12", "Audio only   yes", "ok", "Raw          ca 02"} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
	if strings.Contains(report, "right board") {
		t.Errorf("camera layout flagged on a camera:\n%s", report)
	}
}

func TestReadBackEveryDeviceValue(t *testing.T) {
	bus := newFakeEEPROM()
	data := SimpleData{PCB: eeprom.SemVer{Major: 0, Minor: 3, Patch: 1}, ID: 4321}.Bytes()
	if err := WriteEEPROM(context.Background(), bus, data, nil); err != nil {
		t.Fatal(err)
	}
	c, err := ReadContents(bus)
	if err != nil {
		t.Fatal(err)
	}
	report := c.Report(Battery)
	for _, want := range []string{"Layout       v1", "PCB          v0.3.1", "ID           4321 (0x10e1)", "Programmed"} {
		if !strings.Contains(report, want) {
			t.Errorf("report missing %q:\n%s", want, report)
		}
	}
	// Read as a camera, it says the layout is wrong for one.
	if !strings.Contains(c.Report(Camera), "is this the right board") {
		t.Error("battery layout not flagged when read as a camera")
	}
}

func TestBadCRCStillShowsTheValues(t *testing.T) {
	bus := newFakeEEPROM()
	data := SimpleData{PCB: eeprom.SemVer{Major: 0, Minor: 3, Patch: 1}, ID: 7}.Bytes()
	if err := WriteEEPROM(context.Background(), bus, data, nil); err != nil {
		t.Fatal(err)
	}
	bus.mem[5] ^= 0xFF // Corrupt a byte of the ID.
	c, err := ReadContents(bus)
	if err == nil || !strings.Contains(err.Error(), "CRC") {
		t.Fatalf("expected a CRC error, got %v", err)
	}
	if c == nil || !strings.Contains(c.Report(Trap), "BAD") {
		t.Fatal("values not returned with the CRC error")
	}
}

func TestReadBlankChip(t *testing.T) {
	bus := newFakeEEPROM()
	if _, err := ReadContents(bus); err == nil || !strings.Contains(err.Error(), "blank") {
		t.Fatalf("expected a blank EEPROM error, got %v", err)
	}
}

func TestWriteWithNoChip(t *testing.T) {
	bus := newFakeEEPROM()
	bus.present = false
	err := WriteEEPROM(context.Background(), bus, []byte{1, 2, 3}, nil)
	if err != ErrNoChip {
		t.Fatalf("expected ErrNoChip, got %v", err)
	}
}

func TestProgressReachesOne(t *testing.T) {
	bus := newFakeEEPROM()
	last := 0.0
	data := SimpleData{ID: 1}.Bytes()
	if err := WriteEEPROM(context.Background(), bus, data, func(f float64) { last = f }); err != nil {
		t.Fatal(err)
	}
	if last != 1 {
		t.Fatalf("progress finished at %v", last)
	}
}
