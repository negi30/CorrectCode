package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type App struct {
	db      *sql.DB
	sandbox *SandboxRunner
	auth    *Auth // nil = login disabled
}

func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := a.db.PingContext(r.Context()); err != nil {
		writeError(w, http.StatusServiceUnavailable, "database unreachable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// GET /api/problems
func (a *App) handleListProblems(w http.ResponseWriter, r *http.Request) {
	rows, err := a.db.QueryContext(r.Context(), `
		SELECT p.id, p.slug, p.title, p.difficulty, p.time_limit_ms, p.memory_limit_mb,
		       (SELECT COUNT(*) FROM test_cases t WHERE t.problem_id = p.id)
		FROM problems p ORDER BY p.id`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	problems := []Problem{}
	for rows.Next() {
		var p Problem
		if err := rows.Scan(&p.ID, &p.Slug, &p.Title, &p.Difficulty, &p.TimeLimitMs, &p.MemoryLimitMB, &p.TotalTests); err == nil {
			problems = append(problems, p)
		}
	}
	writeJSON(w, http.StatusOK, problems)
}

// GET /api/problems/{id}  (only PUBLIC sample cases are returned)
func (a *App) handleGetProblem(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid problem id")
		return
	}
	p, err := getProblem(a.db, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "problem not found")
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	p.Samples, _ = getTestCases(a.db, id, false)
	writeJSON(w, http.StatusOK, p)
}

// ---------- POST /api/run : playground, run code with custom stdin ----------

type RunRequest struct {
	Language string `json:"language"`
	Code     string `json:"code"`
	Stdin    string `json:"stdin"`
}

func (a *App) handleRun(w http.ResponseWriter, r *http.Request) {
	var req RunRequest
	if !decodeBody(w, r, &req) {
		return
	}
	lang, ok := a.validate(w, req.Language, req.Code)
	if !ok {
		return
	}
	if len(req.Stdin) > maxStdinBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "stdin too large (64 KB max)")
		return
	}

	res, err := a.sandbox.Execute(r.Context(), lang, req.Code, "", req.Stdin, defaultRunTL, defaultRunMemM)
	if err != nil {
		sandboxError(w, err)
		return
	}
	_, _ = a.db.Exec(`INSERT INTO runs (language, code, status, runtime_ms) VALUES ($1, $2, $3, $4)`,
		lang.Name, req.Code, res.Status, res.RuntimeMs)
	writeJSON(w, http.StatusOK, res)
}

// ---------- POST /api/submit : grade against all test cases ----------

type SubmitRequest struct {
	ProblemID int    `json:"problem_id"`
	Language  string `json:"language"`
	Code      string `json:"code"`
}

