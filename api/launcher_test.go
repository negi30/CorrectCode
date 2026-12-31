package main

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const otherContainer = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// testLauncher returns a launcher connected to a pretend Docker, plus the calls Docker received.
func testLauncher(t *testing.T) (http.Handler, *[]string, *map[string]any) {
	t.Helper()
	calls, spec, n := []string{}, map[string]any{}, 0
	dir, err := os.MkdirTemp("/tmp", "l") // unix socket paths must be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch {
		case r.URL.Path == "/containers/create":
			spec = map[string]any{}
			_ = json.NewDecoder(r.Body).Decode(&spec)
			n++
			writeJSON(w, http.StatusCreated, map[string]string{"Id": strings.Repeat("b", 63) + string(rune('0'+n))})
		case r.URL.Path == "/containers/json":
			out := []containerID{}
			for i := 1; i <= n; i++ {
				out = append(out, containerID{strings.Repeat("b", 63) + string(rune('0'+i))})
			}
			writeJSON(w, http.StatusOK, out)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	l := newLauncher(Config{PythonImage: "py", CppImage: "cpp", MaxConcurrent: 1}, sock)
	return l.routes(), &calls, &spec
}

func send(h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

const good = `{"language":"python","mode":"source","code":"print(1)","time_limit_ms":1000,"mem_limit_mb":64}`

func TestLauncherWritesTheSpecItself(t *testing.T) {
	h, _, spec := testLauncher(t)
	if rec := send(h, "POST", "/sandboxes", good); rec.Code != 201 {
		t.Fatalf("got %d %s", rec.Code, rec.Body)
	}
	host := (*spec)["HostConfig"].(map[string]any)
	if (*spec)["Image"] != "py" || (*spec)["User"] != "1000:1000" || host["NetworkMode"] != "none" || host["ReadonlyRootfs"] != true {
		t.Fatalf("sandbox is not locked down: %v", *spec)
	}
	for _, key := range []string{"Privileged", "Binds", "Mounts", "CapAdd", "Devices", "PidMode"} {
		if _, there := host[key]; there {
			t.Errorf("%s must never be set", key)
		}
	}
}

func TestLauncherRefusesBadRequests(t *testing.T) {
	h, calls, _ := testLauncher(t)
	for name, body := range map[string]string{
		"privileged":       `{"language":"python","mode":"source","time_limit_ms":1000,"mem_limit_mb":64,"HostConfig":{"Privileged":true}}`,
		"own image":        `{"language":"python","mode":"source","time_limit_ms":1000,"mem_limit_mb":64,"Image":"alpine"}`,
		"unknown language": strings.Replace(good, "python", "bash", 1),
		"unknown mode":     strings.Replace(good, "source", "shell", 1),
		"python binary":    strings.Replace(good, "source", "binary", 1),
		"too much memory":  strings.Replace(good, `"mem_limit_mb":64`, `"mem_limit_mb":9000`, 1),
		"too much time":    strings.Replace(good, `"time_limit_ms":1000`, `"time_limit_ms":999999`, 1),
		"huge code":        strings.Replace(good, "print(1)", strings.Repeat("x", maxCodeBytes+1), 1),
		"not json":         "hello",
	} {
		if rec := send(h, "POST", "/sandboxes", body); rec.Code != 400 {
			t.Errorf("%s: got %d, want 400", name, rec.Code)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("docker was contacted: %v", *calls)
	}
}

func TestLauncherOnlyTouchesItsOwnContainers(t *testing.T) {
	h, calls, _ := testLauncher(t)
	for _, c := range [][2]string{
		{"DELETE", "/sandboxes/" + otherContainer}, {"GET", "/sandboxes/" + otherContainer + "/logs"},
		{"POST", "/sandboxes/" + otherContainer + "/start"}, {"GET", "/sandboxes/..%2f..%2finfo/json"},
		{"POST", "/containers/create"}, {"GET", "/containers/json"}, {"GET", "/images/json"},
		{"POST", "/sandboxes/" + otherContainer + "/exec"},
	} {
		if rec := send(h, c[0], c[1], "{}"); rec.Code != 404 {
			t.Errorf("%s %s: got %d, want 404", c[0], c[1], rec.Code)
		}
	}
	if len(*calls) != 0 {
		t.Errorf("docker was contacted: %v", *calls)
	}
}

func TestLauncherLimitsHowManyAreLive(t *testing.T) {
	h, _, _ := testLauncher(t) // MaxConcurrent 1 -> 3 live
	for i := 0; i < 3; i++ {
		if rec := send(h, "POST", "/sandboxes", good); rec.Code != 201 {
			t.Fatalf("sandbox %d: got %d", i, rec.Code)
		}
	}
	if rec := send(h, "POST", "/sandboxes", good); rec.Code != 429 {
		t.Fatalf("got %d, want 429", rec.Code)
	}
	send(h, "DELETE", "/sandboxes/"+strings.Repeat("b", 63)+"1", "")
}

func TestBinaryIsSplitAndKeptWhole(t *testing.T) {
	l := languageTable(Config{})["cpp"]
	bin := strings.Repeat("A", binaryChunk*2+5)
	spec := buildSpec(l, SandboxRequest{Language: "cpp", Mode: modeBinary, Binary: bin, TimeLimitMs: 1, MemLimitMB: 64})
	got := ""
	for _, e := range spec["Env"].([]string) {
		if len(e) > 128*1024 {
			t.Error("env var is over Linux's 128 KB limit")
		}
		if strings.HasPrefix(e, "BIN_") {
			got += e[strings.Index(e, "=")+1:]
		}
	}
	if got != bin {
		t.Error("the binary changed on the way")
	}
	if validBinary("not a gzip") {
		t.Error("a broken binary was accepted")
	}
}

func TestLauncherAcceptsEveryBuiltInQuestion(t *testing.T) {
	l := newLauncher(Config{MaxConcurrent: 1}, "")
	for _, p := range starterProblems() {
		for i, c := range p.cases {
			for _, req := range []SandboxRequest{{Language: "python", Mode: modeSource}, {Language: "cpp", Mode: modeBinary}} {
				req.Stdin, req.TimeLimitMs, req.MemLimitMB = c.in, p.tlMs, p.memMB
				if err := l.check(req); err != nil {
					t.Errorf("%s, test %d, %s: %v", p.slug, i+1, req.Language, err)
				}
			}
		}
	}
}
