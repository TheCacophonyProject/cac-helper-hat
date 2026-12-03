// Package web serves the page the programmer is driven from. It is meant for
// a production bench on a trusted network, so there is no login.
package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
	"github.com/TheCacophonyProject/cac-helper-hat/internal/programmer"
)

//go:embed static
var staticFiles embed.FS

type Server struct {
	p      *programmer.Programmer
	runner *Runner
}

func NewServer(p *programmer.Programmer) *Server {
	return &Server{p: p, runner: NewRunner()}
}

// ListenAndServe blocks until the context is cancelled or the server fails.
func (s *Server) ListenAndServe(ctx context.Context, address string) error {
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		return err
	}

	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.FS(static)))
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("PUT /api/state", s.handleSaveState)
	mux.HandleFunc("GET /api/eeprom", s.handleReadEEPROM)
	mux.HandleFunc("POST /api/jobs/{name}", s.handleStartJob)
	mux.HandleFunc("POST /api/jobs/cancel", s.handleCancelJob)
	mux.HandleFunc("GET /api/job", s.handleJob)
	mux.HandleFunc("GET /api/events", s.handleEvents)
	mux.HandleFunc("POST /api/power/{action}", s.handlePower)
	mux.HandleFunc("GET /api/serial", s.handleSerial)
	mux.HandleFunc("POST /api/rp2040/firmware", s.handleUploadRP2040)
	mux.HandleFunc("GET /api/rp2040/logs", s.handleRP2040Logs)

	srv := &http.Server{
		Addr:              address,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	log.Printf("Programmer web interface on %s", pageURL(address))
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return fmt.Errorf("%w\nSet web.address in the config to use a different port", err)
	}
	return nil
}

// pageURL is the address to type into a browser. A config address of ":80"
// only says the port, so fill in the Pi's own IP to save someone looking it up.
func pageURL(address string) string {
	if !strings.HasPrefix(address, ":") {
		return "http://" + address
	}
	host := programmer.IPAddress()
	if host == "" {
		host = "localhost"
	}
	if address == ":80" {
		return "http://" + host
	}
	return "http://" + host + address
}

type statusResponse struct {
	Version       string            `json:"version"`
	IP            string            `json:"ip"`
	EEPROMPresent bool              `json:"eepromPresent"`
	Firmware      map[string]string `json:"firmware"`
	State         *programmer.State `json:"state"`
	Job           Job               `json:"job"`
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{
		Version:       s.p.Version,
		IP:            programmer.IPAddress(),
		EEPROMPresent: s.p.EEPROMPresent(),
		Firmware:      s.p.FirmwareVersions(),
		State:         s.p.State,
		Job:           s.runner.Snapshot(),
	})
}

func (s *Server) handleSaveState(w http.ResponseWriter, r *http.Request) {
	if err := s.readState(r); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.p.Save()
	writeJSON(w, http.StatusOK, s.p.State)
}

// readState applies a state document from the browser. An empty body is fine,
// it just means nothing was edited.
func (s *Server) readState(r *http.Request) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	var incoming programmer.State
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<16))
	if err := dec.Decode(&incoming); err != nil {
		return err
	}
	s.p.State.Camera = incoming.Camera
	if incoming.Battery != nil {
		*s.p.State.Battery = *incoming.Battery
	}
	if incoming.Trap != nil {
		*s.p.State.Trap = *incoming.Trap
	}
	return nil
}

