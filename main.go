package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"math"
	"math/rand"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/prometheus/prometheus/model/labels"
	"github.com/prometheus/prometheus/promql"
	"github.com/prometheus/prometheus/promql/parser"
	"github.com/prometheus/prometheus/tsdb"
)

//go:embed static
var staticFiles embed.FS

// ── Types ─────────────────────────────────────────────────────────────────────

// SchemaEntry describes a metric relevant to an exercise.
type SchemaEntry struct {
	Name   string              `json:"name"`
	Type   string              `json:"type"` // "counter" or "gauge"
	Help   string              `json:"help"`
	Labels map[string][]string `json:"labels"` // label name → example values
}

// Step is one part of a guided multi-step lesson. When Steps is non-empty the
// client walks the learner through each step; only the final step's submit
// marks the exercise complete. A step without RefQuery is purely explanatory.
type Step struct {
	Title       string `json:"title"`
	Content     string `json:"content"`
	RefQuery    string `json:"refQuery,omitempty"`
	ValidMode   string `json:"validMode,omitempty"`
	Placeholder string `json:"placeholder,omitempty"`
}

type Exercise struct {
	ID          int           `json:"id"`
	Title       string        `json:"title"`
	Description string        `json:"description"`
	Difficulty  int           `json:"difficulty"` // 1=beginner … 4=hard
	Category    string        `json:"category"`
	Tags        []string      `json:"tags"`
	Hints       []string      `json:"hints"`
	Schema      []SchemaEntry `json:"schema"` // metrics you'll need for this exercise
	RefQuery    string        `json:"refQuery"`
	ValidMode   string        `json:"validMode"` // "labels", "scalar", "nonzero", "any"
	Steps       []Step        `json:"steps,omitempty"`
}

type SampleJSON struct {
	Metric map[string]string `json:"metric"`
	Value  float64           `json:"value"`
}

type QueryResponse struct {
	Type    string       `json:"type"`
	Samples []SampleJSON `json:"samples,omitempty"`
	Scalar  *float64     `json:"scalar,omitempty"`
	Error   string       `json:"error,omitempty"`
}

type SubmitResponse struct {
	Correct  bool         `json:"correct"`
	Feedback string       `json:"feedback"`
	Expected []SampleJSON `json:"expected,omitempty"`
	Got      []SampleJSON `json:"got,omitempty"`
}

// ── Exercise Loading ───────────────────────────────────────────────────────────

// loadExercises reads exercises.json from disk and sorts by difficulty then ID.
func loadExercises(path string) ([]Exercise, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	var exs []Exercise
	if err := json.Unmarshal(data, &exs); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	sort.SliceStable(exs, func(i, j int) bool {
		if exs[i].Difficulty != exs[j].Difficulty {
			return exs[i].Difficulty < exs[j].Difficulty
		}
		return exs[i].ID < exs[j].ID
	})
	return exs, nil
}

// ── Data Generation ───────────────────────────────────────────────────────────

type tsPoint struct {
	ls    labels.Labels
	ts    int64
	value float64
}

const (
	scrapeInterval = 15 * time.Second
	dataRange      = 2 * time.Hour
)

