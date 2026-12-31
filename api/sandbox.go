package main

// The sandbox runner turns "some untrusted code + some stdin" into an
// ephemeral container that is:
//   - air-gapped           (NetworkMode none)
//   - read-only            (ReadonlyRootfs, only small tmpfs scratch dirs)
//   - non-root, no caps    (User 1000, CapDrop ALL, no-new-privileges)
//   - resource-capped      (memory cgroup, 1 CPU, 64 PIDs, 64 open files)
//   - time-boxed           (GNU timeout inside + a hard deadline outside)
//   - destroyed afterwards (always force-removed)
//
// User data NEVER gets pasted into a shell command. Code and stdin are passed
// as environment variables and written to files by a fixed script.

import (
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	sandboxLabel   = "judge.sandbox=true"
	runtimeMarker  = "__JUDGE_RUNTIME_MS="
	compileFailRC  = 42
	outputLimit    = 64 * 1024
	startupSlack   = 4 * time.Second // container boot + log fetch
	defaultRunTL   = 2000            // ms, for the "Run" playground
	defaultRunMemM = 128             // MB
)

// Status of one execution (before comparing output).
const (
	StatusOK  = "OK"
	StatusCE  = "CE"  // compilation error
	StatusTLE = "TLE" // time limit exceeded
	StatusMLE = "MLE" // memory limit exceeded
	StatusRE  = "RE"  // runtime error (non-zero exit, crash)
)

type Language struct {
	Name          string
	Label         string
	Image         string
	Ext           string
	Compile       string // empty for interpreted languages
	Run           string
	CompileBudget time.Duration
	MinCgroupMB   int  // compilers need more RAM than the program itself
	UseUlimitV    bool // enforce the problem's memory limit with ulimit -v (native code)
}

type ExecResult struct {
	Status    string       `json:"status"`
	ExitCode  int          `json:"exit_code"`
	RuntimeMs int64        `json:"runtime_ms"`
	Stdout    string       `json:"stdout"`
	Stderr    string       `json:"stderr"`
	Sandbox   *SandboxInfo `json:"sandbox,omitempty"`
}

// SandboxInfo is a "receipt" proving what kind of container ran the code.
type SandboxInfo struct {
	ContainerID string   `json:"container_id"`
	Image       string   `json:"image"`
	User        string   `json:"user"`
	Network     string   `json:"network"`
	ReadOnly    bool     `json:"read_only_rootfs"`
	MemoryMB    int      `json:"memory_mb"`
	CPUs        float64  `json:"cpus"`
	PidsLimit   int      `json:"pids_limit"`
	Tmpfs       []string `json:"tmpfs"`
	CapDrop     string   `json:"cap_drop"`
	LifetimeMs  int64    `json:"lifetime_ms"` // create -> removed
	Removed     bool     `json:"removed"`
}

type SandboxRunner struct {
	docker    *dockerClient
	languages map[string]Language
	slots     chan struct{}
	maxSlots  int
	started   time.Time

	// live counters for the "Under the Hood" dashboard
	active      atomic.Int64
	total       atomic.Int64
	lifetimeSum atomic.Int64
	oomKills    atomic.Int64
	timeouts    atomic.Int64
}

func newSandboxRunner(d *dockerClient, cfg Config) *SandboxRunner {
	return &SandboxRunner{
		docker:    d,
		slots:     make(chan struct{}, cfg.MaxConcurrent),
		maxSlots:  cfg.MaxConcurrent,
		started:   time.Now(),
		languages: languageTable(cfg),
	}
}

// languageTable is used by both the API and the launcher.
func languageTable(cfg Config) map[string]Language {
	return map[string]Language{
		"python": {
			Name: "python", Label: "Python 3.12", Image: cfg.PythonImage, Ext: "py",
			Run: "python3 -I -B /tmp/main.py",
		},
		"cpp": {
			Name: "cpp", Label: "C++20 (g++ -O2)", Image: cfg.CppImage, Ext: "cpp",
			// -ftemplate-depth / -fmax-errors defuse "compiler bombs".
			Compile:       "g++ -O2 -std=c++20 -pipe -fmax-errors=5 -ftemplate-depth=128 -o /box/app /tmp/main.cpp",
			Run:           "/box/app",
			CompileBudget: 10 * time.Second,
			MinCgroupMB:   320,
			UseUlimitV:    true,
		},
	}
}

func (s *SandboxRunner) language(name string) (Language, bool) {
	l, ok := s.languages[name]
	return l, ok
}

// What a sandbox is asked to do.
const (
	modeSource  = "source"  // write the code, compile it if needed, run it
	modeCompile = "compile" // compile only, print the binary (gzip + base64)
	modeBinary  = "binary"  // run a binary made by an earlier modeCompile sandbox
)

