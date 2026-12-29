package otel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestSend: the dataset goes to the two receivers, and the answer is
// checked.
//
// **A fake server stands in for the real one** ⇒ ⇒ — it says what the real
// one says (`{"partialSuccess":{}}`) and counts what it was given ⇒ ⇒ ⇒ —
// so the sending is measured without a server to measure ⇒ ⇒ ⇒ ⇒.
func TestSend(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	var lock sync.Mutex
	logs := 0
	metrics := 0
	files := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 0)
		chunk := make([]byte, 32*1024)
		for {
			read, err := r.Body.Read(chunk)
			body = append(body, chunk[:read]...)
			if err != nil {
				break
			}
		}
		lock.Lock()
		files++
		switch r.URL.Path {
		case LogsPath:
			var request ExportLogsRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("the payload of %s is not an OTLP logs request: %v", r.URL.Path, err)
			}
			for _, group := range request.ResourceLogs {
				for _, scope := range group.ScopeLogs {
					logs += len(scope.LogRecords)
				}
			}
		case MetricsPath:
			var request ExportMetricsRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Errorf("the payload of %s is not an OTLP metrics request: %v", r.URL.Path, err)
			}
			for _, group := range request.ResourceMetrics {
				for _, scope := range group.ScopeMetrics {
					for _, metric := range scope.Metrics {
						metrics += metricPointCount(metric)
					}
				}
			}
		default:
			t.Errorf("the file went to %s", r.URL.Path)
		}
		lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"partialSuccess":{}}`))
	}))
	defer server.Close()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL:     server.URL,
		Token:       "test-token",
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("the sending had errors: %v", result.Errors)
	}
	if result.Files != files || files == 0 {
		t.Errorf("%d files were sent, the server saw %d", result.Files, files)
	}
	if logs != dataset.Manifest.Totals.LogRecords {
		t.Errorf("the server saw %d records, the manifest says %d", logs, dataset.Manifest.Totals.LogRecords)
	}
	if metrics != dataset.Manifest.Totals.MetricPoints {
		t.Errorf("the server saw %d points, the manifest says %d", metrics, dataset.Manifest.Totals.MetricPoints)
	}
}

// TestSendTheTraces: **the spans go to their own receiver** ⇒ ⇒ — the
// traces path, and only when the run asks for that signal ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The other signals stay quiet** ⇒ ⇒ — a run that asks for the traces
// does not send the logs again ⇒ ⇒ ⇒ ⇒.
func TestSendTheTraces(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	var lock sync.Mutex
	spans := 0
	files := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 0)
		chunk := make([]byte, 32*1024)
		for {
			read, err := r.Body.Read(chunk)
			body = append(body, chunk[:read]...)
			if err != nil {
				break
			}
		}
		lock.Lock()
		files++
		if r.URL.Path != TracesPath {
			t.Errorf("the file went to %s", r.URL.Path)
		}
		var request ExportSpansRequest
		if err := json.Unmarshal(body, &request); err != nil {
			t.Errorf("the payload of %s is not an OTLP traces request: %v", r.URL.Path, err)
		}
		for _, group := range request.ResourceSpans {
			for _, scope := range group.ScopeSpans {
				spans += len(scope.Spans)
			}
		}
		lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"partialSuccess":{}}`))
	}))
	defer server.Close()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL: server.URL,
		Token:   "test-token",
		Signals: []string{SignalSpans},
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("the sending had errors: %v", result.Errors)
	}
	if files == 0 {
		t.Fatal("no file was sent")
	}
	if spans != dataset.Manifest.Totals.Spans {
		t.Errorf("the server saw %d spans, the manifest says %d", spans, dataset.Manifest.Totals.Spans)
	}
	if result.Spans != dataset.Manifest.Totals.Spans {
		t.Errorf("the sending counted %d spans, the manifest says %d", result.Spans, dataset.Manifest.Totals.Spans)
	}
	if result.Records != 0 || result.Points != 0 {
		t.Errorf("the sending counted %d records and %d points, it should count none", result.Records, result.Points)
	}
}

// TestSendRefuses: an answer that is not the standard's is a failure.
//
// **The standard's answer is the empty `partialSuccess`** ⇒ ⇒ — so an
// answer without it means the server did not take the payload as it should
// ⇒ ⇒ ⇒ — and that has to be an error, not a quiet success ⇒ ⇒ ⇒ ⇒.
func TestSendRefuses(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer server.Close()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL: server.URL,
		Token:   "test-token",
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) == 0 {
		t.Error("the wrong answer was taken for a success")
	}
	if result.Files != 0 {
		t.Errorf("%d files were counted as sent", result.Files)
	}
}

// TestSendMissingFile: a file that is not there is an error, not a crash.
func TestSendMissingFile(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}
	if err := os.Remove(filepath.Join(dir, dataset.Manifest.Files[0].Name)); err != nil {
		t.Fatalf("removing the file: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"partialSuccess":{}}`))
	}))
	defer server.Close()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL: server.URL,
		Token:   "test-token",
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) != 1 {
		t.Errorf("there were %d errors, there should be one", len(result.Errors))
	}
}