func generateData(now time.Time) []tsPoint {
	rng := rand.New(rand.NewSource(42))
	var points []tsPoint

	start := now.Add(-dataRange)
	numSamples := int(dataRange/scrapeInterval) + 1
	timestamps := make([]time.Time, numSamples)
	for i := range timestamps {
		timestamps[i] = start.Add(time.Duration(i) * scrapeInterval)
	}

	jitter := func() float64 { return 1 + (rng.Float64()-0.5)*0.1 }

	// addCounter: constant rate — used for CPU (fractions must sum to 1).
	addCounter := func(lbls labels.Labels, ratePerSec float64) {
		var value float64
		for _, t := range timestamps {
			value += ratePerSec * scrapeInterval.Seconds() * jitter()
			points = append(points, tsPoint{ls: lbls, ts: t.UnixMilli(), value: value})
		}
	}

	// addVarCounter: rate steps up 2 minutes ago (0.8× → 1.5×).
	// This makes rate([5m]) ≈ 1.08× base while rate([1m]) ≈ 1.5× base,
	// a ~39% difference — enough to catch wrong time windows.
	spike := now.Add(-2 * time.Minute)
	addVarCounter := func(lbls labels.Labels, ratePerSec float64) {
		var value float64
		for _, t := range timestamps {
			mult := 0.8
			if t.After(spike) {
				mult = 1.5
			}
			value += ratePerSec * mult * scrapeInterval.Seconds() * jitter()
			points = append(points, tsPoint{ls: lbls, ts: t.UnixMilli(), value: value})
		}
	}

	addGauge := func(lbls labels.Labels, base float64) {
		for _, t := range timestamps {
			noise := (rng.Float64() - 0.5) * 0.02 * base
			points = append(points, tsPoint{ls: lbls, ts: t.UnixMilli(), value: base + noise})
		}
	}

	// ── up ──────────────────────────────────────────────────────────────
	for _, kv := range [][]string{
		{"api-server", "api-1:8080"},
		{"api-server", "api-2:8080"},
		{"api-server", "api-3:8080"},
		{"frontend", "fe-1:3000"},
		{"frontend", "fe-2:3000"},
		{"database", "db-1:5432"},
	} {
		addGauge(labels.FromStrings("__name__", "up", "job", kv[0], "instance", kv[1]), 1.0)
	}

	// ── http_requests_total ──────────────────────────────────────────────
	type hReq struct{ job, inst, method, status, endpoint string; rps float64 }
	for _, h := range []hReq{
		{"api-server", "api-1:8080", "GET", "200", "/api/users", 10.0},
		{"api-server", "api-1:8080", "GET", "200", "/api/orders", 5.0},
		{"api-server", "api-1:8080", "POST", "200", "/api/orders", 2.0},
		{"api-server", "api-1:8080", "GET", "500", "/api/users", 0.3},
		{"api-server", "api-1:8080", "POST", "500", "/api/orders", 0.5},
		{"api-server", "api-1:8080", "GET", "404", "/api/products", 0.1},
		{"api-server", "api-2:8080", "GET", "200", "/api/users", 8.0},
		{"api-server", "api-2:8080", "GET", "200", "/api/orders", 6.0},
		{"api-server", "api-2:8080", "POST", "200", "/api/users", 1.5},
		{"api-server", "api-2:8080", "GET", "500", "/api/users", 0.8},
		{"api-server", "api-2:8080", "POST", "500", "/api/orders", 0.6},
		{"api-server", "api-3:8080", "GET", "200", "/api/users", 12.0},
		{"api-server", "api-3:8080", "GET", "200", "/api/products", 4.0},
		{"api-server", "api-3:8080", "DELETE", "200", "/api/users", 0.5},
		{"api-server", "api-3:8080", "GET", "500", "/api/products", 0.2},
		{"frontend", "fe-1:3000", "GET", "200", "/", 20.0},
		{"frontend", "fe-1:3000", "GET", "404", "/missing", 0.5},
		{"frontend", "fe-2:3000", "GET", "200", "/", 15.0},
		{"frontend", "fe-2:3000", "GET", "404", "/missing", 0.3},
	} {
		addVarCounter(labels.FromStrings(
			"__name__", "http_requests_total",
			"job", h.job, "instance", h.inst,
			"method", h.method, "status", h.status, "endpoint", h.endpoint,
		), h.rps)
	}

	// ── histogram ────────────────────────────────────────────────────────
	buckets := []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5}
	type hHist struct{ job, inst, endpoint string; p50, p95, rps float64 }
	for _, h := range []hHist{
		{"api-server", "api-1:8080", "/api/users", 0.05, 0.20, 10.0},
		{"api-server", "api-1:8080", "/api/orders", 0.10, 0.50, 7.0},
		{"api-server", "api-2:8080", "/api/users", 0.08, 0.30, 9.5},
		{"api-server", "api-2:8080", "/api/orders", 0.15, 0.80, 6.5},
		{"api-server", "api-3:8080", "/api/users", 0.03, 0.10, 12.5},
		{"api-server", "api-3:8080", "/api/products", 0.05, 0.15, 4.2},
		{"frontend", "fe-1:3000", "/", 0.02, 0.08, 20.5},
		{"frontend", "fe-2:3000", "/", 0.025, 0.10, 15.3},
	} {
		base := labels.FromStrings("job", h.job, "instance", h.inst, "endpoint", h.endpoint)
		avgLat := (h.p50 + h.p95) / 2
		addVarCounter(labels.NewBuilder(base).Set("__name__", "http_request_duration_seconds_sum").Labels(), h.rps*avgLat)
		addVarCounter(labels.NewBuilder(base).Set("__name__", "http_request_duration_seconds_count").Labels(), h.rps)
		for _, le := range buckets {
			frac := logNormalCDF(le, h.p50, h.p95)
			addVarCounter(labels.NewBuilder(base).
				Set("__name__", "http_request_duration_seconds_bucket").
				Set("le", strconv.FormatFloat(le, 'f', -1, 64)).Labels(),
				h.rps*frac)
		}
		addVarCounter(labels.NewBuilder(base).
			Set("__name__", "http_request_duration_seconds_bucket").
			Set("le", "+Inf").Labels(),
			h.rps)
	}

	// ── node_cpu_seconds_total ────────────────────────────────────────────
	type cpuCfg struct{ inst string; idle, user, sys, iowait float64 }
	for _, n := range []cpuCfg{
		{"api-1:9100", 0.70, 0.20, 0.07, 0.03},
		{"api-2:9100", 0.55, 0.30, 0.10, 0.05},
		{"api-3:9100", 0.80, 0.12, 0.05, 0.03},
		{"fe-1:9100", 0.75, 0.15, 0.06, 0.04},
		{"fe-2:9100", 0.82, 0.10, 0.05, 0.03},
		{"db-1:9100", 0.30, 0.40, 0.15, 0.15},
	} {
		fracs := map[string]float64{"idle": n.idle, "user": n.user, "system": n.sys, "iowait": n.iowait}
		for _, cpu := range []string{"0", "1", "2", "3"} {
			for mode, frac := range fracs {
				addCounter(labels.FromStrings(
					"__name__", "node_cpu_seconds_total",
					"instance", n.inst, "cpu", cpu, "mode", mode,
				), frac)
			}
		}
	}

	// ── node_memory_bytes ─────────────────────────────────────────────────
	gb := func(n float64) float64 { return n * 1024 * 1024 * 1024 }
	type memCfg struct{ inst string; total, free float64 }
	for _, m := range []memCfg{
		{"api-1:9100", gb(16), gb(8)},
		{"api-2:9100", gb(16), gb(4)},
		{"api-3:9100", gb(16), gb(14)},
		{"fe-1:9100", gb(8), gb(6)},
		{"fe-2:9100", gb(8), gb(7.5)},
		{"db-1:9100", gb(32), gb(5)},
	} {
		addGauge(labels.FromStrings("__name__", "node_memory_bytes", "instance", m.inst, "type", "total"), m.total)
		addGauge(labels.FromStrings("__name__", "node_memory_bytes", "instance", m.inst, "type", "free"), m.free)
	}

	return points
}

