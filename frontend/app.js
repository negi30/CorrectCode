// CorrectCode — frontend (plain JS, no build step, no libraries).

const $ = (id) => document.getElementById(id);
const store = {
  get: (k, d) => { try { return JSON.parse(localStorage.getItem(k)) ?? d; } catch { return d; } },
  set: (k, v) => localStorage.setItem(k, JSON.stringify(v)),
};

const STARTERS = {
  python: `import sys

def solve():
    data = sys.stdin.read().split()
    # your code goes here
    print(data)

solve()
`,
  cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    ios::sync_with_stdio(false);
    cin.tie(nullptr);
    // your code goes here
    return 0;
}
`,
};
// Starter code per problem (by slug). Both languages read the same input into
// the same variable names, so only the solution is left to write.
const PROBLEM_STARTERS = {
  "a-plus-b": {
    python: `a, b = map(int, input().split())

# your code: print a + b
`,
    cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    long long a, b;
    cin >> a >> b;

    // your code: print a + b

    return 0;
}
`,
  },
  "fizzbuzz": {
    python: `n = int(input())

# your code: print one line for each number from 1 to n
`,
    cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    cin >> n;

    // your code: print one line for each number from 1 to n

    return 0;
}
`,
  },
  "two-sum": {
    python: `n, target = map(int, input().split())
nums = list(map(int, input().split()))

# your code: print the two positions
`,
    cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    long long target;
    cin >> n >> target;
    vector<long long> nums(n);
    for (auto &x : nums) cin >> x;

    // your code: print the two positions

    return 0;
}
`,
  },
  "streaming-xor": {
    python: `n = int(input())
nums = list(map(int, input().split()))

# your code: print the XOR of all the numbers
`,
    cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    cin >> n;
    vector<int> nums(n);
    for (auto &x : nums) cin >> x;

    // your code: print the XOR of all the numbers

    return 0;
}
`,
  },
  "count-primes": {
    python: `n = int(input())

# your code: print how many primes are <= n
`,
    cpp: `#include <bits/stdc++.h>
using namespace std;