func (s *Server) handleReadEEPROM(w http.ResponseWriter, r *http.Request) {
	device := prog.Device(r.URL.Query().Get("device"))
	switch device {
	case "", prog.Camera, prog.Battery, prog.Trap:
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown device %q", device))
		return
	}
	report, err := s.p.ReadEEPROM(device)
	body := map[string]string{"summary": report}
	if err != nil {
		body["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, body)
}

// JobFunc is one of the jobs the page, or the HAT button, can run.
type JobFunc func(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error

type jobDef struct {
	title string
	fn    JobFunc
}

// jobs are the jobs by name. The names match the cac-tool subcommands, and
// are what hat.buttonAction in the config refers to.
func (s *Server) jobs() map[string]jobDef {
	device := func(kind string) JobFunc {
		return func(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error {
			return s.p.ProgramDeviceEEPROM(ctx, kind, status, progress)
		}
	}
	return map[string]jobDef{
		"tc2-eeprom":     {"Camera EEPROM", s.p.ProgramCameraEEPROM},
		"battery-eeprom": {"Battery EEPROM", device("battery")},
		"battery-flash":  {"Battery ATtiny1616", s.p.ProgramAttiny},
		"battery-check":  {"Check ATtiny1616", s.p.CheckAttiny},
		"trap-eeprom":    {"Trap EEPROM", device("trap")},
		"rp2040-flash":   {"RP2040 flash", s.p.FlashRP2040},
		"cable-test":     {"Cable test", s.p.CableTest},
		"update":         {"Firmware update", s.p.UpdateAll},
	}
}

// JobNames lists the jobs that can be started, for checking the config.
func (s *Server) JobNames() []string {
	names := []string{}
	for name := range s.jobs() {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// JobTitle is what a job is called on the page, the HAT's display and LEDs.
func (s *Server) JobTitle(name string) string {
	return s.jobs()[name].title
}

// StartJob runs a job by name in the background, using the saved values.
func (s *Server) StartJob(name string) error {
	job, ok := s.jobs()[name]
	if !ok {
		return fmt.Errorf("unknown job %q", name)
	}
	return s.runner.Start(job.title, job.fn)
}

// Runner is the job runner, for things like the status LEDs to watch.
func (s *Server) Runner() *Runner { return s.runner }

// handleStartJob kicks off one of the programming jobs. The body carries the
// values from the form so what is on screen is what gets programmed.
func (s *Server) handleStartJob(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, ok := s.jobs()[name]; !ok {
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown job %q", name))
		return
	}
	if err := s.readState(r); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.p.Save()

	if err := s.StartJob(name); err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, s.runner.Snapshot())
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	s.runner.Cancel()
	writeJSON(w, http.StatusOK, s.runner.Snapshot())
}

func (s *Server) handleJob(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.runner.Snapshot())
}

// handleEvents streams the running job to the browser so the log and the
// progress bar update as the job goes.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("streaming not supported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	send := func() bool {
		data, err := json.Marshal(s.runner.Snapshot())
		if err != nil {
			return false
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	// Wait on the next change before taking each snapshot, never after:
	// a quick job (an EEPROM write) can finish while a snapshot is being
	// sent, and that change would otherwise be missed, leaving the page
	// showing it running.
	changed := s.runner.Changed()
	if !send() {
		return
	}

	for {
		select {
		case <-r.Context().Done():
			return
		case <-changed:
			changed = s.runner.Changed()
			if !send() {
				return
			}
		case <-time.After(20 * time.Second):
			// Keep the connection alive through any proxies.
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

// handleSerial streams the target's serial output while the page has it open.
// The pin is only read while at least one page is watching.
func (s *Server) handleSerial(w http.ResponseWriter, r *http.Request) {
	msgs, stop := s.p.Serial.Subscribe()
	defer stop()
	stream(w, r, msgs)
}

// maxELF is well over anything that fits in the RP2040's 2MB of flash, with
// debug info.
const maxELF = 32 << 20

// handleUploadRP2040 keeps an ELF sent from the page for flashing. The body is
// the file, and ?name= what it was called.
func (s *Server) handleUploadRP2040(w http.ResponseWriter, r *http.Request) {
	if s.runner.Snapshot().Running {
		writeError(w, http.StatusConflict, ErrBusy)
		return
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxELF))
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("reading the upload: %w", err))
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" {
		name = "firmware.elf"
	}
	if err := s.p.SaveRP2040Firmware(name, data); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"firmware": s.p.RP2040FirmwareName()})
}

// handleRP2040Logs streams the RP2040's logs while the page has them open.
func (s *Server) handleRP2040Logs(w http.ResponseWriter, r *http.Request) {
	msgs, stop := s.p.RP2040Logs.Subscribe()
	defer stop()
	stream(w, r, msgs)
}

// stream sends each message as a server sent event until the page goes away.
func stream[T any](w http.ResponseWriter, r *http.Request, msgs <-chan T) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("streaming not supported"))
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg := <-msgs:
			data, err := json.Marshal(msg)
			if err != nil {
				return
			}
			if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
				return
			}
			flusher.Flush()
		case <-time.After(20 * time.Second):
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (s *Server) handlePower(w http.ResponseWriter, r *http.Request) {
	var err error
	switch r.PathValue("action") {
	case "reboot":
		err = programmer.Reboot()
	case "shutdown":
		err = programmer.Shutdown()
	default:
		writeError(w, http.StatusNotFound, fmt.Errorf("unknown action"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, status int, body interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(body); err != nil {
		log.Printf("writing response: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
