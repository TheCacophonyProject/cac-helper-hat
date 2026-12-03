package programmer

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/releases"
)

// SelfRepo is where cac-tool itself is released.
const SelfRepo = "cac-helper-hat"

// CheckSelfUpdate looks for a cac-tool release newer than the one running.
func (p *Programmer) CheckSelfUpdate(ctx context.Context) (*releases.Release, bool, error) {
	rel, err := p.Store.Latest(ctx, SelfRepo)
	if err != nil {
		return nil, false, err
	}
	return rel, newerVersion(rel.TagName, p.Version), nil
}

// InstallSelfUpdate downloads the newest cac-tool .deb and installs it. dpkg
// is started as its own systemd unit, because installing restarts the
// cac-tool service and that would otherwise kill dpkg part way through when
// this is run from the service.
func (p *Programmer) InstallSelfUpdate(ctx context.Context, status prog.StatusFunc, force bool) error {
	rel, newer, err := p.CheckSelfUpdate(ctx)
	if err != nil {
		return err
	}
	if !newer && !force {
		status("cac-tool is up to date (%s, latest release %s)", p.Version, rel.TagName)
		return nil
	}
	var asset *releases.Asset
	for i, a := range rel.Assets {
		if strings.HasPrefix(a.Name, "cac-tool_") && strings.HasSuffix(a.Name, "_arm64.deb") {
			asset = &rel.Assets[i]
			break
		}
	}
	if asset == nil {
		return fmt.Errorf("release %s has no cac-tool arm64 .deb", rel.TagName)
	}

	dir := filepath.Join(p.Conf.StateDir, "self-update")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	path := filepath.Join(dir, asset.Name)
	status("Downloading %s", asset.Name)
	if err := p.Store.Download(ctx, asset.URL, path); err != nil {
		return err
	}
	status("Installing %s, the service will restart", asset.Name)
	out, err := exec.CommandContext(ctx, "systemd-run", "--unit", "cac-tool-self-update",
		"--collect", "dpkg", "-i", path).CombinedOutput()
	if err != nil {
		return fmt.Errorf("starting dpkg: %v: %s", err, strings.TrimSpace(string(out)))
	}
	status("Install started, follow it with: journalctl -fu cac-tool-self-update")
	return nil
}

// newerVersion reports whether release tag latest is newer than current.
// A build without a proper version (a local build) is never told to update.
func newerVersion(latest, current string) bool {
	l, ok := parseVersion(latest)
	if !ok {
		return false
	}
	c, ok := parseVersion(current)
	if !ok {
		return false
	}
	for i := range l {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	// A snapshot of the same version (0.6.2~SNAPSHOT-abc) is older than the release.
	return strings.ContainsAny(strings.TrimPrefix(current, "v"), "~-")
}

// parseVersion reads "v1.2.3", ignoring anything after the patch number.
func parseVersion(s string) ([3]int, bool) {
	var out [3]int
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	parts := strings.SplitN(s, ".", 3)
	if len(parts) != 3 {
		return out, false
	}
	for i, part := range parts {
		end := 0
		for end < len(part) && part[end] >= '0' && part[end] <= '9' {
			end++
		}
		n, err := strconv.Atoi(part[:end])
		if err != nil {
			return out, false
		}
		out[i] = n
	}
	return out, true
}