int main() {
    int n;
    cin >> n;

    // your code: print how many primes are <= n

    return 0;
}
`,
  },
};
const starterFor = (lang) => PROBLEM_STARTERS[state.current?.slug]?.[lang] ?? STARTERS[lang];
const FILE_NAMES = { python: "main.py", cpp: "main.cpp" };

// Hostile programs to show off the sandbox. All are Python.
const ATTACKS = [
  { name: "Fork bomb", code: "import os\nwhile True:\n    os.fork()\n" },
  { name: "Write to /", code: "open('/hacked.txt', 'w').write('pwned')\n" },
  { name: "Reach the internet", code: "import socket\nsocket.create_connection(('1.1.1.1', 80), timeout=2)\nprint('connected?!')\n" },
  { name: "Reach Postgres", code: "import socket\nsocket.create_connection(('postgres', 5432), timeout=2)\nprint('connected?!')\n" },
  { name: "Infinite loop", code: "while True:\n    pass\n" },
  { name: "Eat all RAM", code: "x = []\nwhile True:\n    x.append(' ' * 10_000_000)\n" },
  { name: "Who am I?", code: "import os, platform\nprint('uid:', os.getuid())\nprint('host:', platform.node())\nprint('files:', os.listdir('.'))\nprint('env:', sorted(os.environ))\n" },
  { name: "Exec from /tmp", code: "import os, shutil\nshutil.copy('/bin/busybox', '/tmp/bb')\nos.chmod('/tmp/bb', 0o755)\nos.execv('/tmp/bb', ['bb', 'echo', 'escaped'])\n" },
];

const VERDICT_TEXT = {
  AC: "Accepted", WA: "Wrong Answer", TLE: "Time Limit Exceeded", MLE: "Memory Limit Exceeded",
  RE: "Runtime Error", CE: "Compilation Error", OK: "Finished",
};
const VERDICT_COLOR = { AC: "#22c55e", WA: "#ef4444", TLE: "#f59e0b", MLE: "#a855f7", RE: "#f43f5e", CE: "#eab308" };

const state = {
  problems: [], current: null, busy: false, leftTab: "problem",
  solved: new Set(store.get("solved", [])),
  fontSize: store.get("fontSize", 14.5),
};

// ---------- DOM helpers (always textContent → no XSS) ----------
function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === "class") node.className = v;
    else if (k === "style") node.style.cssText = v;
    else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    node.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return node;
}

function toast(msg, kind = "") {
  const t = el("div", { class: `toast ${kind}` }, msg);
  $("toasts").append(t);
  setTimeout(() => t.remove(), 3200);
}

async function api(path, opts = {}) {
  const res = await fetch(path, { ...opts, headers: { "Content-Type": "application/json", ...(opts.headers || {}) } });
  if (res.status === 401) { location.href = "/login"; throw new Error("Session expired, please sign in again."); }
  if (res.status === 429) throw new Error("Slow down: rate limited by nginx (429). Try again in a second.");
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(body.error || `HTTP ${res.status}`);
  return body;
}

const ago = (iso) => {
  const s = Math.max(1, Math.round((Date.now() - new Date(iso)) / 1000));
  if (s < 60) return `${s}s ago`;
  if (s < 3600) return `${Math.round(s / 60)}m ago`;
  if (s < 86400) return `${Math.round(s / 3600)}h ago`;
  return `${Math.round(s / 86400)}d ago`;
};

// ---------- syntax highlighting (tiny tokenizer) ----------
const KW = {
  python: new Set("False None True and as assert async await break class continue def del elif else except finally for from global if import in is lambda nonlocal not or pass raise return try while with yield".split(" ")),
  cpp: new Set("alignas auto break case catch class const constexpr continue default delete do else enum explicit for friend goto if inline namespace new noexcept operator private protected public return sizeof static struct switch template this throw try typedef typename union using virtual while".split(" ")),
};
const TYPES = {
  python: new Set("int float str list dict set tuple bool range len print input map sorted sum min max abs open enumerate zip".split(" ")),
  cpp: new Set("int long short double float char bool void unsigned signed size_t string vector map set pair unordered_map unordered_set queue stack deque priority_queue array std cin cout cerr endl".split(" ")),
};
const LITERALS = new Set(["true", "false", "nullptr", "NULL", "self"]);

function highlight(code, lang) {
  const comment = lang === "python" ? String.raw`#.*` : String.raw`\/\/.*|\/\*[\s\S]*?\*\/`;
  const pre = lang === "cpp" ? String.raw`^[ \t]*#[ \t]*\w+(?:[ \t]*<[^>\n]*>)?` : "";
  const re = new RegExp(
    `(${comment})|("""[\\s\\S]*?"""|'''[\\s\\S]*?'''|"(?:\\\\.|[^"\\\\\\n])*"|'(?:\\\\.|[^'\\\\\\n])*')|(\\b\\d+(?:\\.\\d+)?(?:e[+-]?\\d+)?[a-zA-Z]*\\b)|([A-Za-z_]\\w*)(?=\\s*\\()|([A-Za-z_]\\w*)${pre ? `|(${pre})` : ""}`,
    "gm"
  );
  const esc = (s) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  let out = "", last = 0, m;
  while ((m = re.exec(code))) {
    out += esc(code.slice(last, m.index));
    const [tok, com, str, num, fn, word, prep] = m;
    let cls = null;
    if (com) cls = "com";
    else if (str) cls = "str";
    else if (num) cls = "num";
    else if (prep) cls = "pre";
    else {
      const w = fn || word;
      if (KW[lang].has(w)) cls = "kw";
      else if (LITERALS.has(w)) cls = "lit";
      else if (TYPES[lang].has(w)) cls = "type";
      else if (fn) cls = "fn";
    }
    out += cls ? `<span class="tk-${cls}">${esc(tok)}</span>` : esc(tok);
    last = m.index + tok.length;
    if (tok.length === 0) re.lastIndex++;
  }
  out += esc(code.slice(last));
  return out + (code.endsWith("\n") ? " " : "");
}

function renderEditor() {
  const code = $("code").value;
  $("highlight").innerHTML = highlight(code, $("lang").value);
  const n = code.split("\n").length;
  $("gutter").textContent = Array.from({ length: n }, (_, i) => i + 1).join("\n");
  syncScroll();
  updateCursor();
}
function syncScroll() {
  $("highlight").scrollTop = $("code").scrollTop;
  $("highlight").scrollLeft = $("code").scrollLeft;
  $("gutter").scrollTop = $("code").scrollTop;
}
function updateCursor() {
  const c = $("code");
  const before = c.value.slice(0, c.selectionStart);
  const line = before.split("\n").length;
  const col = c.selectionStart - before.lastIndexOf("\n");
  $("cursor-pos").textContent = `Ln ${line}, Col ${col}`;
}
function applyFontSize() {
  document.documentElement.style.setProperty("--code-size", `${state.fontSize}px`);
  store.set("fontSize", state.fontSize);
}

