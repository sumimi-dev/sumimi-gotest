package otel

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// The end of the range the tests use — **a fixed moment**, so the bytes
// are the same on every run ⇒ ⇒.
const testEnd int64 = 1794000000000000000

// testConfig: a small dataset, with the end pinned.
func testConfig() Config {
	return Config{
		Seed:     424242,
		Services: 5,
		Requests: 2000,
		Minutes:  60,
		End:      testEnd,
		Batch:    1500,
	}
}

// TestDeterminism: the same seed gives the same bytes.
//
// **The files are compared byte for byte** ⇒ ⇒ — not the structs, not the
// counts ⇒ ⇒ ⇒ — because the claim is about the bytes ⇒ ⇒ ⇒ ⇒.
func TestDeterminism(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()

	one, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the first dataset: %v", err)
	}
	if err := one.Write(first); err != nil {
		t.Fatalf("writing the first: %v", err)
	}
	two, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the second dataset: %v", err)
	}
	if err := two.Write(second); err != nil {
		t.Fatalf("writing the second: %v", err)
	}

	names := fileNames(t, first)
	if len(names) == 0 {
		t.Fatal("the dataset has no files")
	}
	for _, name := range names {
		left := read(t, filepath.Join(first, name))
		right := read(t, filepath.Join(second, name))
		if string(left) != string(right) {
			t.Errorf("%s is not the same on the two runs", name)
		}
	}
}

// TestDifferentSeed: another seed gives other bytes.
func TestDifferentSeed(t *testing.T) {
	first := t.TempDir()
	second := t.TempDir()

	one := testConfig()
	two := testConfig()
	two.Seed = one.Seed + 1

	dataset, err := Generate(one)
	if err != nil {
		t.Fatalf("the first dataset: %v", err)
	}
	if err := dataset.Write(first); err != nil {
		t.Fatalf("writing the first: %v", err)
	}
	dataset, err = Generate(two)
	if err != nil {
		t.Fatalf("the second dataset: %v", err)
	}
	if err := dataset.Write(second); err != nil {
		t.Fatalf("writing the second: %v", err)
	}

	names := fileNames(t, first)
	same := 0
	for _, name := range names {
		left := read(t, filepath.Join(first, name))
		right := read(t, filepath.Join(second, name))
		if string(left) == string(right) {
			same++
		}
	}
	if same == len(names) {
		t.Errorf("the two seeds gave the same %d files", len(names))
	}
}

// TestValidity: the files parse back into the structs, with the counts the
// manifest says.
func TestValidity(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	manifest, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("the manifest: %v", err)
	}
	if manifest.Totals.Requests != testConfig().Requests {
		t.Errorf("the manifest says %d requests, %d were asked for", manifest.Totals.Requests, testConfig().Requests)
	}
	if manifest.Totals.Files != len(manifest.Files) {
		t.Errorf("the manifest says %d files and lists %d", manifest.Totals.Files, len(manifest.Files))
	}
	if manifest.Totals.LogRecords == 0 {
		t.Error("the manifest says there are no log records")
	}
	if manifest.Totals.Spans == 0 {
		t.Error("the manifest says there are no spans")
	}

	logs := 0
	points := 0
	spans := 0
	for _, file := range manifest.Files {
		body := read(t, filepath.Join(dir, file.Name))
		switch file.Kind {
		case "logs":
			var request ExportLogsRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Fatalf("%s is not an OTLP logs request: %v", file.Name, err)
			}
			count := 0
			for _, group := range request.ResourceLogs {
				if group.Resource == nil {
					t.Errorf("%s has a group without a resource", file.Name)
				}
				for _, scope := range group.ScopeLogs {
					count += len(scope.LogRecords)
				}
			}
			if count != file.Records {
				t.Errorf("%s has %d records, the manifest says %d", file.Name, count, file.Records)
			}
			logs += count
		case "metrics":
			var request ExportMetricsRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Fatalf("%s is not an OTLP metrics request: %v", file.Name, err)
			}
			count := 0
			for _, group := range request.ResourceMetrics {
				if group.Resource == nil {
					t.Errorf("%s has a group without a resource", file.Name)
				}
				for _, scope := range group.ScopeMetrics {
					for _, metric := range scope.Metrics {
						count += metricPointCount(metric)
					}
				}
			}
			if count != file.Points {
				t.Errorf("%s has %d points, the manifest says %d", file.Name, count, file.Points)
			}
			points += count
		case "spans":
			var request ExportSpansRequest
			if err := json.Unmarshal(body, &request); err != nil {
				t.Fatalf("%s is not an OTLP traces request: %v", file.Name, err)
			}
			count := 0
			for _, group := range request.ResourceSpans {
				if group.Resource == nil {
					t.Errorf("%s has a group without a resource", file.Name)
				}
				for _, scope := range group.ScopeSpans {
					count += len(scope.Spans)
				}
			}
			if count != file.Spans {
				t.Errorf("%s has %d spans, the manifest says %d", file.Name, count, file.Spans)
			}
			spans += count
		default:
			t.Errorf("%s is of the unknown kind %q", file.Name, file.Kind)
		}
	}
	if logs != manifest.Totals.LogRecords {
		t.Errorf("the files have %d records, the manifest says %d", logs, manifest.Totals.LogRecords)
	}
	if points != manifest.Totals.MetricPoints {
		t.Errorf("the files have %d points, the manifest says %d", points, manifest.Totals.MetricPoints)
	}
	if spans != manifest.Totals.Spans {
		t.Errorf("the files have %d spans, the manifest says %d", spans, manifest.Totals.Spans)
	}
}

