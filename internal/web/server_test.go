package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/config"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/programmer"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	conf := config.Default()
	conf.StateDir = t.TempDir()
	conf.Releases.CheckOnStart = false
	return NewServer(programmer.New(conf, nil, "test"))
}

func do(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("PUT /api/state", s.handleSaveState)
	mux.HandleFunc("GET /api/eeprom", s.handleReadEEPROM)
	mux.HandleFunc("POST /api/jobs/{name}", s.handleStartJob)
	mux.HandleFunc("GET /api/job", s.handleJob)
	mux.ServeHTTP(w, r)
	return w
}

func TestSaveAndReadBackState(t *testing.T) {
	s := newTestServer(t)
	body := `{"camera":{"mainPCB":"v1.2.3","powerPCB":"v0.1.0","touchPCB":"v0.1.0","micPCB":"v0.2.0","audioOnly":true},
	          "battery":{"pcb":"v0.3.1","id":123},"trap":{"pcb":"v0.1.0","id":7}}`
	if w := do(t, s, http.MethodPut, "/api/state", body); w.Code != http.StatusOK {
		t.Fatalf("save returned %d: %s", w.Code, w.Body)
	}

	w := do(t, s, http.MethodGet, "/api/status", "")
	var status statusResponse
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if got := status.State.Camera.MainPCB.String(); got != "v1.2.3" {
		t.Fatalf("main PCB = %s", got)
	}
	if !status.State.Camera.AudioOnly {
		t.Fatal("audio only was not kept")
	}
	if status.State.Battery.ID != 123 {
		t.Fatalf("battery ID = %d", status.State.Battery.ID)
	}
	if got := status.State.Trap.PCB.String(); got != "v0.1.0" {
		t.Fatalf("trap PCB = %s", got)
	}
}

func TestStateSurvivesARestart(t *testing.T) {
	conf := config.Default()
	conf.StateDir = t.TempDir()
	s := NewServer(programmer.New(conf, nil, "test"))
	do(t, s, http.MethodPut, "/api/state", `{"battery":{"pcb":"v0.3.1","id":42}}`)

	// A new programmer over the same state directory is what a restart looks
	// like.
	reloaded := programmer.New(conf, nil, "test")
	if reloaded.State.Battery.ID != 42 {
		t.Fatalf("battery ID after restart = %d", reloaded.State.Battery.ID)
	}
	if got := reloaded.State.Battery.PCB.String(); got != "v0.3.1" {
		t.Fatalf("battery PCB after restart = %s", got)
	}
}

func TestBadVersionIsRejected(t *testing.T) {
	s := newTestServer(t)
	w := do(t, s, http.MethodPut, "/api/state", `{"battery":{"pcb":"v1.2.999","id":1}}`)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", w.Code, w.Body)
	}
	if !strings.Contains(w.Body.String(), "0 to 255") {
		t.Fatalf("unhelpful error: %s", w.Body)
	}
}

func TestUnknownJobIsNotFound(t *testing.T) {
	s := newTestServer(t)
	if w := do(t, s, http.MethodPost, "/api/jobs/nope", "{}"); w.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", w.Code)
	}
}

func TestOnlyOneJobRunsAtATime(t *testing.T) {
	s := newTestServer(t)
	release := make(chan struct{})
	err := s.runner.Start("blocker", func(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer close(release)

	if w := do(t, s, http.MethodPost, "/api/jobs/battery-flash", "{}"); w.Code != http.StatusConflict {
		t.Fatalf("expected 409 while a job is running, got %d", w.Code)
	}
}

func TestJobReportsFailure(t *testing.T) {
	s := newTestServer(t)
	// There is no I2C bus in the test, so this fails in a predictable way.
	if w := do(t, s, http.MethodPost, "/api/jobs/tc2-eeprom", "{}"); w.Code != http.StatusOK {
		t.Fatalf("start returned %d: %s", w.Code, w.Body)
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		job := s.runner.Snapshot()
		if !job.Running {
			if job.Error == "" {
				t.Fatal("expected the job to fail without an I2C bus")
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("job did not finish")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEEPROMReadWithoutABusExplainsItself(t *testing.T) {
	s := newTestServer(t)
	w := do(t, s, http.MethodGet, "/api/eeprom", "")
	var body map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["error"] == "" {
		t.Fatalf("expected an error, got %v", body)
	}
}

func TestStaticPageIsEmbedded(t *testing.T) {
	for _, name := range []string{"static/index.html", "static/app.js", "static/style.css"} {
		data, err := staticFiles.ReadFile(name)
		if err != nil {
			t.Fatalf("%s not embedded: %v", name, err)
		}
		if len(data) == 0 {
			t.Fatalf("%s is empty", name)
		}
	}
}

func TestPageURL(t *testing.T) {
	if got := pageURL("127.0.0.1:8099"); got != "http://127.0.0.1:8099" {
		t.Fatalf("got %s", got)
	}
	// A port only address gets a host filled in, and :80 is left off.
	if got := pageURL(":80"); strings.Contains(got, ":80") {
		t.Fatalf("port 80 should not be shown: %s", got)
	}
	if got := pageURL(":8080"); !strings.HasSuffix(got, ":8080") {
		t.Fatalf("got %s", got)
	}
}

// A job that finishes straight away has to show as finished on the page,
// even when it ends while the stream is sending the previous snapshot.
func TestEventStreamSeesQuickJobsFinish(t *testing.T) {
	s := newTestServer(t)
	srv := httptest.NewServer(http.HandlerFunc(s.handleEvents))
	defer srv.Close()

	for i := range 200 {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL, nil)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		lines := make(chan Job, 64)
		go func() {
			defer close(lines)
			buf := make([]byte, 0, 4096)
			chunk := make([]byte, 4096)
			for {
				n, err := res.Body.Read(chunk)
				buf = append(buf, chunk[:n]...)
				for {
					end := strings.Index(string(buf), "\n\n")
					if end < 0 {
						break
					}
					msg := string(buf[:end])
					buf = buf[end+2:]
					if data, ok := strings.CutPrefix(msg, "data: "); ok {
						var job Job
						if json.Unmarshal([]byte(data), &job) == nil {
							lines <- job
						}
					}
				}
				if err != nil {
					return
				}
			}
		}()
		<-lines // The snapshot sent on connect.

		if err := s.runner.Start("quick", func(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
			status("written")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		finished := false
		for job := range lines {
			if job.ID == i+1 && !job.Running {
				finished = true
				break
			}
		}
		cancel()
		res.Body.Close()
		if !finished {
			t.Fatalf("job %d: the stream never showed it finish", i+1)
		}
		for s.runner.Snapshot().Running {
			time.Sleep(time.Millisecond)
		}
	}
}
