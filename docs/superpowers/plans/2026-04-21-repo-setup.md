# Repo Setup Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers-extended-cc:subagent-driven-development (recommended) or superpowers-extended-cc:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make the PromQL Trainer repo zero-friction to clone and run for anyone with Go installed.

**Architecture:** Five small, independent changes — a `.gitignore`, binary removal from git, a `build.sh` fix, a `setup.sh` install script, and a `README.md`. No new dependencies. Pre-built frontend assets stay committed so cloners never need Node.js.

**Tech Stack:** Go 1.21+, Bash (POSIX sh), Homebrew (macOS), apt (Linux)

**User Verification:** NO

---

### Task 0: Add `.gitignore`

**Goal:** Prevent the platform-specific binary and node_modules from being tracked by git.

**Files:**
- Create: `.gitignore`

**Acceptance Criteria:**
- [ ] `.gitignore` exists at repo root
- [ ] `git check-ignore promql-trainer` exits 0
- [ ] `git check-ignore frontend/node_modules` exits 0

**Verify:** `git check-ignore -v promql-trainer frontend/node_modules` → both lines printed

**Steps:**

- [ ] **Step 1: Create `.gitignore`**

```
promql-trainer
frontend/node_modules/
```

Write this to `.gitignore` at the repo root.

- [ ] **Step 2: Verify git respects it**

Run: `git check-ignore -v promql-trainer frontend/node_modules`
Expected output (both lines appear):
```
.gitignore:1:promql-trainer	promql-trainer
.gitignore:2:frontend/node_modules/	frontend/node_modules
```

- [ ] **Step 3: Commit**

```bash
git add .gitignore
git commit -m "chore: add .gitignore"
```

```json:metadata
{"files": [".gitignore"], "verifyCommand": "git check-ignore -v promql-trainer frontend/node_modules", "acceptanceCriteria": ["promql-trainer is ignored", "frontend/node_modules is ignored"], "requiresUserVerification": false}
```

---

### Task 1: Remove committed binary from git

**Goal:** Stop tracking the 25MB platform-specific `promql-trainer` binary in git history going forward.

**Files:**
- Modify: git index (untrack `promql-trainer`)

**Acceptance Criteria:**
- [ ] `git ls-files promql-trainer` produces no output
- [ ] The file still exists on disk (just untracked)

**Verify:** `git ls-files promql-trainer` → empty output

**Steps:**

- [ ] **Step 1: Untrack the binary without deleting it**

```bash
git rm --cached promql-trainer
```

Expected output: `rm 'promql-trainer'`

- [ ] **Step 2: Confirm file still exists on disk**

Run: `ls -lh promql-trainer`
Expected: file is present (not deleted)

- [ ] **Step 3: Confirm git no longer tracks it**

Run: `git ls-files promql-trainer`
Expected: no output

- [ ] **Step 4: Commit**

```bash
git commit -m "chore: remove platform-specific binary from tracking"
```

```json:metadata
{"files": [], "verifyCommand": "git ls-files promql-trainer", "acceptanceCriteria": ["promql-trainer no longer tracked by git", "file still exists on disk"], "requiresUserVerification": false}
```

---

### Task 2: Fix `build.sh`

**Goal:** Remove the hardcoded `/opt/homebrew/bin/go` path so `build.sh` works on any machine where `go` is in PATH.

**Files:**
- Modify: `build.sh`

**Acceptance Criteria:**
- [ ] `build.sh` no longer references `/opt/homebrew/bin/go`
- [ ] `go build` is invoked via PATH

**Verify:** `grep -c homebrew build.sh` → `0`

**Steps:**

- [ ] **Step 1: Replace the hardcoded go path**

Current line in `build.sh`:
```sh
/opt/homebrew/bin/go build -o promql-trainer .
```

Replace with:
```sh
go build -o promql-trainer .
```

- [ ] **Step 2: Verify no homebrew reference remains**

Run: `grep homebrew build.sh`
Expected: no output (exit code 1 is fine — means no match)

- [ ] **Step 3: Commit**

```bash
git add build.sh
git commit -m "fix: use go from PATH instead of hardcoded homebrew path"
```

```json:metadata
{"files": ["build.sh"], "verifyCommand": "grep -c homebrew build.sh", "acceptanceCriteria": ["no hardcoded /opt/homebrew/bin/go in build.sh"], "requiresUserVerification": false}
```

---

### Task 3: Write `setup.sh`

**Goal:** A script that installs Go 1.21+ if missing, with OS-appropriate install logic, then prints next steps.

**Files:**
- Create: `setup.sh`

**Acceptance Criteria:**
- [ ] Script is executable (`chmod +x`)
- [ ] If Go ≥ 1.21 is already installed, script prints "Go already installed" and exits 0
- [ ] On macOS without Go: installs via Homebrew (installs Homebrew first if missing)
- [ ] On Debian/Ubuntu without Go: prints `sudo apt-get install -y golang-go` instructions
- [ ] On unsupported OS without Go: prints golang.org/dl link and exits 1
- [ ] Final message is `✓ Ready. Run: go run .`