// TestMetricKinds: all five kinds the server knows are in the dataset.
func TestMetricKinds(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	kinds := map[string]bool{}
	for _, batch := range dataset.Metrics {
		for _, group := range batch.ResourceMetrics {
			for _, scope := range group.ScopeMetrics {
				for _, metric := range scope.Metrics {
					switch {
					case metric.Gauge != nil:
						kinds["gauge"] = true
					case metric.Sum != nil:
						kinds["sum"] = true
					case metric.Histogram != nil:
						kinds["histogram"] = true
					case metric.Exponential != nil:
						kinds["exponential_histogram"] = true
					case metric.Summary != nil:
						kinds["summary"] = true
					}
				}
			}
		}
	}
	for _, kind := range []string{"gauge", "sum", "histogram", "exponential_histogram", "summary"} {
		if !kinds[kind] {
			t.Errorf("the dataset has no %s", kind)
		}
	}
}

// TestResourceKinds: a resource carries attributes of all five kinds.
func TestResourceKinds(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	prefixes := []string{"service.", "host.", "container.", "cloud.", "process."}
	found := false
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			seen := map[string]bool{}
			for _, attribute := range group.Resource.Attributes {
				for _, prefix := range prefixes {
					if len(attribute.Key) > len(prefix) && attribute.Key[:len(prefix)] == prefix {
						seen[prefix] = true
					}
				}
			}
			if len(seen) == len(prefixes) {
				found = true
			}
		}
	}
	if !found {
		t.Error("no resource carries attributes of all five kinds")
	}
}

// TestStateAttributes: some records carry the bones and the skin.
func TestStateAttributes(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	withState := 0
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					keys := map[string]bool{}
					for _, attribute := range record.Attributes {
						keys[attribute.Key] = true
					}
					if keys["state"] && keys["state_from"] && keys["state_to"] && keys["comment"] {
						withState++
					}
				}
			}
		}
	}
	if withState == 0 {
		t.Error("no record carries state, state_from, state_to and comment")
	}
}

// TestBurst: the burst window has more failures than the windows around it.
func TestBurst(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	burst := dataset.Manifest.Burst
	if burst.Service == "" {
		t.Fatal("the manifest names no service for the burst")
	}

	// **The window is an eighth of the range** ⇒ ⇒ — so the window before it
	// and the window after it are the same width ⇒ ⇒ ⇒.
	span := int64(testConfig().Minutes) * 60 * 1_000_000_000
	width := burst.EndUnixNano - burst.StartUnixNano
	before := burst.StartUnixNano - width
	after := burst.EndUnixNano

	failures := map[string]int{}
	records := map[string]int{}
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			service := ""
			for _, attribute := range group.Resource.Attributes {
				if attribute.Key == "service.name" && attribute.Value != nil && attribute.Value.StringValue != nil {
					service = *attribute.Value.StringValue
				}
			}
			// **Only the service that broke is counted** ⇒ ⇒ — the others
			// fail at their ordinary rate in every window ⇒ ⇒ ⇒ — so the
			// comparison is the burst against itself, not against a
			// different fleet ⇒ ⇒ ⇒ ⇒.
			if service != burst.Service {
				continue
			}
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					moment, err := strconv.ParseInt(record.TimeUnixNano, 10, 64)
					if err != nil {
						t.Fatalf("the moment %q is not a number", record.TimeUnixNano)
					}
					window := ""
					switch {
					case moment >= burst.StartUnixNano && moment < burst.EndUnixNano:
						window = "burst"
					case moment >= before && moment < burst.StartUnixNano:
						window = "before"
					case moment >= after && moment < after+width:
						window = "after"
					}
					if window == "" {
						continue
					}
					records[window]++
					if record.SeverityText == "ERROR" {
						failures[window]++
					}
				}
			}
		}
	}
	if records["burst"] == 0 {
		t.Fatalf("the burst window has no records; the range is %d ns wide", span)
	}
	if failures["burst"] <= failures["before"] {
		t.Errorf("the burst window has %d failures and the window before it %d",
			failures["burst"], failures["before"])
	}
	if failures["burst"] <= failures["after"] {
		t.Errorf("the burst window has %d failures and the window after it %d",
			failures["burst"], failures["after"])
	}
}