// ---------- resizable panes ----------
function setupSplitters() {
  const root = document.documentElement.style;
  const savedW = store.get("leftW", null);
  const savedH = store.get("consoleH", null);
  if (savedW) root.setProperty("--left-w", savedW);
  if (savedH) root.setProperty("--console-h", savedH);

  const drag = (splitter, axis, onMove, onEnd) => {
    splitter.addEventListener("pointerdown", (e) => {
      e.preventDefault();
      splitter.setPointerCapture(e.pointerId);
      document.body.classList.add(axis === "x" ? "dragging-x" : "dragging-y");
      const move = (ev) => onMove(ev);
      const up = () => {
        document.body.classList.remove("dragging-x", "dragging-y");
        splitter.removeEventListener("pointermove", move);
        splitter.removeEventListener("pointerup", up);
        onEnd();
      };
      splitter.addEventListener("pointermove", move);
      splitter.addEventListener("pointerup", up);
    });
  };

  // left / right
  const ws = $("workspace");
  drag($("splitter-v"), "x", (e) => {
    const r = ws.getBoundingClientRect();
    const pct = Math.min(75, Math.max(22, ((e.clientX - r.left) / r.width) * 100));
    root.setProperty("--left-w", `${pct.toFixed(1)}%`);
  }, () => store.set("leftW", root.getPropertyValue("--left-w")));
  $("splitter-v").addEventListener("dblclick", () => { root.setProperty("--left-w", "46%"); store.set("leftW", "46%"); });

  // editor / console
  const pane = $("pane-right");
  drag($("splitter-h"), "y", (e) => {
    const r = pane.getBoundingClientRect();
    const px = Math.min(r.height - 160, Math.max(44, r.bottom - e.clientY));
    $("console").classList.toggle("collapsed", px <= 50);
    root.setProperty("--console-h", `${px}px`);
  }, () => store.set("consoleH", root.getPropertyValue("--console-h")));
  $("splitter-h").addEventListener("dblclick", () => {
    $("console").classList.remove("collapsed");
    root.setProperty("--console-h", "36%"); store.set("consoleH", "36%");
  });
}

// ---------- tabs ----------
let infraTimer = null;
function showLeft(name) {
  state.leftTab = name;
  document.querySelectorAll("[data-left]").forEach((t) => t.classList.toggle("active", t.dataset.left === name));
  ["problem", "list", "submissions", "infra"].forEach((n) => $(`left-${n}`).classList.toggle("hidden", n !== name));
  if (name === "submissions") loadSubmissions();
  clearInterval(infraTimer);
  if (name === "infra") { loadInfra(); infraTimer = setInterval(loadInfra, 2500); }
  if (name === "list") $("problem-search").focus();
}
function showConsole(name) {
  $("console").classList.remove("collapsed");
  document.querySelectorAll("[data-console]").forEach((t) => t.classList.toggle("active", t.dataset.console === name));
  ["testcase", "result", "attack"].forEach((n) => $(`console-${n}`).classList.toggle("hidden", n !== name));
  if (name === "result") $("result-dot").classList.add("hidden");
}

// ---------- problems ----------
async function loadProblems() {
  state.problems = await api("/api/problems");
  renderProblemList();
  const fromHash = Number(location.hash.replace("#", ""));
  const first = state.problems.find((p) => p.id === fromHash) || state.problems[0];
  if (first) selectProblem(first.id);
}

function renderProblemList() {
  const q = $("problem-search").value.trim().toLowerCase();
  $("solved-count").textContent = `${state.problems.filter((p) => state.solved.has(p.id)).length}/${state.problems.length} solved`;
  $("problem-list").replaceChildren(
    ...state.problems
      .map((p, i) => ({ p, i }))
      .filter(({ p }) => !q || p.title.toLowerCase().includes(q) || p.difficulty.toLowerCase().includes(q))
      .map(({ p, i }) =>
        el("li", { "data-id": p.id, class: state.current?.id === p.id ? "active" : "", onclick: () => { selectProblem(p.id); showLeft("problem"); } },
          el("span", { class: "solved" }, state.solved.has(p.id) ? "✓" : ""),
          el("span", { class: "num" }, `${i + 1}.`),
          el("span", { class: "title" }, p.title),
          el("span", { class: `chip ${p.difficulty}` }, p.difficulty)))
  );
}

function stepProblem(delta) {
  if (!state.current || !state.problems.length) return;
  const i = state.problems.findIndex((p) => p.id === state.current.id);
  const next = state.problems[(i + delta + state.problems.length) % state.problems.length];
  selectProblem(next.id);
}