func logNormalCDF(x, p50, p95 float64) float64 {
	if x <= 0 {
		return 0
	}
	mu := math.Log(p50)
	sigma := (math.Log(p95) - math.Log(p50)) / 1.645
	if sigma <= 0 {
		sigma = 0.5
	}
	z := (math.Log(x) - mu) / sigma
	return 0.5 * (1 + math.Erf(z/math.Sqrt2))
}

// resolveExercisesPath returns the path to exercises.json.
// It checks next to the executable first, then falls back to the working directory.
func resolveExercisesPath() string {
	if exe, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(exe), "exercises.json")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return "exercises.json"
}

// ── Server ────────────────────────────────────────────────────────────────────

type Server struct {
	engine       *promql.Engine
	db           *tsdb.DB
	now          time.Time
	tempDir      string
	exercisePath string
	exercises    []Exercise
	exMu         sync.RWMutex
}

func NewServer() (*Server, error) {
	tmpDir, err := os.MkdirTemp("", "promql-trainer-*")
	if err != nil {
		return nil, fmt.Errorf("create temp dir: %w", err)
	}

	db, err := tsdb.Open(tmpDir, nil, nil, tsdb.DefaultOptions(), nil)
	if err != nil {
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("open tsdb: %w", err)
	}

	now := time.Now()
	points := generateData(now)

	app := db.Appender(context.Background())
	for _, p := range points {
		if _, err := app.Append(0, p.ls, p.ts, p.value); err != nil {
			log.Printf("warn: append failed: %v", err)
		}
	}
	if err := app.Commit(); err != nil {
		db.Close()
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("commit: %w", err)
	}

	engine := promql.NewEngine(promql.EngineOpts{
		MaxSamples:           50_000_000,
		Timeout:              30 * time.Second,
		EnableAtModifier:     true,
		EnableNegativeOffset: true,
	})

	log.Printf("Ingested %d data points across %d time series", len(points), countUnique(points))

	exPath := resolveExercisesPath()
	exs, err := loadExercises(exPath)
	if err != nil {
		db.Close()
		os.RemoveAll(tmpDir)
		return nil, fmt.Errorf("load exercises: %w", err)
	}
	log.Printf("Loaded %d exercises from %s", len(exs), exPath)

	return &Server{engine: engine, db: db, now: now, tempDir: tmpDir, exercisePath: exPath, exercises: exs}, nil
}

