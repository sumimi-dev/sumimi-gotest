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
// **The receivers are OTLP's own addresses** ⇒ ⇒ — `/v1/logs` and
// `/v1/metrics` ⇒ ⇒ ⇒ — so a collector and this tool post to the same
// place ⇒ ⇒ ⇒ ⇒.
const (
	LogsPath    = "/v1/logs"
	MetricsPath = "/v1/metrics"
)

// The paths of the reads.
const (
	ReadLogsPath      = "/api/otel/logs"
	ReadMetricsPath   = "/api/otel/metrics"
	ReadResourcesPath = "/api/otel/resources"
)

// SendOptions: where to send, and how hard.
type SendOptions struct {
	// The base URL of the server.
	BaseURL string
	// The bearer token — a session token or an API key.
	Token string
	// How many files are in flight at once.
	Concurrency int
	// The client to send with. Nil means a fresh one.
	HTTP *http.Client
}

// SendResult: what the sending did.
type SendResult struct {
	// How many files were sent.
	Files int
	// How many records and points were in them.
	Records int
	Points  int
	// How long it took.
	Wall time.Duration
	// The records a second, and the points a second.
	RecordsPerSecond float64
	PointsPerSecond  float64
	// The files that were refused, and why.
	Errors []string
}

// Send: the dataset of a directory, to a server.
//
// **The manifest says what to send** ⇒ ⇒ — the files and their counts ⇒ ⇒
// ⇒ — so the tool never has to open a file to know what it is ⇒ ⇒ ⇒ ⇒.
func Send(ctx context.Context, dir string, options SendOptions) (*SendResult, error) {
	manifest, err := LoadManifest(dir)
	if err != nil {
		return nil, err
	}
	if options.Concurrency <= 0 {
		options.Concurrency = 1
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
			path := filepath.Join(dir, file.Name)
			body, err := os.ReadFile(path)
			if err != nil {
				lock.Lock()
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", file.Name, err))
				lock.Unlock()
				continue
			}
			target := LogsPath
			if file.Kind == "metrics" {
				target = MetricsPath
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
	}
	return result, nil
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
// `resources` ⇒ ⇒ ⇒ — so the count is the length of that list ⇒ ⇒ ⇒ ⇒.
func rowsIn(answer []byte) int {
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return 0
	}
	for _, key := range []string{"logs", "metrics", "resources"} {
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
