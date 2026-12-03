package prog

import (
	"os"
	"strings"
	"testing"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
)

func TestSWDConfigUsesTheConfiguredPins(t *testing.T) {
	r := NewRP2040(config.RP2040{SWCLK: 25, SWDIO: 24, Speed: 500}, t.TempDir())
	path, err := r.interfaceConfig()
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	for _, want := range []string{"bcm2835gpio_swd_nums 25 24", "adapter speed 500", "transport select swd"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q in:\n%s", want, data)
		}
	}
}

func TestNoELFSearchesAllOfRAMAsText(t *testing.T) {
	addr, size, defmt, err := rttTarget("", false)
	if err != nil || addr != rp2040RAM || size != rp2040RAMSize || defmt {
		t.Fatalf("got %#x %#x %v %v", addr, size, defmt, err)
	}
}

func TestCheckELFExplainsAMissingFile(t *testing.T) {
	if err := CheckELF(""); err == nil || !strings.Contains(err.Error(), "upload") {
		t.Fatalf("got %v", err)
	}
}
