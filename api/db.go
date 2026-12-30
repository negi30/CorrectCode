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

// seedProblems writes the starter problem set. The code is the source of truth:
// a problem that already exists (same slug) gets its text, limits and tests
// refreshed, and keeps its id so old submissions still point to it.
func seedProblems(db *sql.DB) {
	for _, p := range starterProblems() {
		if err := seedOne(db, p); err != nil {
			log.Printf("seed %s: %v", p.slug, err)
		}
	}
}

// seedOne runs in one transaction, so a problem is never left without tests.
func seedOne(db *sql.DB, p seedProblem) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit

	var id int
	if err := tx.QueryRow(`
		INSERT INTO problems (slug, title, difficulty, description, time_limit_ms, memory_limit_mb)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (slug) DO UPDATE SET
			title = EXCLUDED.title, difficulty = EXCLUDED.difficulty, description = EXCLUDED.description,
			time_limit_ms = EXCLUDED.time_limit_ms, memory_limit_mb = EXCLUDED.memory_limit_mb
		RETURNING id`,
		p.slug, p.title, p.difficulty, p.desc, p.tlMs, p.memMB,
	).Scan(&id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM test_cases WHERE problem_id = $1`, id); err != nil {
		return err
	}
	for i, c := range p.cases {
		if _, err := tx.Exec(
			`INSERT INTO test_cases (problem_id, ordinal, input_data, expected_output, is_hidden) VALUES ($1, $2, $3, $4, $5)`,
			id, i+1, c.in, c.out, c.hidden,
		); err != nil {
			return fmt.Errorf("case %d: %w", i+1, err)
		}
	}
	return tx.Commit()
}

// bigTwoSum: every number is even except the last, and the target is odd, so
// the only valid pair is the last two positions.
func bigTwoSum(n int) seedCase {
	nums := make([]string, n)
	for i := range nums {
		nums[i] = strconv.Itoa(2 * i)
	}
	nums[n-1] = "1000001"
	target := 2*(n-2) + 1000001
	return seedCase{fmt.Sprintf("%d %d\n%s\n", n, target, strings.Join(nums, " ")), fmt.Sprintf("%d %d", n-2, n-1), true}
}

func bigXOR(n int) seedCase {
	nums, x := make([]string, n), 0
	for i := range nums {
		v := (i*7919 + 13) % 1000000001
		nums[i] = strconv.Itoa(v)
		x ^= v
	}
	return seedCase{fmt.Sprintf("%d\n%s\n", n, strings.Join(nums, " ")), strconv.Itoa(x), true}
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
			desc: "Add two whole numbers and print the result.\n\n" +
				"Input:\nOne line with two integers, A and B, separated by a space.\n\n" +
				"Output:\nOne integer: A + B.\n\n" +
				"Limits:\nA and B are between -3,000,000,000 and 3,000,000,000. In C++ use long long, because int is too small.",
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
			desc: "Count from 1 to N, replacing some of the numbers with words:\n" +
				"• divisible by both 3 and 5: print FizzBuzz\n" +
				"• divisible by 3 only: print Fizz\n" +
				"• divisible by 5 only: print Buzz\n" +
				"• anything else: print the number\n\n" +
				"Input:\nOne integer, N.\n\n" +
				"Output:\nN lines, one for each number from 1 to N.\n\n" +
				"Limits:\nN is between 1 and 1,000.",
			cases: []seedCase{
				{"5\n", fizz(5), false},
				{"15\n", fizz(15), false},
				{"1\n", fizz(1), true},
				{"100\n", fizz(100), true},
				{"1000\n", fizz(1000), true},
			},
		},
		{
			slug: "two-sum", title: "Two Sum", difficulty: "Easy", tlMs: 1500, memMB: 128,
			desc: "In a list of N integers, find the two that add up to the target T, and print their positions.\n\n" +
				"Input:\nLine 1: two integers, N and T.\nLine 2: the N integers in the list, separated by spaces.\n\n" +
				"Output:\nThe two positions, smaller one first, separated by a space. Positions start at 0.\n\n" +
				"Limits:\nN is between 2 and 1,000. Exactly one pair works, and you can't use the same position twice.",
			cases: []seedCase{
				{"4 9\n2 7 11 15\n", "0 1", false},
				{"3 6\n3 2 4\n", "1 2", false},
				{"5 -3\n-5 2 8 -10 1\n", "0 1", true},
				{"6 1000000000\n500000000 1 2 3 4 500000000\n", "0 5", true},
				bigTwoSum(1000),
			},
		},
		{
			slug: "streaming-xor", title: "XOR of a List", difficulty: "Easy", tlMs: 1500, memMB: 64,
			desc: "Combine all the numbers in a list with XOR (the ^ operator in both Python and C++) and print the result. " +
				"For example, 5 ^ 1 = 4.\n\n" +
				"Input:\nLine 1: one integer, N.\nLine 2: N integers, separated by spaces.\n\n" +
				"Output:\nOne integer: the XOR of all N numbers.\n\n" +
				"Limits:\nN is between 1 and 10,000. Each number is between 0 and 1,000,000,000.",
			cases: []seedCase{
				{"5\n4 1 2 1 2\n", "4", false},
				{"3\n7 7 7\n", "7", true},
				{"4\n1024 2048 1024 4096\n", "6144", true},
				bigXOR(10000),
			},
		},
		{
			slug: "count-primes", title: "Count Primes ≤ N", difficulty: "Medium", tlMs: 2000, memMB: 128,
			desc: "Count how many prime numbers there are from 1 to N. " +
				"A prime is a number greater than 1 that divides evenly only by 1 and itself.\n\n" +
				"Input:\nOne integer, N.\n\n" +
				"Output:\nOne integer: how many primes are less than or equal to N.\n\n" +
				"Limits:\nN is between 1 and 5,000,000. Testing each number separately is likely to be too slow in Python, so try a sieve.",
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
