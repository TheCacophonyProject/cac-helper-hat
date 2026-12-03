package programmer

import "testing"

func TestNewerVersion(t *testing.T) {
	tests := []struct {
		latest, current string
		want            bool
	}{
		{"v1.2.3", "1.2.3", false},
		{"v1.2.4", "1.2.3", true},
		{"v1.3.0", "1.2.9", true},
		{"v2.0.0", "1.9.9", true},
		{"v1.2.3", "1.2.4", false},
		{"v1.2.3", "1.2.3~SNAPSHOT-abc123", true},
		{"v1.2.3", "<not set>", false},
		{"nightly", "1.2.3", false},
	}
	for _, tt := range tests {
		if got := newerVersion(tt.latest, tt.current); got != tt.want {
			t.Errorf("newerVersion(%q, %q) = %v, want %v", tt.latest, tt.current, got, tt.want)
		}
	}
}