const (
	tooBigRC       = 43         // the binary does not fit in maxBinaryBytes
	maxBinaryBytes = 800 * 1024 // gzip + base64; must stay well below Linux's 2 MB limit for all env vars
	binaryChunk    = 100 * 1024 // Linux allows at most 128 KB per env var
)

// SandboxRequest is everything that can vary between two sandboxes.
// All other container settings are fixed in buildSpec.
type SandboxRequest struct {
	Language    string `json:"language"`
	Mode        string `json:"mode"`
	Code        string `json:"code,omitempty"`
	Binary      string `json:"binary,omitempty"`
	Stdin       string `json:"stdin,omitempty"`
	TimeLimitMs int    `json:"time_limit_ms"`
	MemLimitMB  int    `json:"mem_limit_mb"`
}

// buildScript returns the fixed shell script executed in the sandbox.
// Only trusted values (from our own Language table and integers) are
// formatted into it; user code, binary and stdin come from env vars.
func buildScript(l Language, req SandboxRequest) string {
	var b strings.Builder
	if req.Mode == modeBinary {
		vars := ""
		for i := range chunks(req.Binary, binaryChunk) {
			vars += fmt.Sprintf(" \"$BIN_%d\"", i)
		}
		b.WriteString("printf '%s'" + vars + " | base64 -d | gzip -d > /box/app && chmod 700 /box/app\n")
		b.WriteString("unset" + strings.NewReplacer("\"", "", "$", "").Replace(vars) + "\n")
	} else {
		b.WriteString("printf '%s' \"$USER_CODE\" > /tmp/main." + l.Ext + "\n")
	}
	b.WriteString("printf '%s' \"$STDIN_DATA\" > /tmp/input.txt\n")
	b.WriteString("unset USER_CODE STDIN_DATA\n")
	b.WriteString("ulimit -f 16384\n") // max file size written by the program
	if l.Compile != "" && req.Mode != modeBinary {
		fmt.Fprintf(&b, "if ! %s; then exit %d; fi\n", l.Compile, compileFailRC)
	}
	if req.Mode == modeCompile {
		b.WriteString("gzip -c /box/app | base64 -w0 > /tmp/app.b64\n")
		fmt.Fprintf(&b, "if [ \"$(stat -c %%s /tmp/app.b64)\" -gt %d ]; then exit %d; fi\n", maxBinaryBytes, tooBigRC)
		b.WriteString("cat /tmp/app.b64\n")
		b.WriteString("echo \"" + runtimeMarker + "0\" >&2\n")
		return b.String()
	}
	b.WriteString("start=$(date +%s%N)\n")
	run := fmt.Sprintf("timeout --foreground -k 0.3 %.3f %s < /tmp/input.txt", float64(req.TimeLimitMs)/1000, l.Run)
	if l.UseUlimitV {
		run = fmt.Sprintf("( ulimit -v %d; %s )", req.MemLimitMB*1024, run)
	}
	b.WriteString(run + "\n")
	b.WriteString("rc=$?\n")
	b.WriteString("end=$(date +%s%N)\n")
	b.WriteString("echo \"" + runtimeMarker + "$(( (end - start) / 1000000 ))\" >&2\n")
	b.WriteString("exit $rc\n")
	return b.String()
}

func chunks(s string, n int) []string {
	var out []string
	for len(s) > n {
		out = append(out, s[:n])
		s = s[n:]
	}
	return append(out, s)
}

// sandboxMemoryMB is the container's hard memory limit.
func sandboxMemoryMB(l Language, req SandboxRequest) int {
	mb := req.MemLimitMB
	if req.Mode == modeBinary {
		mb += 32 // no compiler here: just room for the shell and the binary in /box
	} else if mb < l.MinCgroupMB {
		mb = l.MinCgroupMB
	}
	if mb < 48 {
		mb = 48 // interpreter boot headroom
	}
	return mb
}

func sandboxTmpfs(l Language) map[string]string {
	tmpfs := map[string]string{
		"/tmp": "rw,noexec,nosuid,nodev,size=64m,uid=1000,gid=1000,mode=0700",
	}
	if l.Compile != "" {
		// Compiled binaries need an exec-able dir; keep it tiny and separate.
		tmpfs["/box"] = "rw,exec,nosuid,nodev,size=32m,uid=1000,gid=1000,mode=0700"
	}
	return tmpfs
}

