# ✅ CorrectCode

**CorrectCode** is a self-hosted **online coding judge** (like LeetCode): write Python or C++ in the browser, submit it, and get graded against hidden test cases (**AC / WA / TLE / MLE / RE / CE**).

The interesting part is the infrastructure. Every submission runs inside a **brand-new, throw-away Docker container** that has no network, a read-only filesystem, no root, and strict CPU, memory, and process limits. The container is destroyed right after. You can paste a fork bomb or `rm -rf /` and nothing happens to the host.

> A hands-on DevOps project covering multi-stage and distroless builds, custom bridge networks, named volumes, bind mounts, sidecars, CI/CD, and cloud deployment.

## 🌐 Try it live

**https://correctcode.duckdns.org**

| | |
|---|---|
| Username | `openuser` |
| Password | `AWHWWqCX50mAWvv5` |

The login is shared and public on purpose. It keeps bots and crawlers off a small free server, while anyone reading this can try the judge.

> **Note:** everyone signs in with the same account, so the **Submissions** tab is one shared list: you'll see other visitors' submissions, and they'll see yours. Attempt numbers count every submission on a problem, not just yours. Only **Submit** adds to the list. **Run** (and the Attack Lab) is a scratch test that isn't saved there.

---

## Architecture

```mermaid
flowchart LR
    U[Browser] -->|:8080| N

    subgraph public-net
        N[nginx<br/>reverse proxy + rate limit]
        A[api<br/>Go, distroless, 15 MB]
    end

    subgraph internal-net [internal-net · internal: true · no internet]
        P[(postgres)]
        S[launcher<br/>starts sandboxes, nothing else]
    end

    N -->|/api/*| A
    A --> P
    A -->|HTTP :2375| S
    S -->|docker.sock :ro| D{{Docker Engine}}
    D -.creates & destroys.-> X[sandbox container<br/>network: none · read-only · uid 1000<br/>128 MB · 1 CPU · 64 PIDs]

    N -. writes JSON logs .-> V[(nginx_logs volume)]
    V -. read-only .-> L[log-shipper<br/>Vector sidecar · network: none]
```

| Container | Image | Networks | Storage | Why it's built this way |
|---|---|---|---|---|
| `nginx` | nginx:1.27-alpine | public-net (only published port) | **bind mounts** `:ro` for config and UI, **named volume** for logs | Single entry point. Rate-limits code execution to 2 req/s per IP |
| `api` | Go → **distroless**, **15 MB** | public-net **and** internal-net | stateless, `read_only: true` | Multi-stage build, no shell, non-root, all capabilities dropped |
| `postgres` | postgres:16-alpine | internal-net only | **named volume** `pg_data` | No port exposed. The host and the internet can't reach it |
| `launcher` | same image as the API, started with `-launcher` | internal-net only | `docker.sock` | The only container that can reach Docker. The API can only ask "run this Python/C++ with these limits"; the launcher writes every container setting itself |
| `log-shipper` | Vector (alpine) | **none** | logs volume `:ro` | Sidecar that turns 4xx/5xx and nginx errors into alerts |
| sandbox (temporary) | `judge-sandbox-python` / `judge-sandbox-cpp` | **none** | tmpfs `/tmp` (noexec) and `/box` (C++ binary only) | Runs untrusted code, then gets deleted |

## How a submission flows

1. The browser `POST`s `/api/submit` to **nginx**, which rate-limits and forwards it to the **api**.
2. The API loads the problem and **all** its test cases (hidden ones included) from **Postgres**.
3. For each test case, it asks the **launcher** for a sandbox. The launcher creates a container with:
   `NetworkMode: none`, `ReadonlyRootfs`, `User 1000`, `CapDrop ALL`, `no-new-privileges`, `Memory = MemorySwap`, `PidsLimit 64`, `NanoCpus 1e9`.
4. The user's code and input travel as **environment variables** and are never pasted into a shell command (no injection). A fixed script writes them to files and runs the program under GNU `timeout`. C++ is compiled once per submission in its own sandbox, and the binary is handed to each test's container.
5. The API waits, reads the logs, checks `OOMKilled`, and decides the verdict:

| Verdict | How it is detected |
|---|---|
| **AC** | exit 0 and output matches (trailing whitespace ignored) |
| **WA** | exit 0 but output differs |
| **TLE** | `timeout` exit 124, or the hard deadline outside the container |
| **MLE** | cgroup `OOMKilled`, SIGKILL, `MemoryError`, or `std::bad_alloc` |
| **RE** | any other non-zero exit (crash, exception, segfault) |
| **CE** | the compiler failed (special exit code 42 before the program runs) |

