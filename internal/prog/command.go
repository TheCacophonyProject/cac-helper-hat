package prog

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"os/exec"
	"strings"
	"sync"
)

// StatusFunc is how the long running jobs report what they are up to. It is
// wired to the progress screen, and to the log when running headless.
type StatusFunc func(format string, args ...interface{})

// LogStatus is a StatusFunc that just logs, for use without a UI.
func LogStatus(format string, args ...interface{}) {
	log.Printf(format, args...)
}

// runCommand runs a command, feeding each output line to status and keeping
// the tail of the output so a failure can say what went wrong on screen.
func runCommand(ctx context.Context, status StatusFunc, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}

	if err := cmd.Start(); err != nil {
		if strings.Contains(err.Error(), "executable file not found") {
			return fmt.Errorf("%s is not installed", name)
		}
		return err
	}

	var (
		mu   sync.Mutex
		tail []string
		wg   sync.WaitGroup
	)
	scan := func(r io.Reader) {
		defer wg.Done()
		s := bufio.NewScanner(r)
		for s.Scan() {
			line := strings.TrimSpace(s.Text())
			if line == "" {
				continue
			}
			mu.Lock()
			tail = append(tail, line)
			if len(tail) > 5 {
				tail = tail[1:]
			}
			mu.Unlock()
			if status != nil {
				status("%s", line)
			}
		}
	}
	wg.Add(2)
	go scan(stdout)
	go scan(stderr)
	wg.Wait()

	if err := cmd.Wait(); err != nil {
		mu.Lock()
		last := strings.Join(tail, " ")
		mu.Unlock()
		if last != "" {
			return fmt.Errorf("%s failed: %s", name, last)
		}
		return fmt.Errorf("%s failed: %w", name, err)
	}
	return nil
}