type TestVerdict struct {
	Ordinal   int    `json:"ordinal"`
	Hidden    bool   `json:"hidden"`
	Verdict   string `json:"verdict"` // AC WA TLE MLE RE CE
	RuntimeMs int64  `json:"runtime_ms"`
	// Only filled in for public sample tests, never for hidden ones.
	Input    string `json:"input,omitempty"`
	Expected string `json:"expected,omitempty"`
	Actual   string `json:"actual,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
}

type SubmitResponse struct {
	SubmissionID int           `json:"submission_id"`
	Attempt      int           `json:"attempt"` // 1 = first submission on this problem
	ProblemID    int           `json:"problem_id"`
	Language     string        `json:"language"`
	Verdict      string        `json:"verdict"`
	PassedCount  int           `json:"passed_count"`
	TotalCount   int           `json:"total_count"`
	MaxRuntimeMs int64         `json:"max_runtime_ms"`
	Results      []TestVerdict `json:"results"`
	CompileError string        `json:"compile_error,omitempty"`
	Sandboxes    int           `json:"sandboxes_used"`
	LastSandbox  *SandboxInfo  `json:"last_sandbox,omitempty"`
}

func (a *App) handleSubmit(w http.ResponseWriter, r *http.Request) {
	var req SubmitRequest
	if !decodeBody(w, r, &req) {
		return
	}
	lang, ok := a.validate(w, req.Language, req.Code)
	if !ok {
		return
	}
	problem, err := getProblem(a.db, req.ProblemID)
	if err != nil {
		writeError(w, http.StatusNotFound, "problem not found")
		return
	}
	cases, err := getTestCases(a.db, problem.ID, true)
	if err != nil || len(cases) == 0 {
		writeError(w, http.StatusInternalServerError, "problem has no test cases")
		return
	}

	resp := SubmitResponse{ProblemID: problem.ID, Language: lang.Name, TotalCount: len(cases), Verdict: "AC"}

	// Compiled languages: build once, then run that binary in every test's container.
	var binary string
	var compileFailed *ExecResult
	if lang.Compile != "" {
		bin, res, err := a.sandbox.Compile(r.Context(), lang, req.Code)
		if err != nil {
			sandboxError(w, err)
			return
		}
		resp.Sandboxes++
		binary = bin
		if res.Status != StatusOK {
			compileFailed = &res
		}
	}

	// Like most online judges: run tests in order and stop at the first failure.
	for _, tc := range cases {
		var res ExecResult
		if compileFailed != nil {
			res = *compileFailed // reported on the first test
		} else {
			var err error
			res, err = a.sandbox.Execute(r.Context(), lang, req.Code, binary, tc.Input, problem.TimeLimitMs, problem.MemoryLimitMB)
			if err != nil {
				sandboxError(w, err)
				return
			}
			resp.Sandboxes++
		}
		resp.LastSandbox = res.Sandbox
		v := TestVerdict{Ordinal: tc.Ordinal, Hidden: tc.Hidden, RuntimeMs: res.RuntimeMs}
		switch {
		case res.Status != StatusOK:
			v.Verdict = res.Status
		case normalize(res.Stdout) == normalize(tc.Expected):
			v.Verdict = "AC"
		default:
			v.Verdict = "WA"
		}
		if !tc.Hidden {
			v.Input, v.Expected, v.Actual, v.Stderr = tc.Input, tc.Expected, res.Stdout, res.Stderr
		}
		if res.RuntimeMs > resp.MaxRuntimeMs {
			resp.MaxRuntimeMs = res.RuntimeMs
		}
		resp.Results = append(resp.Results, v)

		if v.Verdict == "CE" {
			resp.CompileError = res.Stderr // compiler output is safe to show
		}
		if v.Verdict != "AC" {
			resp.Verdict = v.Verdict
			break
		}
		resp.PassedCount++
	}

	resultsJSON, _ := json.Marshal(resp.Results)
	if err := a.db.QueryRow(`
		INSERT INTO submissions (problem_id, language, code, verdict, passed_count, total_count, max_runtime_ms, results)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
		problem.ID, lang.Name, req.Code, resp.Verdict, resp.PassedCount, resp.TotalCount, resp.MaxRuntimeMs, resultsJSON,
	).Scan(&resp.SubmissionID); err != nil {
		log.Printf("save submission: %v", err)
	}
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM submissions WHERE problem_id = $1 AND id <= $2`,
		problem.ID, resp.SubmissionID).Scan(&resp.Attempt)
	writeJSON(w, http.StatusOK, resp)
}

// GET /api/submissions?limit=20
func (a *App) handleListSubmissions(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := a.db.QueryContext(r.Context(), `
		SELECT s.id, COALESCE(p.title, '(deleted)'), s.language, s.verdict,
		       s.passed_count, s.total_count, s.max_runtime_ms, s.created_at,
		       ROW_NUMBER() OVER (PARTITION BY s.problem_id ORDER BY s.id) AS attempt
		FROM submissions s LEFT JOIN problems p ON p.id = s.problem_id
		ORDER BY s.id DESC LIMIT $1`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	type row struct {
		ID           int       `json:"id"`
		Problem      string    `json:"problem"`
		Language     string    `json:"language"`
		Verdict      string    `json:"verdict"`
		Passed       int       `json:"passed_count"`
		Total        int       `json:"total_count"`
		MaxRuntimeMs int       `json:"max_runtime_ms"`
		CreatedAt    time.Time `json:"created_at"`
		Attempt      int       `json:"attempt"`
	}
	out := []row{}
	for rows.Next() {
		var s row
		if err := rows.Scan(&s.ID, &s.Problem, &s.Language, &s.Verdict, &s.Passed, &s.Total, &s.MaxRuntimeMs, &s.CreatedAt, &s.Attempt); err == nil {
			out = append(out, s)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// GET /api/stats : verdict counts for the dashboard
func (a *App) handleStats(w http.ResponseWriter, r *http.Request) {
	stats := map[string]any{}
	verdicts := map[string]int{}
	rows, err := a.db.QueryContext(r.Context(), `SELECT verdict, COUNT(*) FROM submissions GROUP BY verdict`)
	if err == nil {
		for rows.Next() {
			var v string
			var c int
			if rows.Scan(&v, &c) == nil {
				verdicts[v] = c
			}
		}
		rows.Close()
	}
	var runs int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&runs)
	stats["verdicts"] = verdicts
	stats["playground_runs"] = runs
	writeJSON(w, http.StatusOK, stats)
}

// ---------- helpers ----------

func decodeBody(w http.ResponseWriter, r *http.Request, dst any) bool {
	body := io.LimitReader(r.Body, maxCodeBytes+maxStdinBytes+4096)
	if err := json.NewDecoder(body).Decode(dst); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON payload")
		return false
	}
	return true
}

func (a *App) validate(w http.ResponseWriter, language, code string) (Language, bool) {
	if language == "" {
		language = "python"
	}
	lang, ok := a.sandbox.language(language)
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported language (use \"python\" or \"cpp\")")
		return Language{}, false
	}
	if strings.TrimSpace(code) == "" {
		writeError(w, http.StatusBadRequest, "code is empty")
		return Language{}, false
	}
	if len(code) > maxCodeBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "code too large (32 KB max)")
		return Language{}, false
	}
	return lang, true
}

func sandboxError(w http.ResponseWriter, err error) {
	log.Printf("sandbox error: %v", err)
	status := http.StatusInternalServerError
	if errors.Is(err, errImageMissing) {
		status = http.StatusServiceUnavailable
	}
	writeError(w, status, "sandbox error: "+err.Error())
}

// normalize ignores trailing spaces on each line and trailing blank lines.
func normalize(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n")
}

// GET /api/system : live numbers for the "Under the Hood" dashboard
func (a *App) handleSystem(w http.ResponseWriter, r *http.Request) {
	out := a.sandbox.Stats()
	verdicts := map[string]int{}
	if rows, err := a.db.QueryContext(r.Context(), `SELECT verdict, COUNT(*) FROM submissions GROUP BY verdict`); err == nil {
		for rows.Next() {
			var v string
			var c int
			if rows.Scan(&v, &c) == nil {
				verdicts[v] = c
			}
		}
		rows.Close()
	}
	var runs, subs, problems int
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM runs`).Scan(&runs)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM submissions`).Scan(&subs)
	_ = a.db.QueryRow(`SELECT COUNT(*) FROM problems`).Scan(&problems)
	out["verdicts"] = verdicts
	out["playground_runs"] = runs
	out["submissions"] = subs
	out["problems"] = problems
	out["version"] = envOr("APP_VERSION", "dev")
	writeJSON(w, http.StatusOK, out)
}
