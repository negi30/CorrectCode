#!/usr/bin/env bash
# End-to-end checks: judging works AND hostile code stays contained.
# Usage: ./scripts/smoke-test.sh [base-url]
set -uo pipefail
URL="${1:-http://localhost:8080}"
pass=0; fail=0

# Sign in if the site has a password (exported by `make test` from .env).
# Login gives a session cookie; every later request sends it.
CURL_AUTH=()
JAR=$(mktemp); trap 'rm -f "$JAR"' EXIT
login() { python3 -c 'import json,sys; print(json.dumps({"username": sys.argv[1], "password": sys.argv[2]}))' "$1" "$2" |
  curl -s -o /dev/null -w '%{http_code}' -c "$JAR" -X POST "$URL/api/login" -H 'Content-Type: application/json' --data-binary @-; }

# json_field <json> <field>  (tiny extractor, avoids needing jq)
json_field() { python3 -c 'import json,sys; print(json.loads(sys.argv[1]).get(sys.argv[2], ""))' "$1" "$2"; }

post() { curl -s ${CURL_AUTH[@]+"${CURL_AUTH[@]}"} -X POST "$URL/api/$1" -H 'Content-Type: application/json' -d "$2"; }
body() { python3 -c 'import json,sys; print(json.dumps(dict(language=sys.argv[1], code=sys.argv[2], **({"problem_id": int(sys.argv[3])} if len(sys.argv) > 3 else {}))))' "$@"; }

check_not() { # check_not <name> <actual> <forbidden-substring>
  if [[ "$2" != *"$3"* ]]; then echo "  ✅ $1"; ((pass++)); else echo "  ❌ $1 (got: ${2:0:200})"; ((fail++)); fi
}
check() { # check <name> <actual> <expected-substring>
  if [[ "$2" == *"$3"* ]]; then echo "  ✅ $1"; ((pass++)); else echo "  ❌ $1 (got: ${2:0:200})"; ((fail++)); fi
}
sleep_between() { sleep 0.6; } # stay under nginx's rate limit

echo "Waiting for $URL ..."
for _ in $(seq 1 60); do curl -sf "$URL/api/health" >/dev/null && break; sleep 2; done

echo "▶ Basics"
check "health endpoint" "$(curl -s "$URL/api/health")" '"ok"'
if [[ -n "${BASIC_AUTH_PASSWORD:-}" ]]; then
  echo "▶ Login"
  check "API without login → 401" "$(curl -s -o /dev/null -w '%{http_code}' "$URL/api/problems")" "401"
  check "page without login → login screen" "$(curl -s -o /dev/null -w '%{http_code} ' -D - "$URL/" | tr -d '\r' | grep -i '^location:' | tr 'A-Z' 'a-z')" "location: /login"
  check "wrong password rejected" "$(login "${BASIC_AUTH_USER:-admin}" "not-the-password")" "401"
  check "right password accepted" "$(login "${BASIC_AUTH_USER:-admin}" "$BASIC_AUTH_PASSWORD")" "200"
  CURL_AUTH=(-b "$JAR")
fi
check "problems are seeded" "$(curl -s ${CURL_AUTH[@]+"${CURL_AUTH[@]}"} "$URL/api/problems")" 'a-plus-b'

