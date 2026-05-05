# Repo Setup Design

**Date:** 2026-04-21  
**Goal:** Zero-friction clone-to-run experience for people who just want to use the PromQL Trainer.

## Context

The project is a Go web app that embeds a pre-built frontend via `//go:embed static`. The built JS bundle (`static/editor.bundle.js`) is already committed, so cloners only need Go installed — not Node.js.

## Target Audience

People who want to run the trainer. Not developers modifying the frontend or contributing code.

## Scope

Five changes, no new dependencies, no Docker:

| File | Action |
|------|--------|
| `setup.sh` | New — installs Go if missing |
| `README.md` | New — 3-step clone-to-run guide |
| `.gitignore` | New — excludes binary, node_modules, tsdb data dir |
| `build.sh` | Fix — remove hardcoded `/opt/homebrew/bin/go`, use `go` from PATH |
| `promql-trainer` binary | Remove from git — platform-specific, regenerable |

## `setup.sh` Behavior

1. Check if `go` is installed and version ≥ 1.21. If yes, skip.
2. If missing, detect OS:
   - macOS → install via Homebrew (install Homebrew first if also missing)
   - Linux (Debian/Ubuntu) → `sudo apt install golang-go`
   - Linux (other) → print link to golang.org/dl and exit cleanly
3. Verify install succeeded, print Go version.
4. Print: `✓ Ready. Run: go run .`

No side effects beyond Go installation.

## README Content

```
# PromQL Trainer

Interactive exercises for learning PromQL, powered by a real Prometheus engine.

## Quick Start

git clone <repo>
cd promql-trainer
./setup.sh
go run .

Then open http://localhost:8080

## Exercises

20 exercises across 4 difficulty levels: beginner → intermediate → advanced → expert.

## Rebuilding the frontend (optional)

Only needed if you modify files in frontend/:

cd frontend && npm install && npm run build
```

## `.gitignore` Entries

```
promql-trainer
frontend/node_modules/
```

Note: TSDB writes to `os.MkdirTemp` (system temp dir), so no project-level data directory needs ignoring.

## What Does Not Change

- `static/editor.bundle.js` stays committed (pre-built, no Node needed to run)
- `static/index.html` stays committed
- `exercises.json` stays committed
- `main.go`, `go.mod`, `go.sum` unchanged
