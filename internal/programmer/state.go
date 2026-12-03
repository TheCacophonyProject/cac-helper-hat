package programmer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/TheCacophonyProject/tc2-hat-controller/eeprom"
)

// State is the values the operator last entered. It is saved so that after
// programming a run of boards nothing has to be typed in again, and so the
// versions survive a power cycle.
type State struct {
	Camera  Camera  `json:"camera"`
	Battery *Device `json:"battery"`
	Trap    *Device `json:"trap"`

	mu   sync.Mutex
	path string
}

type Camera struct {
	MainPCB   SemVer `json:"mainPCB"`
	PowerPCB  SemVer `json:"powerPCB"`
	TouchPCB  SemVer `json:"touchPCB"`
	MicPCB    SemVer `json:"micPCB"`
	AudioOnly bool   `json:"audioOnly"`
}

type Device struct {
	PCB SemVer `json:"pcb"`
	ID  uint64 `json:"id"`
}

// SemVer is eeprom.SemVer that reads and writes as "v1.2.3" in JSON, which is
// what the version fields on the page send.
type SemVer struct {
	eeprom.SemVer
}

func (v SemVer) String() string {
	return fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
}

func (v SemVer) MarshalJSON() ([]byte, error) {
	return json.Marshal(v.String())
}

func (v *SemVer) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	parsed, err := ParseSemVer(s)
	if err != nil {
		return err
	}
	v.SemVer = parsed
	return nil
}

// ParseSemVer accepts "v1.2.3" or "1.2.3". The version in the EEPROM is three
// bytes, so each part has to fit in one.
func ParseSemVer(s string) (eeprom.SemVer, error) {
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(s), "v"), ".")
	if len(parts) != 3 {
		return eeprom.SemVer{}, fmt.Errorf("%q is not a version like v1.2.3", s)
	}
	var out [3]byte
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 255 {
			return eeprom.SemVer{}, fmt.Errorf("%q is not a version like v1.2.3, each part must be 0 to 255", s)
		}
		out[i] = byte(n)
	}
	return eeprom.SemVer{Major: out[0], Minor: out[1], Patch: out[2]}, nil
}

// LoadState reads the saved values from the state directory. Anything missing
// is left at zero, which is what a brand new programmer starts with.
func LoadState(stateDir string) *State {
	s := &State{
		Battery: &Device{},
		Trap:    &Device{},
		path:    filepath.Join(stateDir, "last-values.json"),
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return s
	}
	_ = json.Unmarshal(data, s)
	if s.Battery == nil {
		s.Battery = &Device{}
	}
	if s.Trap == nil {
		s.Trap = &Device{}
	}
	return s
}

// Device returns the saved values for "battery" or "trap".
func (s *State) Device(kind string) (*Device, error) {
	switch kind {
	case "battery":
		return s.Battery, nil
	case "trap":
		return s.Trap, nil
	}
	return nil, fmt.Errorf("unknown device %q", kind)
}

// Save writes the values back. A failure only means the values won't be there
// next boot, so callers log it rather than stopping.
func (s *State) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, data, 0644)
}
