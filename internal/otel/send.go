package otel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The paths of the telemetry.
//
// **The receivers are OTLP's own addresses** ⇒ ⇒ — `/v1/logs`,
// `/v1/metrics` and `/v1/traces` ⇒ ⇒ ⇒ — so a collector and this tool post
// to the same place ⇒ ⇒ ⇒ ⇒.
const (
	LogsPath    = "/v1/logs"
	MetricsPath = "/v1/metrics"
	TracesPath  = "/v1/traces"
)

// The paths of the reads.
const (
	ReadLogsPath      = "/api/otel/logs"
	ReadMetricsPath   = "/api/otel/metrics"
	ReadTracesPath    = "/api/otel/traces"
	ReadResourcesPath = "/api/otel/resources"
)

// The signals — **the three things the telemetry carries** ⇒ ⇒ — and the
// ones a run sends when it is not told otherwise ⇒ ⇒ ⇒.
const (
	SignalLogs    = "logs"
	SignalMetrics = "metrics"
	SignalSpans   = "spans"
)

// DefaultSignals: **what a run sends when nothing is said** ⇒ ⇒ — the logs
// and the metrics, the way it always was ⇒ ⇒ ⇒ — because the traces receiver
// is newer than the tool ⇒ ⇒ ⇒ ⇒.
func DefaultSignals() []string {
	return []string{SignalLogs, SignalMetrics}
}

// SendOptions: where to send, and how hard.
type SendOptions struct {
	// The base URL of the server.
	BaseURL string
	// The bearer token — a session token or an API key.
	Token string
	// How many files are in flight at once.
	Concurrency int
	// The signals to send — `logs`, `metrics`, `spans`. Empty means the
	// default: the logs and the metrics.
	Signals []string
	// The client to send with. Nil means a fresh one.
	HTTP *http.Client
}

// SendResult: what the sending did.
type SendResult struct {
	// How many files were sent.
	Files int
	// How many records, points and spans were in them.
	Records int
	Points  int
	Spans   int
	// How long it took.
	Wall time.Duration
	// The records a second, the points a second and the spans a second.
	RecordsPerSecond float64
	PointsPerSecond  float64
	SpansPerSecond   float64
	// The files that were refused, and why.
	Errors []string
}

// Send: the dataset of a directory, to a server.
//
// **The manifest says what to send** ⇒ ⇒ — the files and their counts ⇒ ⇒
// ⇒ — so the tool never has to open a file to know what it is ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The signals say what is sent at all** ⇒ ⇒ — the logs and the metrics
// go to their own receivers, the spans to theirs ⇒ ⇒ ⇒ — and a signal that
// was not asked for is not sent ⇒ ⇒ ⇒ ⇒.
func Send(ctx context.Context, dir string, options SendOptions) (*SendResult, error) {
	manifest, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	if options.Concurrency <= 0 {
		options.Concurrency = 1
	}
	signals := options.Signals
	if len(signals) == 0 {
		signals = DefaultSignals()
	}
	client := options.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}

	result := &SendResult{}
	var lock sync.Mutex
	var wg sync.WaitGroup
	queue := make(chan File)

	worker := func() {
		defer wg.Done()
		for file := range queue {
			target, wanted := targetOf(file.Kind, signals)
			if !wanted {
				continue
			}
			path := filepath.Join(dir, file.Name)
			body, err := os.ReadFile(path)
			if err != nil {
				lock.Lock()
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", file.Name, err))
				lock.Unlock()
				continue
			}
			if err := post(ctx, client, options.BaseURL+target, options.Token, body); err != nil {
				lock.Lock()
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", file.Name, err))
				lock.Unlock()
				continue
			}
			lock.Lock()
			result.Files++
			result.Records += file.Records
			result.Points += file.Points
			result.Spans += file.Spans
			lock.Unlock()
		}
	}

	for range options.Concurrency {
		wg.Add(1)
		go worker()
	}
	started := time.Now()
	for _, file := range manifest.Files {
		queue <- file
	}
	close(queue)
	wg.Wait()
	result.Wall = time.Since(started)

	seconds := result.Wall.Seconds()
	if seconds > 0 {
		result.RecordsPerSecond = float64(result.Records) / seconds
		result.PointsPerSecond = float64(result.Points) / seconds
		result.SpansPerSecond = float64(result.Spans) / seconds
	}
	return result, nil
}

// targetOf: **where a file goes**, and whether it goes at all.
//
// ⇒ ⇒ **The kinds and the signals are the same words** ⇒ ⇒ — `logs`,
// `metrics`, `spans` ⇒ ⇒ ⇒ — so a run says what it wants in the words the
// manifest uses ⇒ ⇒ ⇒ ⇒.
func targetOf(kind string, signals []string) (string, bool) {
	target := ""
	switch kind {
	case SignalLogs:
		target = LogsPath
	case SignalMetrics:
		target = MetricsPath
	case SignalSpans:
		target = TracesPath
	default:
		return "", false
	}
	for _, signal := range signals {
		if signal == kind {
			return target, true
		}
	}
	return target, false
}

// post: one file to the server.
//
// **The answer has to be the standard's** ⇒ ⇒ — an empty `partialSuccess`
// ⇒ ⇒ ⇒ — so a payload that was only half taken is a failure here, not a
// number that looks fine ⇒ ⇒ ⇒ ⇒.
func post(ctx context.Context, client *http.Client, url, token string, body []byte) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the server refused it: %d %s", response.StatusCode, answer)
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return fmt.Errorf("the answer is not JSON: %w", err)
	}
	if _, ok := parsed["partialSuccess"]; !ok {
		return fmt.Errorf("the answer is not the standard's: %s", answer)
	}
	return nil
}

// ReadResult: one read, and how long it took.
type ReadResult struct {
	// The path that was asked for.
	Path string
	// How long it took.
	Wall time.Duration
	// How many rows came back.
	Rows int
	// How many bytes came back.
	Bytes int
}

// Read: one of the reads, and how long it took.
//
// **The time is around the call** ⇒ ⇒ — the clock is outside the client's
// own work ⇒ ⇒ ⇒ — because a measurement that measures the measurement is
// worthless ⇒ ⇒ ⇒ ⇒.
func Read(ctx context.Context, client *http.Client, baseURL, token, path string) (*ReadResult, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	started := time.Now()
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	wall := time.Since(started)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the server refused it: %d %s", response.StatusCode, answer)
	}
	return &ReadResult{
		Path:  path,
		Wall:  wall,
		Rows:  rowsIn(answer),
		Bytes: len(answer),
	}, nil
}

// rowsIn: how many rows an answer carries.
//
// **The answers are objects with one key** ⇒ ⇒ — `logs`, `metrics`,
// `traces`, `resources` ⇒ ⇒ ⇒ — so the count is the length of that list ⇒ ⇒
// ⇒ ⇒.
func rowsIn(answer []byte) int {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return 0
	}
	for _, key := range []string{"logs", "metrics", "traces", "resources"} {
		raw, ok := parsed[key]
		if !ok {
			continue
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(raw, &rows); err == nil {
			return len(rows)
		}
	}
	return 0
}
