// Judge API: a tiny Go service that
//   - serves problems from PostgreSQL,
//   - runs untrusted Python / C++ inside throw-away, air-gapped containers,
//   - grades submissions against hidden test cases (AC/WA/TLE/MLE/RE/CE).
//
// It never touches /var/run/docker.sock: it asks the launcher (launcher.go, the
// same program started with -launcher) on an internal-only network.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
)

const (
	maxCodeBytes  = 32 * 1024
	maxStdinBytes = 64 * 1024
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "probe the local health endpoint and exit")
	launcherMode := flag.Bool("launcher", false, "run as the sandbox launcher instead of the API")
	flag.Parse()
	if *healthcheck {
		os.Exit(runHealthcheck())
	}

	if *launcherMode {
		runLauncher()
		return
	}

	cfg := loadConfig()
	db := mustOpenDB(cfg.DatabaseURL)
	docker := newDockerClient(cfg.LauncherURL)
	sandbox := newSandboxRunner(docker, cfg)

	// Remove sandboxes left behind by a previous crash.
	go sandbox.reapOrphans(context.Background())

	app := &App{db: db, sandbox: sandbox, auth: newAuth()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", app.handleHealth)
	mux.HandleFunc("GET /api/auth/check", app.handleAuthCheck)
	mux.HandleFunc("GET /api/me", app.handleMe)
	mux.HandleFunc("POST /api/login", app.handleLogin)
	mux.HandleFunc("POST /api/logout", app.handleLogout)
	mux.HandleFunc("GET /api/problems", app.handleListProblems)
	mux.HandleFunc("GET /api/problems/{id}", app.handleGetProblem)
	mux.HandleFunc("POST /api/run", app.handleRun)
	mux.HandleFunc("POST /api/submit", app.handleSubmit)
	mux.HandleFunc("GET /api/submissions", app.handleListSubmissions)
	mux.HandleFunc("GET /api/stats", app.handleStats)
	mux.HandleFunc("GET /api/system", app.handleSystem)

	srv := &http.Server{
		Addr:              ":8080",
		Handler:           logRequests(app.requireLogin(mux)),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      120 * time.Second,
	}

	go func() {
		log.Printf("judge-api listening on :8080 (max %d concurrent sandboxes)", cfg.MaxConcurrent)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()

	// Graceful shutdown so in-flight sandboxes get cleaned up.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	log.Println("shutting down...")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = srv.Shutdown(ctx)
}

type Config struct {
	DatabaseURL   string
	LauncherURL   string
	PythonImage   string
	CppImage      string
	MaxConcurrent int
}

func loadConfig() Config {
	cfg := sandboxConfig()
	cfg.DatabaseURL = mustEnv("DATABASE_URL")
	cfg.LauncherURL = envOr("LAUNCHER_URL", "http://launcher:2375")
	return cfg
}

// sandboxConfig is the part shared by the API and the launcher.
func sandboxConfig() Config {
	return Config{
		PythonImage:   envOr("SANDBOX_PYTHON_IMAGE", "judge-sandbox-python:latest"),
		CppImage:      envOr("SANDBOX_CPP_IMAGE", "judge-sandbox-cpp:latest"),
		MaxConcurrent: envInt("MAX_CONCURRENT_SANDBOXES", 4),
	}
}

func runHealthcheck() int {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(envOr("HEALTH_URL", "http://127.0.0.1:8080/api/health"))
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

// ---------- small helpers ----------

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		log.Fatalf("missing required env var %s", key)
	}
	return v
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(key)); err == nil && v > 0 {
		return v
	}
	return def
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if r.URL.Path != "/api/health" && r.URL.Path != "/api/auth/check" {
			log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, rec.status, time.Since(start).Round(time.Millisecond))
		}
	})
}