async function selectProblem(id) {
  const p = await api(`/api/problems/${id}`);
  state.current = p;
  history.replaceState(null, "", `#${id}`);
  const index = state.problems.findIndex((x) => x.id === id) + 1;
  $("nav-title").textContent = `${index}. ${p.title}`;
  renderProblemList();

  const samples = p.samples || [];
  const hiddenCount = p.total_tests - samples.length;
  $("problem").replaceChildren(
    el("h1", {}, `${index}. ${p.title}`),
    el("div", { class: "chips" },
      el("span", { class: `chip ${p.difficulty}` }, p.difficulty),
      el("span", { class: "chip" }, `⏱ ${p.time_limit_ms} ms`),
      el("span", { class: "chip" }, `▣ ${p.memory_limit_mb} MB`),
      state.solved.has(p.id) && el("span", { class: "chip Easy" }, "✓ Solved")),
    // "Input:", "Output:" and "Limits:" lines become bold headings.
    el("p", { class: "desc" }, ...p.description.split(/^((?:Input|Output|Limits):)$/m)
      .map((part, i) => (i % 2 ? el("b", {}, part) : part))),
    ...samples.map((s, i) =>
      el("div", { class: "example" },
        el("h3", {}, `Example ${i + 1}:`),
        el("div", { class: "example-body" },
          el("div", { class: "example-row" }, el("b", {}, "Input :"), el("pre", {}, s.input.trimEnd())),
          el("div", { class: "example-row" }, el("b", {}, "Output :"), el("pre", {}, s.expected.trimEnd()))))),
    el("div", { class: "note" },
      el("span", { class: "note-ico" }, "🔒"),
      el("div", {},
        el("b", {}, `${hiddenCount} hidden test case${hiddenCount === 1 ? "" : "s"}`),
        "Your submission is also judged on tests you can't see, each one inside its own air-gapped container. Read from stdin, print to stdout."))
  );

  $("case-chips").replaceChildren(
    ...samples.map((s, i) => el("button", {
      class: `case-chip${i === 0 ? " active" : ""}`,
      onclick: (e) => {
        document.querySelectorAll(".case-chip").forEach((c) => c.classList.remove("active"));
        e.currentTarget.classList.add("active");
        $("stdin").value = s.input;
      },
    }, `Case ${i + 1}`))
  );
  $("stdin").value = samples[0]?.input ?? "";
  restoreCode();
}

// ---------- editor ----------
const codeKey = () => `code:${state.current?.id ?? 0}:${$("lang").value}`;
let saveTimer = null;

function restoreCode() {
  const lang = $("lang").value;
  store.set("lang", lang);
  $("file-tab").textContent = FILE_NAMES[lang];
  // Untouched copies of the old generic starter are replaced by the new one.
  const saved = localStorage.getItem(codeKey());
  $("code").value = saved === null || saved === STARTERS[lang] ? starterFor(lang) : saved;
  renderEditor();
}

const PAIRS = { "(": ")", "[": "]", "{": "}", '"': '"', "'": "'" };

