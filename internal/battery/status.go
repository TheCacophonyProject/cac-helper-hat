// Package battery decodes the status messages the solar battery's ATtiny1616
// sends on its serial output.
//
// Ported from solar-battery-tester-code (client/cmd/solar-battery-tester/battery_serial.go).
// The layout must match the serial writes in solar-battery-firmware.
package battery

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

const (
	// Baud is the rate the battery sends at.
	Baud = 9600

	statusCode       = 0x90
	statusPayloadLen = 40 // Bytes after the 0x90 code byte.
	statusCRCLen     = 2  // CRC-16 after the payload, little endian.
	statusFrameLen   = 1 + statusPayloadLen + statusCRCLen
)

// Status is the 0x90 message, sent every 10 seconds. The payload is 40 bytes,
// little endian with no padding (Python struct "<BHIhhhBHHHHHHhh5s4sB").
type Status struct {
	FWVersion     uint8   `json:"fwVersionRaw"` // major*100 + minor*10 + patch
	BatteryID     uint16  `json:"batteryID"`    // From the EEPROM, the label on the box.
	Seconds       uint32  `json:"seconds"`      // Since boot.
	TempAHTdC     int16   `json:"tempAHTdC"`    // AHT20, °C × 10.
	TempBQ76920dC int16   `json:"tempBQ76920dC"`
	TempBQ25798dC int16   `json:"tempBQ25798dC"`
	HumidityPct   uint8   `json:"humidityPct"` // AHT20.
	Cell1mV       uint16  `json:"cell1mV"`
	Cell2mV       uint16  `json:"cell2mV"`
	Cell3mV       uint16  `json:"cell3mV"`
	VbusmV        uint16  `json:"vbusmV"` // Input bus.
	IbusmA        uint16  `json:"ibusmA"`
	VbatmV        uint16  `json:"vbatmV"` // Pack.
	IbatmA        int16   `json:"ibatmA"` // Positive charging, negative discharging.
	IbatCCmA      int16   `json:"ibatCCmA"`
	ChgStat       [5]byte `json:"chgStat"` // BQ25798 REG1B..REG1F (STATUS_0..4).
	BQStat        [4]byte `json:"bqStat"`  // BQ76920 SYS_STAT, CELLBAL1, SYS_CTRL1, SYS_CTRL2.
	HeaterOn      bool    `json:"heaterOn"`

	// Decoded from the status registers above.
	Firmware                 string   `json:"firmware"`
	ChargingStatus           string   `json:"chargingStatus"`
	VbusStatus               string   `json:"vbusStatus"`
	PowerGood                bool     `json:"powerGood"`
	ChargerThermalRegulation bool     `json:"chargerThermalRegulation"`
	ChargerVBatPresent       bool     `json:"chargerVBatPresent"`
	Faults                   []string `json:"faults"` // BQ76920 UV/OV/SCD/OCD.
}

func (s *Status) TempAHT() float64     { return float64(s.TempAHTdC) / 10 }
func (s *Status) TempBQ76920() float64 { return float64(s.TempBQ76920dC) / 10 }
func (s *Status) TempBQ25798() float64 { return float64(s.TempBQ25798dC) / 10 }

// Direction is "charging", "discharging" or "idle".
func (s *Status) Direction() string {
	switch {
	case s.IbatmA > 0:
		return "charging"
	case s.IbatmA < 0:
		return "discharging"
	}
	return "idle"
}

func (s Status) String() string {
	faults := "OK"
	if len(s.Faults) > 0 {
		faults = strings.Join(s.Faults, " ")
	}
	return fmt.Sprintf(
		"id=%d fw=%s up=%s heater=%t\n"+
			"  temp:  aht=%.1f°C bq76920=%.1f°C bq25798=%.1f°C humidity=%d%%\n"+
			"  cells: %dmV %dmV %dmV\n"+
			"  vbat=%dmV ibat=%dmA (%s) ibat_cc=%dmA\n"+
			"  vbus=%dmV ibus=%dmA vbusStatus=%s powerGood=%t\n"+
			"  charging=%s thermalReg=%t vbatPresent=%t bq=%s",
		s.BatteryID, s.Firmware, time.Duration(s.Seconds)*time.Second, s.HeaterOn,
		s.TempAHT(), s.TempBQ76920(), s.TempBQ25798(), s.HumidityPct,
		s.Cell1mV, s.Cell2mV, s.Cell3mV,
		s.VbatmV, s.IbatmA, s.Direction(), s.IbatCCmA,
		s.VbusmV, s.IbusmA, s.VbusStatus, s.PowerGood,
		s.ChargingStatus, s.ChargerThermalRegulation, s.ChargerVBatPresent, faults,
	)
}