echo "▶ Judging (problem 1 = A + B)"
r=$(post submit "$(body python 'a,b=map(int,input().split());print(a+b)' 1)"); sleep_between
check "Python correct → AC" "$(json_field "$r" verdict)" "AC"
if [[ "$(json_field "$r" attempt)" =~ ^[1-9][0-9]*$ ]]; then echo "  ✅ submission has an attempt number"; ((pass++)); else echo "  ❌ submission has no attempt number"; ((fail++)); fi
r=$(post submit "$(body cpp '#include <iostream>
int main(){long long a,b;std::cin>>a>>b;std::cout<<a+b;}' 1)"); sleep_between
check "C++ correct → AC" "$(json_field "$r" verdict)" "AC"
r=$(post submit "$(body cpp '#include <iostream>
int main(){int a,b;std::cin>>a>>b;std::cout<<a+b;}' 1)"); sleep_between
check "C++ int overflow → WA" "$(json_field "$r" verdict)" "WA"
r=$(post submit "$(body cpp 'int main( { broken' 1)"); sleep_between
check "Syntax error → CE" "$(json_field "$r" verdict)" "CE"
r=$(post submit "$(body python 'while True: pass' 1)"); sleep_between
check "Infinite loop → TLE" "$(json_field "$r" verdict)" "TLE"
r=$(post submit "$(body python 'x=[]
while True: x.append(" "*10_000_000)' 1)"); sleep_between
check "Memory hog → MLE" "$(json_field "$r" verdict)" "MLE"
r=$(post submit "$(body python 'raise SystemExit(3)' 1)"); sleep_between
check "Non-zero exit → RE" "$(json_field "$r" verdict)" "RE"

echo "▶ Sandbox escapes (all must FAIL inside the sandbox)"
r=$(post run "$(body python 'open("/hacked.txt","w").write("x")')"); sleep_between
check "root filesystem is read-only" "$r" "Read-only file system"
r=$(post run "$(body python 'import socket;socket.create_connection(("1.1.1.1",80),timeout=2);print("ESCAPED")')"); sleep_between
check_not "no internet access" "$(json_field "$r" stdout)" "ESCAPED"
check "no internet access (error shown)" "$r" "Error"
r=$(post run "$(body python 'import socket;socket.create_connection(("postgres",5432),timeout=2);print("ESCAPED")')"); sleep_between
check_not "cannot reach postgres" "$(json_field "$r" stdout)" "ESCAPED"
r=$(post run "$(body python 'import os;print(os.getuid())')"); sleep_between
check "runs as non-root uid 1000" "$(json_field "$r" stdout)" "1000"
r=$(post run "$(body python 'import os
while True: os.fork()')"); sleep_between
check "fork bomb contained" "$r" "status"
r=$(post run "$(body python 'import os,shutil
shutil.copy("/bin/busybox","/tmp/bb");os.chmod("/tmp/bb",0o755);os.execv("/tmp/bb",["bb","echo","ESCAPED"])')"); sleep_between
check "/tmp is noexec" "$r" "Permission denied"

echo "▶ Launcher (what a hacked API could try)"
NET="${INTERNAL_NET:-isolated-code-judge_internal-net}"
# ask <method> <path> <json> : call the launcher from the internal network, print the HTTP status
ask() { docker run --rm --network "$NET" "${PY_IMAGE:-judge-sandbox-python:latest}" python3 -c 'import sys,urllib.request as u,urllib.error as e
try: print(u.urlopen(u.Request("http://launcher:2375"+sys.argv[2],sys.argv[3].encode() or None,method=sys.argv[1]),timeout=10).status)
except e.HTTPError as x: print(x.code)' "$1" "$2" "$3" 2>&1 | tail -n 1; }
check "launcher is reachable" "$(ask GET /sandboxes "")" "200"
check "raw Docker API is not available" "$(ask POST /containers/create '{"Image":"alpine","HostConfig":{"Privileged":true}}')" "404"
check "privileged sandbox refused" "$(ask POST /sandboxes '{"language":"python","mode":"source","code":"1","time_limit_ms":1000,"mem_limit_mb":64,"HostConfig":{"Privileged":true}}')" "400"
check "other containers are off limits" "$(ask DELETE "/sandboxes/$(docker ps -q --no-trunc --filter label=com.docker.compose.service=postgres | head -n 1)" "")" "404"

echo "▶ Infrastructure"
check "API container has no shell (distroless)" "$(docker compose exec -T api sh -c 'echo hi' 2>&1)" "exec"
check "postgres has no published port" "$(docker compose port postgres 5432 2>&1)" ""
check "no sandbox containers left behind" "$(docker ps -aq --filter label=judge.sandbox=true | wc -l | tr -d ' ')" "0"
size=$(docker image inspect isolated-code-judge-api:latest --format '{{.Size}}' 2>/dev/null || echo 0)
if (( size > 0 && size < 20000000 )); then echo "  ✅ API image is $((size/1000000)) MB (< 20 MB)"; ((pass++)); else echo "  ❌ API image size $size"; ((fail++)); fi

echo ""
echo "Passed: $pass   Failed: $fail"
exit $(( fail > 0 ))