// TestBurstService: the burst is where the manifest says it is.
func TestBurstService(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	burst := dataset.Manifest.Burst
	found := false
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			for _, attribute := range group.Resource.Attributes {
				if attribute.Key != "service.name" || attribute.Value == nil {
					continue
				}
				if attribute.Value.StringValue != nil && *attribute.Value.StringValue == burst.Service {
					found = true
				}
			}
		}
	}
	if !found {
		t.Errorf("no service is named %q", burst.Service)
	}
}

// TestTraceAndSpan: some records carry a trace and a span.
//
// **The ids are base64 on the wire** ⇒ ⇒ — the protobuf's own encoding of
// bytes ⇒ ⇒ ⇒ — and they decode to sixteen and eight bytes ⇒ ⇒ ⇒ ⇒.
func TestTraceAndSpan(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	withTrace := 0
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					if record.TraceID == "" || record.SpanID == "" {
						continue
					}
					withTrace++
					if len(record.TraceID) != 24 {
						t.Errorf("the trace id %q is not sixteen bytes of base64", record.TraceID)
					}
					if len(record.SpanID) != 12 {
						t.Errorf("the span id %q is not eight bytes of base64", record.SpanID)
					}
				}
			}
		}
	}
	if withTrace == 0 {
		t.Error("no record carries a trace and a span")
	}
}

// TestUserCardinality: the users are many, so the map grows.
func TestUserCardinality(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	users := map[string]bool{}
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					for _, attribute := range record.Attributes {
						if attribute.Key == "user.id" && attribute.Value != nil && attribute.Value.StringValue != nil {
							users[*attribute.Value.StringValue] = true
						}
					}
				}
			}
		}
	}
	if len(users) < 100 {
		t.Errorf("there are only %d distinct users", len(users))
	}
}

// fileNames: the names of the files of a dataset, sorted.
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading %s: %v", dir, err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

// read: the bytes of a file.
func read(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return body
}

// TestTheFilesFitTheServer: no file is bigger than the limit.
//
// **The server refuses a body that is too large** ⇒ ⇒ — measured: a 4.5 MB
// batch came back as 413 ⇒ ⇒ — so a dataset that is meant to be sent has to
// stay under the limit ⇒ ⇒ ⇒ ⇒.
func TestTheFilesFitTheServer(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}
	manifest, err := LoadManifest(dir)
	if err != nil {
		t.Fatalf("the manifest: %v", err)
	}
	limit := manifest.Params.MaxBytes
	for _, file := range manifest.Files {
		size := len(read(t, filepath.Join(dir, file.Name)))
		if size > limit {
			t.Errorf("%s is %d bytes, the limit is %d", file.Name, size, limit)
		}
	}
}

// TestASmallerLimitMakesSmallerFiles: the limit is a limit, not a number
// that is written down.
//
// ⇒ ⇒ **The same seed and the same records** ⇒ ⇒ — only the limit is
// different ⇒ ⇒ ⇒ — so the files are smaller, and the records are all
// still there ⇒ ⇒ ⇒ ⇒.
func TestASmallerLimitMakesSmallerFiles(t *testing.T) {
	big := testConfig()
	big.MaxBytes = 1_500_000
	small := big
	small.MaxBytes = 400_000

	one, err := Generate(big)
	if err != nil {
		t.Fatalf("the big dataset: %v", err)
	}
	two, err := Generate(small)
	if err != nil {
		t.Fatalf("the small dataset: %v", err)
	}
	if len(two.Logs) <= len(one.Logs) {
		t.Errorf("the small limit made %d files, the big one %d", len(two.Logs), len(one.Logs))
	}
	if one.Manifest.Totals.LogRecords != two.Manifest.Totals.LogRecords {
		t.Errorf("the records are %d and %d", one.Manifest.Totals.LogRecords, two.Manifest.Totals.LogRecords)
	}
	// ⇒ ⇒ **The spans are cut the same way** ⇒ ⇒ — the limit is the limit
	// ⇒ ⇒ ⇒ — and the spans are all still there ⇒ ⇒ ⇒ ⇒.
	if len(two.Spans) <= len(one.Spans) {
		t.Errorf("the small limit made %d span files, the big one %d", len(two.Spans), len(one.Spans))
	}
	if one.Manifest.Totals.Spans != two.Manifest.Totals.Spans {
		t.Errorf("the spans are %d and %d", one.Manifest.Totals.Spans, two.Manifest.Totals.Spans)
	}
}