6. The container is **force-removed** in every case, and the result is saved to Postgres. Hidden tests return only verdict and time, never their input or output.

## Quick start

Requirements: Docker Desktop (or Docker Engine + Compose v2) and `make`.

```bash
make up      # builds sandbox images + API, starts everything
```
Open **http://localhost:8080**.

```bash
make test    # end-to-end checks: verdicts + sandbox escape attempts
```

Other useful commands (`make help` lists them all):

| Command | What it does |
|---|---|
| `make logs` | follow API + nginx logs |
| `make alerts` | watch the Vector sidecar's HTTP error alerts |
| `make size` | show image sizes (API ≈ 15 MB) |
| `make access-log` | read JSON access logs straight from the named volume |
| `make psql` | SQL shell inside the database container |
| `make lint` / `make scan` | hadolint the Dockerfiles / Trivy CVE scan |
| `make prod` | production mode locally: website + configs **baked into images**, no bind mounts |
| `make down` / `make clean` | stop (keep data) / stop and **delete** volumes |

### Three ways to run it

| File | Used for | Website files come from |
|---|---|---|
| `docker-compose.yml` | local development (`make up`) | **bind mounts**: edit a file, refresh the browser |
| `+ docker-compose.prod.yml` | production test (`make prod`) | **baked into the image** at build time |
| `docker-compose.deploy.yml` | the real server | **pre-built images from GHCR**: no source code on the server |

## Features

- **Two-pane judge UI**: problem on the left, editor on the right, both **resizable** (drag the dividers; double-click resets).
- **Editor**: syntax highlighting, line numbers, auto-indent, bracket pairing, font size, copy, maximize, autosave per problem and language.
- **Verdicts**: AC / WA / TLE / MLE / RE / CE per test case. Hidden tests stay hidden.
- **Sandbox receipt** on every run: container ID, image, network, limits, lifetime, and "destroyed ✓".
- **Under the Hood tab**: live sandbox counters, an architecture map, verdict chart, and every Docker concept used, with the file that shows it.
- **Attack Lab**: one-click hostile programs to prove the isolation.
- **Optional password login** controlled from `.env`: checked by nginx and again by the API itself.

## Deploy for free with no laptop involved

```
git push ──► GitHub Actions ──► test (e2e checks + Trivy on all 5 images)
                     │
                     └─► build amd64 + arm64 images ──► GHCR (free registry)
                                                          │
                     Oracle Cloud Always Free VM  ◄───────┘  ssh: docker compose pull && up -d
```

Your computer only pushes code. Building, testing, publishing and deploying all happen in GitHub Actions; the server only **pulls images**.

**Where to host (free):**

| Option | Free resources | Verdict |
|---|---|---|
| **Oracle Cloud Always Free** (Ampere A1, ARM) | up to 4 CPU / 24 GB RAM, forever | **Best fit.** Plenty for C++ compiles and several sandboxes |
| AWS EC2 free tier / credits | small instance (1–2 GB RAM), time-limited | Works, but tight on memory |
| Vercel / Render / Railway / Fly free tiers | no Docker socket access | **Can't run this**: the judge must create containers |

### 1. Create the server (one time, in the Oracle console)

1. **Compute → Instances → Create instance**
   - Image: **Canonical Ubuntu 24.04** · Shape: **VM.Standard.A1.Flex**, 2 OCPU / 12 GB (Always Free)
   - Networking: new VCN + public subnet, **assign a public IPv4 address**
   - SSH keys: **Generate a key pair → download the private key**
   - **Show advanced options → Management → Initialization script → Paste cloud-init script**: paste
     [`deploy/server-setup.sh`](deploy/server-setup.sh) after editing its first two variables (`GITHUB_USER`, `BASIC_AUTH_PASSWORD`).
     It installs Docker, opens port 80, writes `/opt/correctcode/.env` with random secrets and sets up nightly DB backups.
2. **Open port 80**: instance → Subnet → Default Security List → **Add Ingress Rule**: source `0.0.0.0/0` (or just your IP `x.x.x.x/32`), TCP, port `80`.

> "Out of capacity"? Try another availability domain or retry later. Free ARM capacity is popular.

### 2. Connect GitHub to the server (one time)

In your repo: **Settings → Secrets and variables → Actions → New repository secret**

| Secret | Value |
|---|---|
| `DEPLOY_HOST` | the VM's public IP |
| `DEPLOY_SSH_KEY` | the full contents of the private key file you downloaded |
| `DEPLOY_USER` | *(optional)* defaults to `ubuntu` |

