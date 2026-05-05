#!/bin/sh
set -e
cd "$(dirname "$0")"

echo "→ Building frontend..."
cd frontend && npm install --silent && npm run build
cd ..

echo "→ Building Go binary..."
go build -o promql-trainer .

echo "✓ Done. Run: ./promql-trainer"
