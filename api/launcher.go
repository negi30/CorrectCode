package main

// The launcher is the only container that can reach the Docker socket.
//
// The API cannot send Docker commands. It can only say "run this Python/C++
// code with these limits" (SandboxRequest); the launcher writes the whole
// container definition itself (buildSpec). So even a hacked API cannot ask for
// a privileged container, mount the server's disk, or touch other containers.
//
//   POST   /sandboxes              create a sandbox from a SandboxRequest
//   GET    /sandboxes              ids of all sandboxes
//   POST   /sandboxes/{id}/start
//   POST   /sandboxes/{id}/wait
//   GET    /sandboxes/{id}/json
//   GET    /sandboxes/{id}/logs
//   DELETE /sandboxes/{id}

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

// Hidden tests can be larger than what visitors may type (maxStdinBytes), but one
// environment variable can hold at most 128 KB.
const maxTestStdinBytes = 120 * 1024

type launcher struct {
	docker    *http.Client
	languages map[string]Language
	maxLive   int

	mu   sync.Mutex
	live map[string]bool // sandboxes the API may use; anything else is "not found"
	busy int             // creates in progress, so the limit can't be raced past
}

func newLauncher(cfg Config, socket string) *launcher {
	return &launcher{
		docker: &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
		}},
		languages: languageTable(cfg),
		maxLive:   cfg.MaxConcurrent + 2, // a little room for ones being removed
		live:      map[string]bool{},
	}
}

func (l *launcher) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { l.forward(w, r, "GET", "/_ping") })
	mux.HandleFunc("POST /sandboxes", l.create)
	mux.HandleFunc("GET /sandboxes", l.list)
	mux.HandleFunc("POST /sandboxes/{id}/start", l.on("POST", "/start"))
	mux.HandleFunc("POST /sandboxes/{id}/wait", l.on("POST", "/wait"))
	mux.HandleFunc("GET /sandboxes/{id}/json", l.on("GET", "/json"))
	mux.HandleFunc("GET /sandboxes/{id}/logs", l.on("GET", "/logs?stdout=1&stderr=1"))
	mux.HandleFunc("DELETE /sandboxes/{id}", l.on("DELETE", "?force=true&v=true"))
	return mux
}

// check rejects anything outside the limits the judge itself uses.
func (l *launcher) check(req SandboxRequest) error {
	lang, ok := l.languages[req.Language]
	switch {
	case !ok:
		return fmt.Errorf("unknown language")
	case req.Mode != modeSource && (lang.Compile == "" || (req.Mode != modeCompile && req.Mode != modeBinary)):
		return fmt.Errorf("unknown mode")
	case req.TimeLimitMs < 1 || req.TimeLimitMs > 10_000:
		return fmt.Errorf("time limit out of range")
	case req.MemLimitMB < 16 || req.MemLimitMB > 256:
		return fmt.Errorf("memory limit out of range")
	case len(req.Code) > maxCodeBytes || len(req.Stdin) > maxTestStdinBytes || len(req.Binary) > maxBinaryBytes:
		return fmt.Errorf("input too large")
	}
	return nil
}

func (l *launcher) create(w http.ResponseWriter, r *http.Request) {
	var req SandboxRequest
	// JSON escaping can make the text several times longer than its real size
	dec := json.NewDecoder(io.LimitReader(r.Body, 2<<20))
	dec.DisallowUnknownFields() // e.g. "HostConfig" or "Privileged"
	if err := dec.Decode(&req); err != nil {
		refuse(w, http.StatusBadRequest, "invalid sandbox request")
		return
	}
	if err := l.check(req); err != nil {
		refuse(w, http.StatusBadRequest, err.Error())
		return
	}

	if !l.reserve() {
		_, _ = l.refresh(r.Context()) // maybe some are already gone
		if !l.reserve() {
			refuse(w, http.StatusTooManyRequests, "too many sandboxes")
			return
		}
	}
	id := ""
	defer func() {
		l.mu.Lock()
		l.busy--
		if id != "" {
			l.live[id] = true
		}
		l.mu.Unlock()
	}()

	body, _ := json.Marshal(buildSpec(l.languages[req.Language], req))
	resp, err := l.call(r.Context(), "POST", "/containers/create", body)
	if err != nil {
		refuse(w, http.StatusBadGateway, "docker is unreachable")
		return
	}
	defer resp.Body.Close()
	reply, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == http.StatusCreated {
		var out containerID
		_ = json.Unmarshal(reply, &out)
		id = out.Id
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = w.Write(reply)
}

// on returns a handler that forwards one fixed Docker call for a known sandbox.
func (l *launcher) on(method, suffix string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		l.mu.Lock()
		known := l.live[id]
		l.mu.Unlock()
		if !known {
			refuse(w, http.StatusNotFound, "no such sandbox")
			return
		}
		status := l.forward(w, r, method, "/containers/"+id+suffix)
		if method == "DELETE" && (status == http.StatusNoContent || status == http.StatusNotFound) {
			l.mu.Lock()
			delete(l.live, id)
			l.mu.Unlock()
		}
	}
}

func (l *launcher) list(w http.ResponseWriter, r *http.Request) {
	found, err := l.refresh(r.Context())
	if err != nil {
		refuse(w, http.StatusBadGateway, "docker is unreachable")
		return
	}
	writeJSON(w, http.StatusOK, found)
}

type containerID struct {
	Id string `json:"Id"`
}

// refresh compares our list with Docker's: it learns about sandboxes made
// before a restart and forgets ones that no longer exist.
func (l *launcher) refresh(ctx context.Context) ([]containerID, error) {
	l.mu.Lock()
	before := make([]string, 0, len(l.live))
	for id := range l.live {
		before = append(before, id)
	}
	l.mu.Unlock()

	filters := url.QueryEscape(`{"label":["` + sandboxLabel + `"]}`)
	resp, err := l.call(ctx, "GET", "/containers/json?all=1&filters="+filters, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	found := []containerID{}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("docker answered %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&found); err != nil {
		return nil, err
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	for _, id := range before {
		delete(l.live, id)
	}
	for _, c := range found {
		l.live[c.Id] = true
	}
	return found, nil
}

// reserve takes a place for one more sandbox, or reports that all are in use.
func (l *launcher) reserve() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.live)+l.busy >= l.maxLive {
		return false
	}
	l.busy++
	return true
}

func (l *launcher) call(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return l.docker.Do(req)
}

func (l *launcher) forward(w http.ResponseWriter, r *http.Request, method, path string) int {
	resp, err := l.call(r.Context(), method, path, nil)
	if err != nil {
		refuse(w, http.StatusBadGateway, "docker is unreachable")
		return http.StatusBadGateway
	}
	defer resp.Body.Close()
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return resp.StatusCode
}

// refuse answers in Docker's own error format ({"message": ...}).
func refuse(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"message": msg})
}

func runLauncher() {
	l := newLauncher(sandboxConfig(), envOr("DOCKER_SOCKET", "/var/run/docker.sock"))
	srv := &http.Server{Addr: ":2375", Handler: l.routes(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
		<-stop
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	}()
	log.Printf("launcher listening on :2375 (max %d live sandboxes)", l.maxLive)
	if err := srv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