// Framer pulls status messages out of the byte stream. Anything that isn't a
// valid message is skipped, so it resyncs after noise or a partial message.
type Framer struct {
	buf []byte
	// CRCErrors counts frames that started with 0x90 but failed the CRC.
	// Some of these are just a 0x90 in the middle of other data.
	CRCErrors int
}

// Feed adds a byte and returns a status if it completed one.
func (f *Framer) Feed(b byte) *Status {
	f.buf = append(f.buf, b)
	for len(f.buf) > 0 {
		if f.buf[0] != statusCode {
			f.buf = f.buf[1:]
			continue
		}
		if len(f.buf) < statusFrameLen {
			return nil
		}
		payload := f.buf[1 : 1+statusPayloadLen]
		want := binary.LittleEndian.Uint16(f.buf[1+statusPayloadLen : statusFrameLen])
		if crc16CCITT(payload) != want {
			// Try again from the next byte, the real start may be inside.
			f.CRCErrors++
			f.buf = f.buf[1:]
			continue
		}
		s := parsePayload(payload)
		f.buf = append(f.buf[:0], f.buf[statusFrameLen:]...)
		return s
	}
	return nil
}

// crc16CCITT is CRC-16/CCITT-FALSE (poly 0x1021, init 0xFFFF, no reflection),
// matching crc16CCITT() in the firmware's util.h.
func crc16CCITT(data []byte) uint16 {
	crc := uint16(0xFFFF)
	for _, b := range data {
		crc ^= uint16(b) << 8
		for range 8 {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}

func parsePayload(d []byte) *Status {
	le := binary.LittleEndian
	s := &Status{
		FWVersion:     d[0],
		BatteryID:     le.Uint16(d[1:3]),
		Seconds:       le.Uint32(d[3:7]),
		TempAHTdC:     int16(le.Uint16(d[7:9])),
		TempBQ76920dC: int16(le.Uint16(d[9:11])),
		TempBQ25798dC: int16(le.Uint16(d[11:13])),
		HumidityPct:   d[13],
		Cell1mV:       le.Uint16(d[14:16]),
		Cell2mV:       le.Uint16(d[16:18]),
		Cell3mV:       le.Uint16(d[18:20]),
		VbusmV:        le.Uint16(d[20:22]),
		IbusmA:        le.Uint16(d[22:24]),
		VbatmV:        le.Uint16(d[24:26]),
		IbatmA:        int16(le.Uint16(d[26:28])),
		IbatCCmA:      int16(le.Uint16(d[28:30])),
		HeaterOn:      d[39] != 0,
	}
	copy(s.ChgStat[:], d[30:35])
	copy(s.BQStat[:], d[35:39])

	s.Firmware = fmt.Sprintf("v%d.%d.%d", s.FWVersion/100, (s.FWVersion/10)%10, s.FWVersion%10)
	s.ChargingStatus = chargingStatus(s.ChgStat[1] >> 5)
	s.VbusStatus = vbusStatus((s.ChgStat[1] >> 1) & 0x0F)
	s.PowerGood = bit(s.ChgStat[0], 3)
	s.ChargerThermalRegulation = bit(s.ChgStat[2], 2)
	s.ChargerVBatPresent = bit(s.ChgStat[2], 0)
	for i, name := range []string{"OCD", "SCD", "OV", "UV"} {
		if bit(s.BQStat[0], i) {
			s.Faults = append(s.Faults, name)
		}
	}
	return s
}

func bit(b byte, i int) bool { return (b>>i)&1 == 1 }

// See the charge states in figure 9-10 of the BQ25798 datasheet.
func chargingStatus(v byte) string {
	names := []string{
		"notCharging", "trickleCharge", "preCharge", "fastChargeCC",
		"taperChargeCV", "reserved", "topOffTimerActivatedCharging", "chargeTerminationDone",
	}
	if int(v) < len(names) {
		return names[v]
	}
	return "unknown"
}

func vbusStatus(v byte) string {
	names := map[byte]string{
		0x0: "noInput",
		0x1: "usbSDP(500mA)",
		0x2: "usbCDP(1.5A)",
		0x3: "usbDCP(3.25A)",
		0x4: "hvdcp(1.5A)",
		0x5: "unknownAdaptor(3A)",
		0x6: "nonStandardAdaptor",
		0x7: "otg",
		0x8: "notQualifiedAdaptor",
		0xB: "directFromVBUS",
		0xC: "backupMode",
	}
	if name, ok := names[v]; ok {
		return name
	}
	return "reserved"
}