func countUnique(pts []tsPoint) int {
	seen := map[string]struct{}{}
	for _, p := range pts {
		seen[p.ls.String()] = struct{}{}
	}
	return len(seen)
}

func (s *Server) Close() {
	s.db.Close()
	os.RemoveAll(s.tempDir)
}

// ── Query Evaluation ──────────────────────────────────────────────────────────

func (s *Server) evalQuery(query string) QueryResponse {
	ctx := context.Background()
	q, err := s.engine.NewInstantQuery(ctx, s.db, nil, query, s.now)
	if err != nil {
		return QueryResponse{Error: err.Error()}
	}
	defer q.Close()
	res := q.Exec(ctx)
	if res.Err != nil {
		return QueryResponse{Error: res.Err.Error()}
	}
	return valueToResponse(res.Value)
}

func valueToResponse(v parser.Value) QueryResponse {
	switch val := v.(type) {
	case promql.Vector:
		samps := make([]SampleJSON, 0, len(val))
		for _, s := range val {
			m := labelsToMap(s.Metric)
			samps = append(samps, SampleJSON{Metric: m, Value: s.F})
		}
		sortSamples(samps)
		return QueryResponse{Type: "vector", Samples: samps}

	case promql.Scalar:
		f := val.V
		return QueryResponse{Type: "scalar", Scalar: &f}

	case promql.Matrix:
		samps := make([]SampleJSON, 0, len(val))
		for _, series := range val {
			if len(series.Floats) == 0 {
				continue
			}
			m := labelsToMap(series.Metric)
			last := series.Floats[len(series.Floats)-1]
			samps = append(samps, SampleJSON{Metric: m, Value: last.F})
		}
		sortSamples(samps)
		return QueryResponse{Type: "matrix", Samples: samps}

	default:
		return QueryResponse{Type: "unknown"}
	}
}

func labelsToMap(ls labels.Labels) map[string]string {
	m := make(map[string]string, ls.Len())
	ls.Range(func(l labels.Label) { m[l.Name] = l.Value })
	return m
}

func sortSamples(samps []SampleJSON) {
	sort.Slice(samps, func(i, j int) bool {
		return metricKey(samps[i].Metric) < metricKey(samps[j].Metric)
	})
}

func metricKey(m map[string]string) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		sb.WriteString(k)
		sb.WriteByte('=')
		sb.WriteString(m[k])
		sb.WriteByte(',')
	}
	return sb.String()
}

// ── Comparison ────────────────────────────────────────────────────────────────

// samplesByKey indexes samples by their label fingerprint (excluding __name__).
func samplesByKey(samps []SampleJSON) map[string]float64 {
	m := make(map[string]float64, len(samps))
	for _, s := range samps {
		stripped := make(map[string]string, len(s.Metric))
		for k, v := range s.Metric {
			if k != "__name__" {
				stripped[k] = v
			}
		}
		m[metricKey(stripped)] = s.Value
	}
	return m
}