// buildSpec is the complete container definition. Only the launcher uses it.
func buildSpec(l Language, req SandboxRequest) map[string]any {
	memBytes := int64(sandboxMemoryMB(l, req)) * 1024 * 1024
	env := []string{"STDIN_DATA=" + req.Stdin, "LANG=C.UTF-8"}
	if req.Mode == modeBinary {
		for i, c := range chunks(req.Binary, binaryChunk) {
			env = append(env, fmt.Sprintf("BIN_%d=%s", i, c))
		}
	} else {
		env = append(env, "USER_CODE="+req.Code)
	}
	logSize := "1m"
	if req.Mode == modeCompile {
		logSize = "4m" // the binary is read back from the log, so it must not be rotated away
	}
	return map[string]any{
		"Image":           l.Image,
		"User":            "1000:1000",
		"WorkingDir":      "/tmp",
		"Cmd":             []string{"sh", "-c", buildScript(l, req)},
		"Env":             env,
		"Labels":          map[string]string{"judge.sandbox": "true", "judge.language": l.Name},
		"Tty":             false,
		"AttachStdout":    false,
		"AttachStderr":    false,
		"NetworkDisabled": true,
		"HostConfig": map[string]any{
			"NetworkMode":    "none",
			"ReadonlyRootfs": true,
			"Tmpfs":          sandboxTmpfs(l),
			"Memory":         memBytes,
			"MemorySwap":     memBytes, // == Memory -> no swap, OOM kills immediately
			"NanoCpus":       1_000_000_000,
			"PidsLimit":      64, // fork bombs stop here
			"CapDrop":        []string{"ALL"},
			"SecurityOpt":    []string{"no-new-privileges:true"},
			"Ulimits":        []map[string]any{{"Name": "nofile", "Soft": 64, "Hard": 64}},
			"LogConfig":      map[string]any{"Type": "json-file", "Config": map[string]string{"max-size": logSize}},
		},
	}
}

// Execute runs code once with the given stdin and limits. If binary is set
// (see Compile), it runs that instead of compiling the code again.
func (s *SandboxRunner) Execute(ctx context.Context, l Language, code, binary, stdin string, timeLimitMs, memLimitMB int) (ExecResult, error) {
	req := SandboxRequest{Language: l.Name, Mode: modeSource, Code: code, Stdin: stdin, TimeLimitMs: timeLimitMs, MemLimitMB: memLimitMB}
	if binary != "" {
		req.Mode, req.Code, req.Binary = modeBinary, "", binary
	}
	return s.run(ctx, l, req)
}

// Compile builds the code once, so the tests of one submission can share the
// binary while each test still gets its own fresh container. If it returns no
// binary and Status OK, the caller should compile per test instead.
func (s *SandboxRunner) Compile(ctx context.Context, l Language, code string) (string, ExecResult, error) {
	res, err := s.run(ctx, l, SandboxRequest{Language: l.Name, Mode: modeCompile, Code: code, TimeLimitMs: defaultRunTL, MemLimitMB: defaultRunMemM})
	if err != nil {
		return "", res, err
	}
	if res.ExitCode == tooBigRC {
		res.Status = StatusOK
		return "", res, nil
	}
	binary := res.Stdout
	res.Stdout = ""
	if res.Status != StatusOK || !validBinary(binary) {
		return "", res, nil
	}
	return binary, res, nil
}

// validBinary checks that the binary arrived complete (gzip has a checksum).
func validBinary(b64 string) bool {
	if b64 == "" || len(b64) > maxBinaryBytes {
		return false
	}
	z, err := gzip.NewReader(base64.NewDecoder(base64.StdEncoding, strings.NewReader(b64)))
	if err != nil {
		return false
	}
	_, err = io.Copy(io.Discard, io.LimitReader(z, 32<<20))
	return err == nil
}