function setupEditor() {
  const code = $("code");
  code.addEventListener("input", () => {
    renderEditor();
    $("save-state").textContent = "Saving…";
    $("save-state").classList.add("dirty");
    clearTimeout(saveTimer);
    saveTimer = setTimeout(() => {
      localStorage.setItem(codeKey(), code.value);
      $("save-state").textContent = "Saved locally";
      $("save-state").classList.remove("dirty");
    }, 400);
  });
  code.addEventListener("scroll", syncScroll);
  ["click", "keyup", "select"].forEach((ev) => code.addEventListener(ev, updateCursor));
  code.addEventListener("keydown", (e) => {
    const { selectionStart: s, selectionEnd: t, value } = code;
    const insert = (text, caretOffset = text.length) => {
      code.setRangeText(text, s, t, "end");
      code.selectionStart = code.selectionEnd = s + caretOffset;
      code.dispatchEvent(new Event("input"));
    };
    if (e.key === "Enter" && (e.metaKey || e.ctrlKey)) {
      e.preventDefault();
      e.shiftKey ? submit() : run();
    } else if (e.key === "Tab") {
      e.preventDefault();
      insert("    ");
    } else if (e.key === "Enter") {
      e.preventDefault();
      const line = value.slice(0, s).split("\n").pop();
      let indent = line.match(/^\s*/)[0];
      const opens = /[:{\[(]\s*$/.test(line);
      if (opens) indent += "    ";
      // cursor between {} -> put the closing brace on its own line
      if (/[{\[(]\s*$/.test(line) && /^[}\])]/.test(value.slice(t))) {
        const outer = indent.slice(4);
        insert(`\n${indent}\n${outer}`, indent.length + 1);
      } else insert(`\n${indent}`);
    } else if (PAIRS[e.key] && s === t) {
      const nextCh = value[s];
      if ((e.key === '"' || e.key === "'") && nextCh === e.key) { e.preventDefault(); code.selectionStart = code.selectionEnd = s + 1; return; }
      e.preventDefault();
      insert(e.key + PAIRS[e.key], 1);
    } else if ([")", "]", "}"].includes(e.key) && value[s] === e.key && s === t) {
      e.preventDefault();
      code.selectionStart = code.selectionEnd = s + 1;
    } else if (e.key === "Backspace" && s === t && PAIRS[value[s - 1]] === value[s]) {
      e.preventDefault();
      code.setRangeText("", s - 1, s + 1, "end");
      code.dispatchEvent(new Event("input"));
    }
  });

  $("lang").value = store.get("lang", "python");
  $("lang").addEventListener("change", restoreCode);
  $("btn-reset").addEventListener("click", () => {
    if (!confirm("Reset the editor to the starter code?")) return;
    localStorage.removeItem(codeKey());
    restoreCode();
    toast("Editor reset to starter code");
  });
  $("btn-copy").addEventListener("click", async () => {
    try { await navigator.clipboard.writeText(code.value); toast("Code copied", "ok"); }
    catch { toast("Clipboard not available", "err"); }
  });
  $("btn-font-up").addEventListener("click", () => { state.fontSize = Math.min(22, state.fontSize + 1); applyFontSize(); });
  $("btn-font-down").addEventListener("click", () => { state.fontSize = Math.max(11, state.fontSize - 1); applyFontSize(); });
  $("btn-maximize").addEventListener("click", () => {
    const on = $("workspace").classList.toggle("editor-max");
    $("btn-maximize").textContent = on ? "⤡" : "⤢";
    $("btn-maximize").title = on ? "Restore layout" : "Maximize editor";
  });
  applyFontSize();

  $("attack-buttons").replaceChildren(
    ...ATTACKS.map((a) => el("button", {
      onclick: () => {
        $("lang").value = "python";
        $("file-tab").textContent = FILE_NAMES.python;
        $("code").value = a.code;
        renderEditor();
        run();
      },
    }, a.name))
  );

  document.querySelectorAll("[data-left]").forEach((t) => t.addEventListener("click", () => showLeft(t.dataset.left)));
  document.querySelectorAll("[data-console]").forEach((t) => t.addEventListener("click", () => showConsole(t.dataset.console)));
  $("btn-toggle-console").addEventListener("click", () => {
    const c = $("console");
    c.classList.toggle("collapsed");
    $("btn-toggle-console").textContent = c.classList.contains("collapsed") ? "⌃" : "⌄";
  });
  $("problem-search").addEventListener("input", renderProblemList);
  $("btn-prev").addEventListener("click", () => stepProblem(-1));
  $("btn-next").addEventListener("click", () => stepProblem(1));
  $("nav-title").addEventListener("click", () => showLeft("list"));
  document.addEventListener("keydown", (e) => {
    if (e.altKey && e.key === "ArrowLeft") { e.preventDefault(); stepProblem(-1); }
    if (e.altKey && e.key === "ArrowRight") { e.preventDefault(); stepProblem(1); }
  });
}

// ---------- run / submit ----------
function setBusy(b, label, which) {
  state.busy = b;
  for (const id of ["btn-run", "btn-submit"]) {
    const btn = $(id);
    btn.disabled = b;
    const span = btn.querySelector("span:not(.spinner)");
    if (b && id === which) { btn.dataset.label = span.textContent; span.textContent = id === "btn-run" ? "Running" : "Judging"; btn.prepend(el("span", { class: "spinner" })); }
    if (!b) { btn.querySelector(".spinner")?.remove(); if (btn.dataset.label) span.textContent = btn.dataset.label; }
  }
  if (b) {
    showConsole("result");
    $("console-result").replaceChildren(el("p", { class: "muted" }, el("span", { class: "spinner" }), label));
  }
}

function verdictHeader(v, detail) {
  return el("div", { class: "verdict" }, el("h2", { class: `c-${v}` }, VERDICT_TEXT[v] || v), el("small", {}, detail));
}
const block = (label, text) => [el("div", { class: "out-label" }, label), el("pre", { class: "out" }, text || "(empty)")];

function receipt(sb, count) {
  if (!sb) return null;
  const kv = (k, v) => el("span", {}, `${k}: `, el("b", {}, v));
  return el("div", { class: "receipt" },
    el("div", { class: "rh" }, `🧾 Sandbox receipt${count > 1 ? ` (last of ${count} containers)` : ""}`),
    el("div", { class: "kv" },
      kv("container", sb.container_id),
      kv("image", sb.image.split("/").pop()),
      kv("network", sb.network),
      kv("rootfs", sb.read_only_rootfs ? "read-only" : "writable"),
      kv("user", sb.user),
      kv("memory", `${sb.memory_mb} MB`),
      kv("cpu", `${sb.cpus} core`),
      kv("pids", `max ${sb.pids_limit}`),
      kv("caps", `drop ${sb.cap_drop}`),
      kv("tmpfs", (sb.tmpfs || []).join(", ")),
      kv("lifetime", `${sb.lifetime_ms} ms`),
      kv("status", sb.removed ? "destroyed ✓" : "running")));
}

function flagResult(verdict) {
  const dot = $("result-dot");
  dot.style.color = VERDICT_COLOR[verdict] || "#22c55e";
  if (!$("console-result").classList.contains("hidden")) return;
  dot.classList.remove("hidden");
}

async function run() {
  if (state.busy) return;
  setBusy(true, "Spawning an air-gapped sandbox container…", "btn-run");
  try {
    const r = await api("/api/run", {
      method: "POST",
      body: JSON.stringify({ language: $("lang").value, code: $("code").value, stdin: $("stdin").value }),
    });
    $("console-result").replaceChildren(
      verdictHeader(r.status, `Runtime: ${r.runtime_ms} ms · exit code ${r.exit_code}`),
      ...block("Input", $("stdin").value),
      ...block("Output", r.stdout),
      ...(r.stderr ? block("Error", r.stderr) : []),
      receipt(r.sandbox, 1)
    );
    flagResult(r.status);
  } catch (err) {
    $("console-result").replaceChildren(el("pre", { class: "out c-RE" }, err.message));
    toast(err.message, "err");
  } finally {
    setBusy(false);
  }
}

async function submit() {
  if (state.busy || !state.current) return;
  setBusy(true, `Judging against ${state.current.total_tests} test cases, one fresh container each…`, "btn-submit");
  try {
    const r = await api("/api/submit", {
      method: "POST",
      body: JSON.stringify({ problem_id: state.current.id, language: $("lang").value, code: $("code").value }),
    });
    const tiles = r.results.map((t) =>
      el("div", { class: `test c-${t.verdict}` },
        el("span", { class: "d" }), `Test ${t.ordinal}${t.hidden ? " 🔒" : ""}`,
        el("span", { class: "meta" }, `${t.verdict} · ${t.runtime_ms}ms`)));
    for (let i = r.results.length; i < r.total_count; i++) {
      tiles.push(el("div", { class: "test pending" }, el("span", { class: "d" }), `Test ${i + 1}`, el("span", { class: "meta" }, "skipped")));
    }

    const details = [];
    if (r.compile_error) details.push(...block("Compiler output", r.compile_error));
    const failed = r.results.find((t) => t.verdict !== "AC");
    if (failed && !failed.hidden && failed.verdict !== "CE") {
      details.push(...block(`Input (test ${failed.ordinal})`, failed.input), ...block("Expected", failed.expected), ...block("Your output", failed.actual));
      if (failed.stderr) details.push(...block("Error", failed.stderr));
    } else if (failed?.hidden) {
      details.push(el("p", { class: "muted" }, "🔒 Failed on a hidden test case. Its input stays secret, just like a real judge."));
    }

    if (r.verdict === "AC") {
      const first = !state.solved.has(r.problem_id);
      state.solved.add(r.problem_id);
      store.set("solved", [...state.solved]);
      renderProblemList();
      const tries = r.attempt > 1 ? ` on attempt #${r.attempt}` : r.attempt === 1 ? " on the first try" : "";
      toast(first ? `🎉 Accepted${tries}! Problem solved.` : `Accepted again${tries} ✓`, "ok");
    }
    $("console-result").replaceChildren(
      verdictHeader(r.verdict, `${r.attempt ? `Attempt #${r.attempt} · ` : ""}${r.passed_count} / ${r.total_count} test cases passed · max ${r.max_runtime_ms} ms`),
      el("div", { class: "tests" }, tiles),
      ...details,
      receipt(r.last_sandbox, r.sandboxes_used)
    );
    flagResult(r.verdict);
  } catch (err) {
    $("console-result").replaceChildren(el("pre", { class: "out c-RE" }, err.message));
    toast(err.message, "err");
  } finally {
    setBusy(false);
  }
}

async function loadSubmissions() {
  try {
    const subs = await api("/api/submissions?limit=30");
    $("submissions").replaceChildren(
      ...(subs.length ? subs.map((s) => el("tr", {},
        el("td", { class: "muted" }, s.id),
        el("td", {}, s.problem),
        el("td", { class: "muted" }, `#${s.attempt}`),
        el("td", {}, s.language === "cpp" ? "C++" : "Python"),
        el("td", {}, el("span", { class: `verdict-text c-${s.verdict}` }, VERDICT_TEXT[s.verdict] || s.verdict)),
        el("td", {}, `${s.passed_count}/${s.total_count}`),
        el("td", {}, `${s.max_runtime_ms} ms`),
        el("td", { class: "muted", title: new Date(s.created_at).toLocaleString() }, ago(s.created_at))))
      : [el("tr", {}, el("td", { colspan: "8", class: "muted" }, "No submissions yet. Solve something!"))])
    );
  } catch { /* ignore */ }
}

// ---------- Under the Hood (Docker concepts, live) ----------
const tags = (...t) => el("div", { class: "tags" }, t.map((x) => el("span", { class: x.startsWith("!") ? "tag g" : "tag" }, x.replace(/^!/, ""))));
const box = (name, image, ...t) => el("div", { class: "box" }, el("b", {}, name), el("div", { class: "img" }, image), tags(...t));

const CONCEPTS = [
  ["Containers vs VMs", "Each run gets its own container in ~0.3 s, something a VM can't do", "api/sandbox.go"],
  ["Dockerfile & layer caching", "go.mod copied before source, so dependencies are cached", "api/Dockerfile"],
  ["Multi-stage build", "Go compiled in a 300 MB builder stage, only the binary is kept", "api/Dockerfile"],
  ["Distroless image", "API runs on distroless/static: no shell, 15 MB, non-root", "api/Dockerfile"],
  [".dockerignore", "Keeps .git, .env and junk out of the build context", "api/.dockerignore"],
  ["Bind mounts", "Dev mode: nginx.conf + website mounted read-only (:ro), edit & refresh", "docker-compose.yml"],
  ["Named volumes", "pg_data (database) and nginx_logs survive container recreation", "docker-compose.yml"],
  ["tmpfs mounts", "Sandbox /tmp is in RAM, noexec, 64 MB cap", "api/sandbox.go"],
  ["Custom bridge networks", "public-net + internal-net, containers find each other by DNS name", "docker-compose.yml"],
  ["Internal network", "internal: true, so Postgres has no route in or out", "docker-compose.yml"],
  ["--network none", "Sandboxes and the log sidecar have no network at all", "api/sandbox.go"],
  ["Resource limits (cgroups)", "Memory, CPU and PID limits produce the MLE/TLE verdicts", "api/sandbox.go"],
  ["Security hardening", "Non-root users, cap_drop ALL, no-new-privileges, read-only rootfs", "docker-compose.yml"],
  ["Docker socket safety", "API can only ask a strict launcher for a sandbox, never Docker itself", "api/launcher.go"],
  ["Docker Engine API", "Containers created/started/removed over plain HTTP", "api/docker.go"],
  ["Healthchecks & depends_on", "nginx waits for a healthy API, API waits for healthy Postgres", "docker-compose.yml"],
  ["Sidecar pattern", "Vector reads the shared log volume and raises alerts", "vector/vector.yaml"],
  ["Docker Compose", "Dev, prod-override and server deploy files", "docker-compose*.yml"],
  ["Registry & tags", "Images pushed to GHCR tagged with the git commit SHA", ".github/workflows/ci.yml"],
  ["Multi-arch images", "amd64 + arm64 builds (Oracle Ampere / AWS Graviton)", ".github/workflows/ci.yml"],
  ["CI/CD (GitHub Actions)", "Lint → build → 20 tests → Trivy scan → publish → deploy", ".github/workflows/ci.yml"],
  ["Linux & shell scripting", "Server setup, cron backups, iptables, smoke tests", "deploy/server-setup.sh"],
];

async function loadInfra() {
  let s;
  try { s = await api("/api/system"); } catch (e) { $("infra").replaceChildren(el("p", { class: "muted" }, e.message)); return; }
  const v = s.verdicts || {};
  const totalV = Object.values(v).reduce((a, b) => a + b, 0);
  const stat = (val, key, live) => el("div", { class: "stat" }, el("div", { class: `v${live ? " live" : ""}` }, live ? el("span", { class: "pulse" }) : null, val), el("div", { class: "k" }, key));

  $("infra").replaceChildren(el("div", { class: "infra" },
    el("h2", {}, "How CorrectCode uses Docker"),
    el("p", { class: "lead" }, "Every number below is live. Run some code and watch the counters move."),

    el("div", { class: "stat-grid" },
      stat(`${s.active_sandboxes}/${s.max_concurrent}`, "sandboxes running now", true),
      stat(s.total_sandboxes, "containers created & destroyed"),
      stat(`${s.avg_lifetime_ms} ms`, "avg container lifetime"),
      stat(s.memory_kills, "memory (cgroup) kills"),
      stat(s.timeouts, "time-limit kills"),
      stat(s.submissions, "submissions judged")),

    el("h3", {}, "Architecture"),
    el("div", { class: "arch" },
      el("div", { class: "flow" }, "🌐 browser  →  :80"),
      el("div", { class: "zone public" },
        el("div", { class: "zone-title" }, "public-net", el("em", {}, "custom bridge network")),
        el("div", { class: "arch-row" },
          box("nginx", "nginx:1.27-alpine", "!port 80 published", "bind mount :ro (dev)", "baked image (prod)", "named volume: logs", "rate limit"),
          box("api", "distroless/static · 15 MB", "!multi-stage", "!distroless", "non-root", "read-only", "on BOTH networks"))),
      el("div", { class: "arch-row" },
        el("div", { class: "zone internal" },
          el("div", { class: "zone-title" }, "internal-net", el("em", {}, "internal: true")),
          el("div", { class: "boxes" },
            box("postgres", "postgres:16-alpine", "!named volume: pg_data", "no published port", "healthcheck"),
            box("launcher", "same image as the api", "!only one with docker.sock", "starts sandboxes, nothing else", "writes every setting itself", "no Docker API for the api"))),
        el("div", { class: "zone none" },
          el("div", { class: "zone-title" }, "network: none", el("em", {}, "no network at all")),
          el("div", { class: "boxes" },
            box(`sandbox × ${s.active_sandboxes} live`, "judge-sandbox-python / -cpp", "!ephemeral", "read-only rootfs", "tmpfs /tmp noexec", "128 MB · 1 CPU · 64 PIDs", "uid 1000 · cap_drop ALL"),
            box("log-shipper", "vector (sidecar)", "!sidecar", "logs volume :ro", "alerts on 4xx/5xx"))))),

    el("h3", {}, "Verdict distribution"),
    totalV
      ? el("div", {},
          el("div", { class: "vbar" }, Object.entries(v).map(([k, n]) => el("span", { style: `width:${(n / totalV) * 100}%;background:${VERDICT_COLOR[k] || "#555"}`, title: `${k}: ${n}` }))),
          el("div", { class: "vlegend" }, Object.entries(v).map(([k, n]) => el("span", {}, el("i", { style: `background:${VERDICT_COLOR[k] || "#555"}` }), `${VERDICT_TEXT[k] || k} ${n}`))))
      : el("p", { class: "muted" }, "No submissions yet."),

    el("h3", {}, "Docker concepts in this project"),
    el("table", { class: "concepts" }, el("tbody", {},
      CONCEPTS.map(([c, how, file]) => el("tr", {}, el("td", {}, c), el("td", {}, how), el("td", {}, el("code", {}, file)))))),

    el("p", { class: "muted", style: "margin-top:18px;font-size:12px" },
      `version ${s.version} · uptime ${Math.floor(s.uptime_seconds / 60)} min · ${s.problems} problems · ${s.playground_runs} playground runs`)
  ));
}

// ---------- boot ----------
$("btn-run").addEventListener("click", run);
$("btn-submit").addEventListener("click", submit);
setupEditor();
setupSplitters();
renderEditor();
loadProblems().catch((e) => $("problem").replaceChildren(el("p", { class: "muted" }, `Could not load problems: ${e.message}`)));

// ---------- signed-in user + sign out ----------
(async () => {
  try {
    const res = await fetch("/api/me");
    const me = res.ok ? await res.json() : null;
    if (!me || !me.auth || !me.user) return; // login turned off (local dev)
    $("user-chip").classList.remove("hidden");
    $("user-name").textContent = me.user;
    $("btn-logout").addEventListener("click", async () => {
      await fetch("/api/logout", { method: "POST" }).catch(() => {});
      location.href = "/login";
    });
  } catch { /* ignore */ }
})();