// labelKeys returns sorted label fingerprints for a set of samples.
func labelKeys(samps []SampleJSON) []string {
	keys := make([]string, len(samps))
	for i, s := range samps {
		stripped := make(map[string]string, len(s.Metric))
		for k, v := range s.Metric {
			if k != "__name__" {
				stripped[k] = v
			}
		}
		keys[i] = metricKey(stripped)
	}
	sort.Strings(keys)
	return keys
}

func withinTol(a, b, tol float64) bool {
	if b == 0 {
		return math.Abs(a) < 1e-9
	}
	return math.Abs(a-b)/math.Abs(b) <= tol
}

// pctDiff returns the % difference between a and b relative to b.
func pctDiff(a, b float64) float64 {
	if b == 0 {
		if a == 0 {
			return 0
		}
		return math.Inf(1)
	}
	return math.Abs(a-b) / math.Abs(b) * 100
}

func compare(got, exp QueryResponse, mode string) (bool, string) {
	if got.Error != "" {
		return false, "Query error: " + got.Error
	}

	switch mode {

	// "labels+values": right series AND values within 10%.
	// Used for most exercises — catches querying raw counters, wrong functions, wrong windows.
	case "labels":
		gk := labelKeys(got.Samples)
		ek := labelKeys(exp.Samples)
		if len(gk) == 0 && len(ek) == 0 {
			return true, "Correct!"
		}
		if len(gk) != len(ek) {
			return false, fmt.Sprintf("Wrong number of series: expected %d, got %d.\nCheck your filters and grouping.", len(ek), len(gk))
		}
		for i := range gk {
			if gk[i] != ek[i] {
				return false, fmt.Sprintf("Wrong label set on series %d.\n  Expected: {%s}\n  Got:      {%s}", i+1, ek[i], gk[i])
			}
		}
		// Labels match — now check values.
		gotByKey := samplesByKey(got.Samples)
		expByKey := samplesByKey(exp.Samples)
		var mismatches []string
		for key, ev := range expByKey {
			gv := gotByKey[key]
			if !withinTol(gv, ev, 0.10) {
				diff := pctDiff(gv, ev)
				mismatches = append(mismatches, fmt.Sprintf("  {%s}\n    expected ≈%.4g, got %.4g (%.0f%% off)", key, ev, gv, diff))
			}
		}
		if len(mismatches) > 0 {
			sort.Strings(mismatches)
			msg := fmt.Sprintf("Labels match but values are wrong (%d/%d series):\n", len(mismatches), len(expByKey))
			for _, m := range mismatches {
				msg += m + "\n"
			}
			msg += "Tip: are you applying the right function (rate, avg, sum…) and time window?"
			return false, strings.TrimSpace(msg)
		}
		return true, "Correct! Labels and values both match."

	// "scalar": single value within 10%.
	case "scalar":
		var gv, ev float64
		var gok, eok bool
		if got.Scalar != nil {
			gv, gok = *got.Scalar, true
		} else if len(got.Samples) == 1 {
			gv, gok = got.Samples[0].Value, true
		}
		if exp.Scalar != nil {
			ev, eok = *exp.Scalar, true
		} else if len(exp.Samples) == 1 {
			ev, eok = exp.Samples[0].Value, true
		}
		if !eok {
			return false, "Internal: reference produced no scalar."
		}
		if !gok {
			return false, fmt.Sprintf("Expected a single value (≈%.4g) but got %d series.\nTry wrapping with sum() to collapse to one number.", ev, len(got.Samples))
		}
		if withinTol(gv, ev, 0.05) {
			return true, fmt.Sprintf("Correct! Value: %.4g", gv)
		}
		diff := pctDiff(gv, ev)
		return false, fmt.Sprintf("Value is %.0f%% off.\n  Expected ≈%.4g\n  Got       %.4g\nMake sure you're using the exact metric, function, and [5m] window specified.", diff, ev, gv)

	// "nonzero": right series, non-zero values, and within 2× of expected.
	// Used for rate/increase exercises where the window is flexible.
	case "nonzero":
		if len(got.Samples) == 0 {
			return false, "No results returned. Check your metric name and time range."
		}
		gk := labelKeys(got.Samples)
		ek := labelKeys(exp.Samples)
		if len(gk) != len(ek) {
			return false, fmt.Sprintf("Expected %d series, got %d.\nCheck your metric name and filters.", len(ek), len(gk))
		}
		for i := range gk {
			if gk[i] != ek[i] {
				return false, fmt.Sprintf("Wrong label set on series %d.\n  Expected: {%s}\n  Got:      {%s}", i+1, ek[i], gk[i])
			}
		}
		// Check non-zero and not wildly off (within 5× to allow different windows,
		// but catch e.g. raw counter values which are thousands of times larger).
		gotByKey := samplesByKey(got.Samples)
		expByKey := samplesByKey(exp.Samples)
		for key, ev := range expByKey {
			gv := gotByKey[key]
			if gv == 0 {
				return false, fmt.Sprintf("Series {%s} has value 0.\nFor counters use rate() or increase(), not the raw metric.", key)
			}
			if !withinTol(gv, ev, 4.0) { // allow 5× difference for window flexibility
				diff := pctDiff(gv, ev)
				return false, fmt.Sprintf("Series {%s} value is %.0f%% off (expected ≈%.4g, got %.4g).\nAre you querying the right metric and using rate() or increase()?", key, diff, ev, gv)
			}
		}
		return true, "Correct!"

	default:
		if len(got.Samples) > 0 || got.Scalar != nil {
			return true, "Correct!"
		}
		return false, "Query returned no results."
	}
}