// run starts one sandbox, waits for it, reads the result and destroys it.
func (s *SandboxRunner) run(ctx context.Context, l Language, req SandboxRequest) (ExecResult, error) {
	timeLimitMs := req.TimeLimitMs
	// Bound how many sandboxes run at once so one user can't exhaust the host.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-ctx.Done():
		return ExecResult{}, ctx.Err()
	}

	born := time.Now()
	id, err := s.docker.create(ctx, req)
	if err != nil {
		return ExecResult{}, err
	}
	s.active.Add(1)
	s.total.Add(1)
	info := &SandboxInfo{
		ContainerID: id[:12], Image: l.Image, User: "1000:1000", Network: "none", ReadOnly: true,
		MemoryMB: sandboxMemoryMB(l, req), CPUs: 1, PidsLimit: 64, CapDrop: "ALL",
	}
	for mount := range sandboxTmpfs(l) {
		info.Tmpfs = append(info.Tmpfs, mount)
	}
	removed := false
	defer func() {
		if !removed {
			s.docker.remove(id)
		}
		s.active.Add(-1)
	}()

	if err := s.docker.start(ctx, id); err != nil {
		return ExecResult{}, err
	}

	hardDeadline := time.Duration(timeLimitMs)*time.Millisecond + startupSlack
	if req.Mode != modeBinary {
		hardDeadline += l.CompileBudget
	}
	waitCtx, cancel := context.WithTimeout(ctx, hardDeadline)
	defer cancel()

	res := ExecResult{ExitCode: -1}
	exitCode, waitErr := s.docker.wait(waitCtx, id)
	hardTimeout := false
	if waitErr != nil {
		if errors.Is(waitCtx.Err(), context.DeadlineExceeded) {
			hardTimeout = true
		} else {
			return ExecResult{}, waitErr
		}
	} else {
		res.ExitCode = exitCode
	}

	// Use a fresh context: the request context may be near its end.
	logCtx, logCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer logCancel()
	limit := int64(outputLimit)
	if req.Mode == modeCompile {
		limit = maxBinaryBytes + 1024
	}
	stdout, stderr, _ := s.docker.logs(logCtx, id, limit)
	oom := s.docker.oomKilled(logCtx, id)

	runtimeMs, cleanStderr, sawMarker := extractRuntime(stderr)
	res.Stdout = stdout
	res.Stderr = cleanStderr
	res.RuntimeMs = runtimeMs
	res.Status = classify(l, res.ExitCode, sawMarker, hardTimeout, oom, runtimeMs, timeLimitMs, cleanStderr)

	// Destroy the sandbox now (not in the defer) so the receipt can prove it.
	s.docker.remove(id)
	removed = true
	info.Removed = true
	info.LifetimeMs = time.Since(born).Milliseconds()
	s.lifetimeSum.Add(info.LifetimeMs)
	switch res.Status {
	case StatusMLE:
		s.oomKills.Add(1)
	case StatusTLE:
		s.timeouts.Add(1)
	}
	res.Sandbox = info
	if res.Status == StatusTLE && res.RuntimeMs < int64(timeLimitMs) {
		res.RuntimeMs = int64(timeLimitMs)
	}
	return res, nil
}

func classify(l Language, exit int, sawMarker, hardTimeout, oom bool, runtimeMs int64, tlMs int, stderr string) string {
	switch {
	case hardTimeout:
		return StatusTLE
	case !sawMarker && l.Compile != "" && exit == compileFailRC:
		return StatusCE
	case oom:
		return StatusMLE
	case !sawMarker:
		// The wrapper script itself died (e.g. killed by the cgroup).
		return StatusRE
	case exit == 124: // GNU timeout's "timed out" status
		return StatusTLE
	case exit == 137 && runtimeMs >= int64(tlMs):
		return StatusTLE
	case exit == 137,
		strings.Contains(stderr, "MemoryError"),
		strings.Contains(stderr, "std::bad_alloc"):
		return StatusMLE
	case exit != 0:
		return StatusRE
	}
	return StatusOK
}

// extractRuntime pulls our "__JUDGE_RUNTIME_MS=<n>" line (always the last one
// written) out of stderr.
func extractRuntime(stderr string) (int64, string, bool) {
	idx := strings.LastIndex(stderr, runtimeMarker)
	if idx < 0 {
		return 0, stderr, false
	}
	rest := stderr[idx+len(runtimeMarker):]
	line := strings.TrimSpace(strings.SplitN(rest, "\n", 2)[0])
	ms, err := strconv.ParseInt(line, 10, 64)
	if err != nil {
		return 0, stderr, false
	}
	return ms, strings.TrimRight(stderr[:idx], "\n"), true
}

// reapOrphans removes sandbox containers left over from a crash/restart.
func (s *SandboxRunner) reapOrphans(ctx context.Context) {
	for attempt := 0; attempt < 10; attempt++ {
		ids, err := s.docker.list(ctx)
		if err == nil {
			for _, id := range ids {
				s.docker.remove(id)
			}
			if len(ids) > 0 {
				log.Printf("reaper: removed %d orphaned sandbox container(s)", len(ids))
			}
			return
		}
		time.Sleep(2 * time.Second) // the launcher may still be starting
	}
}

// Stats is a snapshot for GET /api/system.
func (s *SandboxRunner) Stats() map[string]any {
	total := s.total.Load()
	avg := int64(0)
	if total > 0 {
		avg = s.lifetimeSum.Load() / total
	}
	langs := []map[string]any{}
	for _, name := range []string{"python", "cpp"} {
		l := s.languages[name]
		langs = append(langs, map[string]any{
			"name": l.Name, "label": l.Label, "image": l.Image,
			"compiled": l.Compile != "", "min_memory_mb": l.MinCgroupMB,
		})
	}
	return map[string]any{
		"active_sandboxes": s.active.Load(),
		"max_concurrent":   s.maxSlots,
		"total_sandboxes":  total,
		"avg_lifetime_ms":  avg,
		"memory_kills":     s.oomKills.Load(),
		"timeouts":         s.timeouts.Load(),
		"uptime_seconds":   int64(time.Since(s.started).Seconds()),
		"languages":        langs,
	}
}
