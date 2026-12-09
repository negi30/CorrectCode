package main

import (
	"database/sql"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	_ "github.com/lib/pq"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS problems (
    id              SERIAL PRIMARY KEY,
    slug            TEXT UNIQUE NOT NULL,
    title           TEXT NOT NULL,
    difficulty      TEXT NOT NULL DEFAULT 'Easy',
    description     TEXT NOT NULL,
    time_limit_ms   INT  NOT NULL DEFAULT 2000,
    memory_limit_mb INT  NOT NULL DEFAULT 128,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS test_cases (
    id              SERIAL PRIMARY KEY,
    problem_id      INT  NOT NULL REFERENCES problems(id) ON DELETE CASCADE,
    ordinal         INT  NOT NULL,
    input_data      TEXT NOT NULL,
    expected_output TEXT NOT NULL,
    is_hidden       BOOLEAN NOT NULL DEFAULT TRUE,
    UNIQUE (problem_id, ordinal)
);

CREATE TABLE IF NOT EXISTS submissions (
    id             SERIAL PRIMARY KEY,
    problem_id     INT REFERENCES problems(id) ON DELETE SET NULL,
    language       TEXT NOT NULL,
    code           TEXT NOT NULL,
    verdict        TEXT NOT NULL,
    passed_count   INT  NOT NULL DEFAULT 0,
    total_count    INT  NOT NULL DEFAULT 0,
    max_runtime_ms INT  NOT NULL DEFAULT 0,
    results        JSONB,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS runs (
    id          SERIAL PRIMARY KEY,
    language    TEXT NOT NULL,
    code        TEXT NOT NULL,
    status      TEXT NOT NULL,
    runtime_ms  INT  NOT NULL DEFAULT 0,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
`

func mustOpenDB(url string) *sql.DB {
	db, err := sql.Open("postgres", url)
	if err != nil {
		log.Fatal(err)
	}
	db.SetMaxOpenConns(10)
	db.SetConnMaxIdleTime(5 * time.Minute)

	// Postgres may still be booting: retry for ~30s.
	for i := 0; i < 30; i++ {
		if _, err = db.Exec(schemaSQL); err == nil {
			seedProblems(db)
			return db
		}
		log.Printf("waiting for database: %v", err)
		time.Sleep(time.Second)
	}
	log.Fatalf("could not initialise database: %v", err)
	return nil
}

type seedCase struct {
	in, out string
	hidden  bool
}

type seedProblem struct {
	slug, title, difficulty, desc string
	tlMs, memMB                   int
	cases                         []seedCase
}

// seedProblems inserts the starter problem set. It is idempotent: a problem
// whose slug already exists is left alone.
func seedProblems(db *sql.DB) {
	for _, p := range starterProblems() {
		var id int
		err := db.QueryRow(`
			INSERT INTO problems (slug, title, difficulty, description, time_limit_ms, memory_limit_mb)
			VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (slug) DO NOTHING
			RETURNING id`,
			p.slug, p.title, p.difficulty, p.desc, p.tlMs, p.memMB,
		).Scan(&id)
		if err == sql.ErrNoRows {
			continue // already seeded
		}
		if err != nil {
			log.Printf("seed %s: %v", p.slug, err)
			continue
		}
		for i, c := range p.cases {
			if _, err := db.Exec(
				`INSERT INTO test_cases (problem_id, ordinal, input_data, expected_output, is_hidden) VALUES ($1, $2, $3, $4, $5)`,
				id, i+1, c.in, c.out, c.hidden,
			); err != nil {
				log.Printf("seed %s case %d: %v", p.slug, i+1, err)
			}
		}
		log.Printf("seeded problem %q with %d test cases", p.slug, len(p.cases))
	}
}

func starterProblems() []seedProblem {
	fizz := func(n int) string {
		lines := make([]string, 0, n)
		for i := 1; i <= n; i++ {
			switch {
			case i%15 == 0:
				lines = append(lines, "FizzBuzz")
			case i%3 == 0:
				lines = append(lines, "Fizz")
			case i%5 == 0:
				lines = append(lines, "Buzz")
			default:
				lines = append(lines, strconv.Itoa(i))
			}
		}
		return strings.Join(lines, "\n")
	}

	return []seedProblem{
		{
			slug: "a-plus-b", title: "A + B", difficulty: "Easy", tlMs: 1000, memMB: 64,
			desc: "Read two integers A and B (|A|, |B| ≤ 3·10^9) separated by a space and print A + B.\n\n" +
				"Watch out: the answer can overflow a 32-bit int.",
			cases: []seedCase{
				{"1 2\n", "3", false},
				{"-5 10\n", "5", false},
				{"0 0\n", "0", true},
				{"3000000000 3000000000\n", "6000000000", true},
				{"-3000000000 -3000000000\n", "-6000000000", true},
			},
		},
		{
			slug: "fizzbuzz", title: "FizzBuzz", difficulty: "Easy", tlMs: 1000, memMB: 64,
			desc: "Read N. For every i from 1 to N print one line: \"FizzBuzz\" if i is divisible by 15, " +
				"\"Fizz\" if divisible by 3, \"Buzz\" if divisible by 5, otherwise i itself.",
			cases: []seedCase{
				{"5\n", fizz(5), false},
				{"15\n", fizz(15), false},
				{"1\n", fizz(1), true},
				{"100\n", fizz(100), true},
			},
		},
		{
			slug: "two-sum", title: "Two Sum Indices", difficulty: "Easy", tlMs: 1500, memMB: 128,
			desc: "Line 1: N and target T. Line 2: N integers a[0..N-1].\n" +
				"Print the 0-based indices i < j (space separated) such that a[i] + a[j] = T. " +
				"Exactly one answer exists.",
			cases: []seedCase{
				{"4 9\n2 7 11 15\n", "0 1", false},
				{"3 6\n3 2 4\n", "1 2", false},
				{"5 -3\n-5 2 8 -10 1\n", "0 1", true},
				{"6 1000000000\n500000000 1 2 3 4 500000000\n", "0 5", true},
			},
		},
		{
			slug: "streaming-xor", title: "Streaming XOR (64 MB)", difficulty: "Medium", tlMs: 1500, memMB: 64,
			desc: "Line 1: N. Line 2: N integers. Print the bitwise XOR of all of them.\n\n" +
				"Memory limit is only 64 MB — great for seeing an MLE verdict if you store too much.",
			cases: []seedCase{
				{"5\n4 1 2 1 2\n", "4", false},
				{"3\n7 7 7\n", "7", true},
				{"4\n1024 2048 1024 4096\n", "6144", true},
			},
		},
		{
			slug: "count-primes", title: "Count Primes ≤ N", difficulty: "Medium", tlMs: 2000, memMB: 128,
			desc: "Read N (1 ≤ N ≤ 5·10^6) and print how many primes are ≤ N.\n\n" +
				"Trial division will hit TLE on the hidden tests — use a sieve.",
			cases: []seedCase{
				{"10\n", "4", false},
				{"100\n", "25", false},
				{"1\n", "0", true},
				{"1000000\n", "78498", true},
				{"5000000\n", "348513", true},
			},
		},
	}
}

// ---------- queries ----------

type Problem struct {
	ID            int        `json:"id"`
	Slug          string     `json:"slug"`
	Title         string     `json:"title"`
	Difficulty    string     `json:"difficulty"`
	Description   string     `json:"description,omitempty"`
	TimeLimitMs   int        `json:"time_limit_ms"`
	MemoryLimitMB int        `json:"memory_limit_mb"`
	TotalTests    int        `json:"total_tests"`
	Samples       []TestCase `json:"samples,omitempty"`
}

type TestCase struct {
	ID       int    `json:"id"`
	Ordinal  int    `json:"ordinal"`
	Input    string `json:"input"`
	Expected string `json:"expected"`
	Hidden   bool   `json:"hidden"`
}

func getProblem(db *sql.DB, id int) (*Problem, error) {
	p := &Problem{}
	err := db.QueryRow(`
		SELECT p.id, p.slug, p.title, p.difficulty, p.description, p.time_limit_ms, p.memory_limit_mb,
		       (SELECT COUNT(*) FROM test_cases t WHERE t.problem_id = p.id)
		FROM problems p WHERE p.id = $1`, id,
	).Scan(&p.ID, &p.Slug, &p.Title, &p.Difficulty, &p.Description, &p.TimeLimitMs, &p.MemoryLimitMB, &p.TotalTests)
	if err != nil {
		return nil, err
	}
	return p, nil
}

// getTestCases returns test cases; hidden ones only when includeHidden is set.
func getTestCases(db *sql.DB, problemID int, includeHidden bool) ([]TestCase, error) {
	rows, err := db.Query(`
		SELECT id, ordinal, input_data, expected_output, is_hidden
		FROM test_cases
		WHERE problem_id = $1 AND ($2 OR is_hidden = FALSE)
		ORDER BY ordinal`, problemID, includeHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TestCase
	for rows.Next() {
		var tc TestCase
		if err := rows.Scan(&tc.ID, &tc.Ordinal, &tc.Input, &tc.Expected, &tc.Hidden); err != nil {
			return nil, fmt.Errorf("scan test case: %w", err)
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}