// ── HTTP Handlers ─────────────────────────────────────────────────────────────

func (s *Server) handleExercises(w http.ResponseWriter, r *http.Request) {
	// Strip refQuery and validMode — those are server-side only.
	type stepClient struct {
		Title       string `json:"title"`
		Content     string `json:"content"`
		Placeholder string `json:"placeholder,omitempty"`
		HasCheck    bool   `json:"hasCheck"` // true if this step has a refQuery to validate against
	}
	type exerciseClient struct {
		ID          int           `json:"id"`
		Title       string        `json:"title"`
		Description string        `json:"description"`
		Difficulty  int           `json:"difficulty"`
		Category    string        `json:"category"`
		Tags        []string      `json:"tags"`
		Hints       []string      `json:"hints"`
		Schema      []SchemaEntry `json:"schema"`
		Steps       []stepClient  `json:"steps,omitempty"`
	}
	s.exMu.RLock()
	out := make([]exerciseClient, len(s.exercises))
	for i, ex := range s.exercises {
		var steps []stepClient
		if len(ex.Steps) > 0 {
			steps = make([]stepClient, len(ex.Steps))
			for j, st := range ex.Steps {
				steps[j] = stepClient{
					Title:       st.Title,
					Content:     st.Content,
					Placeholder: st.Placeholder,
					HasCheck:    strings.TrimSpace(st.RefQuery) != "",
				}
			}
		}
		out[i] = exerciseClient{
			ID: ex.ID, Title: ex.Title, Description: ex.Description,
			Difficulty: ex.Difficulty, Category: ex.Category,
			Tags: ex.Tags, Hints: ex.Hints, Schema: ex.Schema,
			Steps: steps,
		}
	}
	s.exMu.RUnlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(out)
}

func (s *Server) handleReload(w http.ResponseWriter, r *http.Request) {
	exs, err := loadExercises(s.exercisePath)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.exMu.Lock()
	s.exercises = exs
	s.exMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]interface{}{"loaded": len(exs)})
	log.Printf("Reloaded %d exercises from %s", len(exs), s.exercisePath)
}

