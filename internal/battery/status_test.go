package battery

import (
	"encoding/binary"
	"testing"
)

func frame(payload []byte) []byte {
	out := append([]byte{statusCode}, payload...)
	return binary.LittleEndian.AppendUint16(out, crc16CCITT(payload))
}

func testPayload() []byte {
	p := make([]byte, statusPayloadLen)
	le := binary.LittleEndian
	p[0] = 123 // v1.2.3
	le.PutUint16(p[1:], 456)
	le.PutUint32(p[3:], 3600)
	le.PutUint16(p[7:], uint16(215))
	le.PutUint16(p[9:], uint16(0xFFFF-49)) // -5.0°C
	p[13] = 60
	le.PutUint16(p[14:], 3301)
	le.PutUint16(p[16:], 3302)
	le.PutUint16(p[18:], 3303)
	le.PutUint16(p[24:], 9906)
	le.PutUint16(p[26:], uint16(0xFFFF-99)) // -100mA
	p[31] = 3<<5 | 0xB<<1                   // fastChargeCC, directFromVBUS
	p[30] = 1 << 3                          // power good
	p[35] = 0x0A                            // UV + SCD
	p[39] = 1
	return p
}

func TestFramerDecodes(t *testing.T) {
	// Noise, a stray 0x90 and a truncated frame before the real one.
	stream := []byte{0x00, 0x90, 0x12, 0xFF}
	stream = append(stream, frame(testPayload())[:10]...)
	stream = append(stream, frame(testPayload())...)

	var f Framer
	var got []*Status
	for _, b := range stream {
		if s := f.Feed(b); s != nil {
			got = append(got, s)
		}
	}
	if len(got) != 1 {
		t.Fatalf("got %d statuses, want 1", len(got))
	}
	s := got[0]
	checks := []struct {
		name      string
		got, want any
	}{
		{"firmware", s.Firmware, "v1.2.3"},
		{"id", s.BatteryID, uint16(456)},
		{"seconds", s.Seconds, uint32(3600)},
		{"aht", s.TempAHT(), 21.5},
		{"bq76920", s.TempBQ76920(), -5.0},
		{"cell3", s.Cell3mV, uint16(3303)},
		{"ibat", s.IbatmA, int16(-100)},
		{"direction", s.Direction(), "discharging"},
		{"charging", s.ChargingStatus, "fastChargeCC"},
		{"vbus", s.VbusStatus, "directFromVBUS"},
		{"powerGood", s.PowerGood, true},
		{"heater", s.HeaterOn, true},
		{"faults", len(s.Faults), 2},
	}
	for _, c := range checks {
		if c.got != c.want {
			t.Errorf("%s: got %v want %v", c.name, c.got, c.want)
		}
	}
	if s.Faults[0] != "SCD" || s.Faults[1] != "UV" {
		t.Errorf("faults: got %v want [SCD UV]", s.Faults)
	}
}

func TestFramerBackToBack(t *testing.T) {
	var f Framer
	n := 0
	for range 3 {
		for _, b := range frame(testPayload()) {
			if f.Feed(b) != nil {
				n++
			}
		}
	}
	if n != 3 {
		t.Fatalf("got %d statuses, want 3", n)
	}
}

func TestFramerRejectsBadCRC(t *testing.T) {
	bad := frame(testPayload())
	bad[5] ^= 0x01
	var f Framer
	for _, b := range bad {
		if f.Feed(b) != nil {
			t.Fatal("decoded a frame with a bad CRC")
		}
	}
	if f.CRCErrors == 0 {
		t.Fatal("CRC error not counted")
	}
}