### 3. Ship it

Push to `main` (or **Actions → CI/CD → Run workflow**). The pipeline will lint, test, scan, publish multi-arch images to GHCR, then SSH in, download the new images, restart, and health-check the site. If the new version is unhealthy, the previous one is started again and the run is marked as failed. Test results, scan results and the deployment result are shown on the run's **Summary** page.
Open `http://<public-ip>` and sign in with the `BASIC_AUTH_USER` / `BASIC_AUTH_PASSWORD` from the server's `.env`.

Every later push redeploys automatically, tagged with the commit SHA. To go back by hand, re-run an older successful workflow run. The server keeps the last 3 versions.

Using your own server? Replace the pinned SSH host key in `.github/workflows/ci.yml` (step "Set up SSH") with the output of `ssh-keyscan -t ed25519 <public-ip>`.

### 4. HTTPS on the bare IP address (automatic)

Once `DOMAIN` and its certificate work, the deploy job also gets a certificate for the server's IP, if `DEPLOY_HOST` is an IPv4 address. IP certificates last only about 6 days; the daily renewal job from `server-setup.sh` renews them.

### What still lives on the server (and why)

| Thing | Why it can't be avoided |
|---|---|
| Docker engine + `/var/run/docker.sock` | the sandboxes *are* containers, so the server's Docker must create them |
| `/opt/correctcode/.env` | secrets should never be in git or in images |
| `pg_data` volume | the database; backed up nightly to `/opt/correctcode/backups` (last 7 days, on the same server) |
| `nginx_logs` volume | access logs; **not** backed up |

## Try to break it 🧪

Open the **Attack Lab** tab in the UI, or try these yourself:

| Attack | What happens |
|---|---|
| Fork bomb `while True: os.fork()` | `PidsLimit: 64` → `BlockingIOError` |
| Write to `/` | `Read-only file system` |
| Connect to `1.1.1.1` or `postgres` | `Network is unreachable` / DNS fails (no network at all) |
| `while True: pass` | killed at the time limit → **TLE** |
| Allocate RAM forever | memory cgroup kills it → **MLE** |
| Copy a binary into `/tmp` and exec it | `/tmp` is mounted `noexec` → `Permission denied` |
| `os.getuid()` | `1000` (not root) |

## Project layout

```
isolated-code-judge/
├── api/                  Go judge service (multi-stage → distroless)
│   ├── main.go           server, routes, config, healthcheck flag
│   ├── sandbox.go        container spec, limits, verdict logic
│   ├── launcher.go       the only code that talks to Docker; starts sandboxes, nothing else
│   ├── docker.go         the API's client for the launcher
│   ├── handlers.go       /api/run, /api/submit, /api/problems, ...
│   └── db.go             schema + seeded problems and tests
├── sandboxes/python/     runtime image for untrusted Python
├── sandboxes/cpp/        runtime image for untrusted C++ (g++)
├── nginx/                reverse proxy config, basic-auth script, prod Dockerfile
├── frontend/             UI (plain HTML/CSS/JS, no build step)
├── vector/               sidecar alert pipeline + Dockerfile
├── scripts/smoke-test.sh end-to-end tests
├── scripts/scan-images.sh, ci-summary.sh   Trivy scans + the CI report
├── deploy/server-setup.sh one-time server bootstrap (cloud-init)
├── deploy/release.sh     runs on the server: deploy, health check, rollback, cleanup
├── deploy/backup.sh      runs on the server: nightly database backup
├── .github/workflows/    CI/CD: lint → test → scan → publish → deploy
├── docker-compose.yml          dev (bind mounts)
├── docker-compose.prod.yml     prod override (baked images)
├── docker-compose.deploy.yml   server (pull-only from GHCR)
└── Makefile
```

## Adding a problem

Add an entry to `starterProblems()` in `api/db.go` with a unique `slug` and its test cases (`hidden: true` keeps a test secret), then:

```bash
docker compose up -d --build api
```
Problems are refreshed from this file every time the API starts: existing slugs are updated (their ids and submissions are kept).

## Known limitations / ideas for next steps

- **Sandboxes share the server's kernel.** A kernel bug could still let code escape. Next step: run them with gVisor (`runtime: runsc`).
- No user accounts yet. Ideas: login, leaderboards, a queue (Redis) for async judging.
- Kubernetes: move sandboxes to Jobs with NetworkPolicies and ResourceQuotas.

## License

[MIT](LICENSE) © 2026 Neil Negi