**Verify:** `bash -n setup.sh` → no syntax errors (exit 0)

**Steps:**

- [ ] **Step 1: Write `setup.sh`**

```sh
#!/usr/bin/env sh
set -e

MIN_MAJOR=1
MIN_MINOR=21

need_go() {
    if ! command -v go >/dev/null 2>&1; then
        return 0
    fi
    version=$(go version | sed 's/go version go\([0-9]*\.[0-9]*\).*/\1/')
    major=$(echo "$version" | cut -d. -f1)
    minor=$(echo "$version" | cut -d. -f2)
    if [ "$major" -gt "$MIN_MAJOR" ]; then return 1; fi
    if [ "$major" -eq "$MIN_MAJOR" ] && [ "$minor" -ge "$MIN_MINOR" ]; then return 1; fi
    return 0
}

install_go_macos() {
    echo "→ Installing Go via Homebrew..."
    if ! command -v brew >/dev/null 2>&1; then
        echo "→ Homebrew not found. Installing Homebrew first..."
        /bin/bash -c "$(curl -fsSL https://raw.githubusercontent.com/Homebrew/install/HEAD/install.sh)"
    fi
    brew install go
}

install_go_linux() {
    distro=""
    if [ -f /etc/os-release ]; then
        distro=$(. /etc/os-release && echo "$ID")
    fi
    case "$distro" in
        ubuntu|debian)
            echo "→ Installing Go via apt..."
            sudo apt-get update -qq
            sudo apt-get install -y golang-go
            ;;
        *)
            echo "Could not install Go automatically on this Linux distribution."
            echo "Please install Go 1.21+ from: https://golang.org/dl/"
            exit 1
            ;;
    esac
}

if need_go; then
    echo "→ Go 1.${MIN_MINOR}+ not found. Installing..."
    os=$(uname -s)
    case "$os" in
        Darwin) install_go_macos ;;
        Linux)  install_go_linux ;;
        *)
            echo "Unsupported OS: $os"
            echo "Please install Go 1.${MIN_MINOR}+ from: https://golang.org/dl/"
            exit 1
            ;;
    esac
else
    echo "✓ Go already installed: $(go version)"
fi

echo ""
echo "✓ Ready. Run: go run ."
```

- [ ] **Step 2: Make executable**

```bash
chmod +x setup.sh
```

- [ ] **Step 3: Check for syntax errors**

Run: `bash -n setup.sh`
Expected: no output, exit code 0

- [ ] **Step 4: Dry-run on current machine (Go already installed)**

Run: `./setup.sh`
Expected output includes:
```
✓ Go already installed: go version go1.xx ...
✓ Ready. Run: go run .
```

- [ ] **Step 5: Commit**

```bash
git add setup.sh
git commit -m "feat: add setup.sh to install Go if missing"
```

```json:metadata
{"files": ["setup.sh"], "verifyCommand": "bash -n setup.sh && ./setup.sh", "acceptanceCriteria": ["setup.sh is executable", "no syntax errors", "detects existing Go install correctly", "prints ready message"], "requiresUserVerification": false}
```

---

### Task 4: Write `README.md`

**Goal:** A short, accurate README so a newcomer knows exactly how to clone and run the trainer.

**Files:**
- Create: `README.md`

**Acceptance Criteria:**
- [ ] `README.md` exists at repo root
- [ ] Contains the 4-command quick start sequence
- [ ] Links to `http://localhost:8080`
- [ ] Mentions the frontend rebuild step for developers

**Verify:** `grep -c "go run \." README.md` → `1`

**Steps:**

- [ ] **Step 1: Write `README.md`**

```markdown
# PromQL Trainer

Interactive exercises for learning PromQL, powered by a real Prometheus engine.

## Quick Start

```sh
git clone <repo-url>
cd promql-trainer
./setup.sh
go run .
```

Then open **http://localhost:8080**

## Exercises

20 exercises across 4 difficulty levels: beginner → intermediate → advanced → expert.

## Rebuilding the frontend (optional)

Only needed if you modify files in `frontend/`:

```sh
cd frontend && npm install && npm run build
```
```

> Note: replace `<repo-url>` with the actual GitHub URL once the repo is pushed.

- [ ] **Step 2: Verify**

Run: `grep -c "go run \." README.md`
Expected: `1`

- [ ] **Step 3: Commit**

```bash
git add README.md
git commit -m "docs: add README with quick start"
```

```json:metadata
{"files": ["README.md"], "verifyCommand": "grep -c 'go run \\.' README.md", "acceptanceCriteria": ["README.md exists", "contains go run . quick start", "mentions localhost:8080"], "requiresUserVerification": false}
```