func (s *Server) handleQuery(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	result := s.evalQuery(strings.TrimSpace(req.Query))
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (s *Server) handleSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query      string `json:"query"`
		ExerciseID int    `json:"exerciseId"`
		StepIndex  *int   `json:"stepIndex,omitempty"` // if set, validate against that step instead of the top-level refQuery
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	s.exMu.RLock()
	var found Exercise
	var exFound bool
	for _, e := range s.exercises {
		if e.ID == req.ExerciseID {
			found = e
			exFound = true
			break
		}
	}
	s.exMu.RUnlock()
	if !exFound {
		http.Error(w, "exercise not found", 404)
		return
	}

	// Pick the reference query. If stepIndex is provided and in range,
	// validate against that step's refQuery (using that step's validMode).
	refQuery := found.RefQuery
	validMode := found.ValidMode
	if req.StepIndex != nil {
		idx := *req.StepIndex
		if idx < 0 || idx >= len(found.Steps) {
			http.Error(w, "step index out of range", 400)
			return
		}
		step := found.Steps[idx]
		if strings.TrimSpace(step.RefQuery) == "" {
			http.Error(w, "step has no check query", 400)
			return
		}
		refQuery = step.RefQuery
		if strings.TrimSpace(step.ValidMode) != "" {
			validMode = step.ValidMode
		}
	}

	got := s.evalQuery(strings.TrimSpace(req.Query))
	expected := s.evalQuery(refQuery)

	ok, feedback := compare(got, expected, validMode)
	resp := SubmitResponse{
		Correct:  ok,
		Feedback: feedback,
		Expected: expected.Samples,
		Got:      got.Samples,
	}
	if expected.Scalar != nil {
		v := *expected.Scalar
		resp.Expected = []SampleJSON{{Metric: map[string]string{}, Value: v}}
	}
	if got.Scalar != nil {
		v := *got.Scalar
		resp.Got = []SampleJSON{{Metric: map[string]string{}, Value: v}}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
}

func (s *Server) handleSchema(w http.ResponseWriter, r *http.Request) {
	schema := map[string]interface{}{
		"evalTime": s.now.Format(time.RFC3339),
		"metrics": []map[string]interface{}{
			{"name": "up", "type": "gauge", "labels": []string{"job", "instance"}, "help": "1 = target up, 0 = down"},
			{"name": "http_requests_total", "type": "counter", "labels": []string{"job", "instance", "method", "status", "endpoint"}, "help": "Total HTTP requests"},
			{"name": "http_request_duration_seconds_sum", "type": "counter", "labels": []string{"job", "instance", "endpoint"}, "help": "Histogram sum"},
			{"name": "http_request_duration_seconds_count", "type": "counter", "labels": []string{"job", "instance", "endpoint"}, "help": "Histogram count"},
			{"name": "http_request_duration_seconds_bucket", "type": "counter", "labels": []string{"job", "instance", "endpoint", "le"}, "help": "Histogram buckets"},
			{"name": "node_cpu_seconds_total", "type": "counter", "labels": []string{"instance", "cpu", "mode"}, "help": "CPU time by mode (idle/user/system/iowait)"},
			{"name": "node_memory_bytes", "type": "gauge", "labels": []string{"instance", "type"}, "help": "Memory bytes (type=total|free)"},
		},
		"labelValues": map[string]interface{}{
			"job":      []string{"api-server", "frontend", "database"},
			"instance": []string{"api-1:8080", "api-2:8080", "api-3:8080", "fe-1:3000", "fe-2:3000", "db-1:5432", "api-1:9100", "api-2:9100", "api-3:9100", "fe-1:9100", "fe-2:9100", "db-1:9100"},
			"status":   []string{"200", "404", "500"},
			"method":   []string{"GET", "POST", "PUT", "DELETE"},
			"endpoint": []string{"/api/users", "/api/orders", "/api/products", "/"},
			"mode":     []string{"idle", "user", "system", "iowait"},
			"cpu":      []string{"0", "1", "2", "3"},
			"type":     []string{"total", "free"},
		},
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(schema)
}

// ── Main ──────────────────────────────────────────────────────────────────────

// ── Prometheus-compatible API (for CodeMirror autocomplete) ───────────────────

// allLabelValues is the authoritative set of label values for autocomplete.
var allLabelValues = map[string][]string{
	"__name__": {
		"up",
		"http_requests_total",
		"http_request_duration_seconds_sum",
		"http_request_duration_seconds_count",
		"http_request_duration_seconds_bucket",
		"node_cpu_seconds_total",
		"node_memory_bytes",
	},
	"job":      {"api-server", "frontend", "database"},
	"instance": {"api-1:8080", "api-2:8080", "api-3:8080", "fe-1:3000", "fe-2:3000", "db-1:5432", "api-1:9100", "api-2:9100", "api-3:9100", "fe-1:9100", "fe-2:9100", "db-1:9100"},
	"method":   {"GET", "POST", "DELETE"},
	"status":   {"200", "404", "500"},
	"endpoint": {"/api/users", "/api/orders", "/api/products", "/"},
	"mode":     {"idle", "user", "system", "iowait"},
	"cpu":      {"0", "1", "2", "3"},
	"type":     {"total", "free"},
	"le":       {"0.005", "0.01", "0.025", "0.05", "0.1", "0.25", "0.5", "1", "2.5", "5", "+Inf"},
}

func writeV1JSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Access-Control-Allow-Origin", "*")
	json.NewEncoder(w).Encode(map[string]interface{}{
		"status": "success",
		"data":   data,
	})
}

// GET /api/v1/labels — returns all label names.
func (s *Server) handleV1Labels(w http.ResponseWriter, r *http.Request) {
	names := make([]string, 0, len(allLabelValues))
	for k := range allLabelValues {
		names = append(names, k)
	}
	sort.Strings(names)
	writeV1JSON(w, names)
}

// GET /api/v1/label/{name}/values — returns values for a specific label.
func (s *Server) handleV1LabelValues(w http.ResponseWriter, r *http.Request) {
	// URL: /api/v1/label/{name}/values
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/label/")
	name := strings.TrimSuffix(path, "/values")
	values, ok := allLabelValues[name]
	if !ok {
		writeV1JSON(w, []string{})
		return
	}
	writeV1JSON(w, values)
}

// GET /api/v1/metadata — returns metric type and help text.
func (s *Server) handleV1Metadata(w http.ResponseWriter, r *http.Request) {
	type metaEntry struct {
		Type string `json:"type"`
		Help string `json:"help"`
	}
	metadata := map[string][]metaEntry{
		"up":                                    {{Type: "gauge", Help: "1 = target up, 0 = target down"}},
		"http_requests_total":                   {{Type: "counter", Help: "Total HTTP requests received"}},
		"http_request_duration_seconds_sum":     {{Type: "counter", Help: "Histogram: total seconds serving requests"}},
		"http_request_duration_seconds_count":   {{Type: "counter", Help: "Histogram: total requests observed"}},
		"http_request_duration_seconds_bucket":  {{Type: "counter", Help: "Histogram: request count per latency bucket (le = upper bound in seconds)"}},
		"node_cpu_seconds_total":                {{Type: "counter", Help: "Seconds each CPU spent in each mode (idle/user/system/iowait)"}},
		"node_memory_bytes":                     {{Type: "gauge", Help: "Memory in bytes. type=total is total RAM, type=free is available RAM"}},
	}
	writeV1JSON(w, metadata)
}

func main() {
	srv, err := NewServer()
	if err != nil {
		log.Fatal(err)
	}
	defer srv.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("/api/exercises", srv.handleExercises)
	mux.HandleFunc("/api/reload", srv.handleReload)
	mux.HandleFunc("/api/query", srv.handleQuery)
	mux.HandleFunc("/api/submit", srv.handleSubmit)
	mux.HandleFunc("/api/schema", srv.handleSchema)

	// Prometheus-compatible API — used by the CodeMirror PromQL extension for autocomplete.
	mux.HandleFunc("/api/v1/labels", srv.handleV1Labels)
	mux.HandleFunc("/api/v1/metadata", srv.handleV1Metadata)
	// Catch-all for /api/v1/label/{name}/values
	mux.HandleFunc("/api/v1/label/", srv.handleV1LabelValues)

	sub, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatal(err)
	}
	mux.Handle("/", http.FileServer(http.FS(sub)))

	const port = "8080"
	log.Printf("PromQL Trainer → http://localhost:%s", port)

	httpSrv := &http.Server{Addr: ":" + port, Handler: mux}
	go func() {
		sig := make(chan os.Signal, 1)
		signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
		<-sig
		log.Println("Shutting down…")
		httpSrv.Shutdown(context.Background())
	}()
	if err := httpSrv.ListenAndServe(); err != http.ErrServerClosed {
		log.Fatal(err)
	}
}
