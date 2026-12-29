package otel

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"testing"
)

// A span, flattened — **the span, the service it belongs to, and its
// attributes as text**.
type flatSpan struct {
	service string
	trace   string
	id      string
	parent  string
	kind    int
	name    string
	start   int64
	end     int64
	status  int
	strings map[string]string
	numbers map[string]int64
}

// flattenSpans: **every span of the dataset**, flattened.
func flattenSpans(dataset *Dataset) []flatSpan {
	var out []flatSpan
	for _, batch := range dataset.Spans {
		for _, group := range batch.ResourceSpans {
			service := resourceText(group.Resource, "service.name")
			for _, scope := range group.ScopeSpans {
				for _, span := range scope.Spans {
					start, _ := strconv.ParseInt(span.StartTimeUnixNano, 10, 64)
					end, _ := strconv.ParseInt(span.EndTimeUnixNano, 10, 64)
					text := map[string]string{}
					numbers := map[string]int64{}
					for _, attribute := range span.Attributes {
						if attribute.Value == nil {
							continue
						}
						if attribute.Value.StringValue != nil {
							text[attribute.Key] = *attribute.Value.StringValue
						}
						if attribute.Value.IntValue != nil {
							number, err := strconv.ParseInt(*attribute.Value.IntValue, 10, 64)
							if err == nil {
								numbers[attribute.Key] = number
							}
						}
					}
					status := 0
					if span.Status != nil {
						status = span.Status.Code
					}
					out = append(out, flatSpan{
						service: service,
						trace:   span.TraceID,
						id:      span.SpanID,
						parent:  span.ParentSpanID,
						kind:    span.Kind,
						name:    span.Name,
						start:   start,
						end:     end,
						status:  status,
						strings: text,
						numbers: numbers,
					})
				}
			}
		}
	}
	return out
}

// spansByTrace: **the spans of every trace**.
func spansByTrace(spans []flatSpan) map[string][]flatSpan {
	out := map[string][]flatSpan{}
	for _, span := range spans {
		out[span.trace] = append(out[span.trace], span)
	}
	return out
}

// hexOfBase64: **an id in hex** — the logs' ids are base64, the spans' are
// hex, and they are the same bytes.
func hexOfBase64(encoded string) string {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(raw)
}

// TestTheSpansAreWhole: **every span hangs under another one** — the
// parent is empty, or it is the id of a span that is in the dataset.
//
// ⇒ ⇒ **The tree is checked over the whole dataset** ⇒ ⇒ — not over one
// trace — because a span that points at nothing is a span the reader cannot
// follow ⇒ ⇒ ⇒ ⇒.
func TestTheSpansAreWhole(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	spans := flattenSpans(dataset)
	if len(spans) == 0 {
		t.Fatal("the dataset has no spans")
	}
	known := map[string]bool{}
	for _, span := range spans {
		known[span.id] = true
	}
	for _, span := range spans {
		if span.parent == "" {
			continue
		}
		if !known[span.parent] {
			t.Errorf("the span %q hangs under %q, which is not in the dataset", span.id, span.parent)
		}
	}
	t.Logf("%d spans", len(spans))
}

// TestTheSpansEndAfterTheyStart: **a span ends after it starts** — and the
// moments are decimal strings, because a nanosecond does not fit in a float.
func TestTheSpansEndAfterTheyStart(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	for _, span := range flattenSpans(dataset) {
		if span.end < span.start {
			t.Errorf("the span %q ends at %d and starts at %d", span.id, span.end, span.start)
		}
	}
}

// TestTheSpanIdsAreHex: **the ids are the OTLP JSON's own spelling** — a
// trace id is thirty-two hex characters, a span id is sixteen.
func TestTheSpanIdsAreHex(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	for _, span := range flattenSpans(dataset) {
		if len(span.trace) != 32 {
			t.Errorf("the trace id %q is not thirty-two characters", span.trace)
		}
		if len(span.id) != 16 {
			t.Errorf("the span id %q is not sixteen characters", span.id)
		}
		if _, err := hex.DecodeString(span.trace); err != nil {
			t.Errorf("the trace id %q is not hex", span.trace)
		}
		if _, err := hex.DecodeString(span.id); err != nil {
			t.Errorf("the span id %q is not hex", span.id)
		}
		if span.parent != "" {
			if len(span.parent) != 16 {
				t.Errorf("the parent span id %q is not sixteen characters", span.parent)
			}
			if _, err := hex.DecodeString(span.parent); err != nil {
				t.Errorf("the parent span id %q is not hex", span.parent)
			}
		}
	}
}

// TestTheLogsHangOnTheirSpans: **a record hangs on a span** — the span id
// of a record is a span of the dataset, and it is of the same trace.
//
// ⇒ ⇒ **The ids are the same bytes in two spellings** ⇒ ⇒ — the logs write
// them in base64 and the spans in hex ⇒ ⇒ ⇒ — so the reader has to translate
// to compare them ⇒ ⇒ ⇒ ⇒.
func TestTheLogsHangOnTheirSpans(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	byID := map[string]flatSpan{}
	for _, span := range flattenSpans(dataset) {
		byID[span.id] = span
	}
	checked := 0
	for _, record := range flatten(dataset) {
		if record.record.SpanID == "" {
			continue
		}
		checked++
		id := hexOfBase64(record.record.SpanID)
		span, ok := byID[id]
		if !ok {
			t.Errorf("the record hangs on the span %q, which is not in the dataset", id)
			continue
		}
		if span.trace != hexOfBase64(record.record.TraceID) {
			t.Errorf("the record hangs on a span of another trace")
		}
		// ⇒ ⇒ **The parent attribute agrees with the span** ⇒ ⇒ — the
		// attribute names the span the record's own span hangs under ⇒ ⇒ ⇒.
		parent := record.strings[parentSpanAttribute]
		if parent != span.parent {
			t.Errorf("the record says its parent is %q, the span says %q", parent, span.parent)
		}
	}
	if checked == 0 {
		t.Error("no record hangs on a span")
	}
	t.Logf("%d records hang on a span", checked)
}

// TestTheCallerAndTheCalleeShareATrace: **a call is one trace** — the
// caller's side of the call and the callee's side are of the same trace.
//
// ⇒ ⇒ **The caller's side is the parent of the callee's side** ⇒ ⇒ — that is
// what makes it one call and not two ⇒ ⇒ ⇒.
func TestTheCallerAndTheCalleeShareATrace(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	spans := flattenSpans(dataset)
	byID := map[string]flatSpan{}
	for _, span := range spans {
		byID[span.id] = span
	}
	checked := 0
	for _, span := range spans {
		if span.kind != spanKindServer && span.kind != spanKindConsumer {
			continue
		}
		if span.parent == "" {
			// ⇒ ⇒ **The root is the request itself** ⇒ ⇒ — it has no caller
			// above it ⇒ ⇒ ⇒.
			continue
		}
		caller, ok := byID[span.parent]
		if !ok {
			t.Errorf("the span %q hangs under %q, which is not in the dataset", span.id, span.parent)
			continue
		}
		if caller.trace != span.trace {
			t.Errorf("the span %q and its caller are of two traces", span.id)
		}
		if caller.kind != spanKindClient && caller.kind != spanKindProducer {
			t.Errorf("the span %q hangs under a span of the kind %d", span.id, caller.kind)
		}
		checked++
	}
	if checked == 0 {
		t.Error("no span is the callee's side of a call")
	}
	t.Logf("%d calls", checked)
}

// TestMostSpansCarryNoLog: **most spans carry no record** — the caller's
// side of a call is not written about, and the work inside a service is not
// either.
//
// ⇒ ⇒ **The number of spans without a record is bigger than the number with
// one** ⇒ ⇒ — because a record is an event, and an event is rarer than an
// operation ⇒ ⇒ ⇒ ⇒.
func TestMostSpansCarryNoLog(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	manifest := dataset.Manifest
	if manifest.Totals.Spans == 0 {
		t.Fatal("the manifest says there are no spans")
	}
	if manifest.Totals.SpansWithLog != manifest.Totals.TracedRecords {
		t.Errorf("the manifest says %d spans carry a record and %d records are traced",
			manifest.Totals.SpansWithLog, manifest.Totals.TracedRecords)
	}
	if manifest.Totals.SpansWithoutLog <= manifest.Totals.SpansWithLog {
		t.Errorf("only %d of %d spans carry no record",
			manifest.Totals.SpansWithoutLog, manifest.Totals.Spans)
	}
	if manifest.Totals.LogsWithoutSpan != manifest.Totals.UntracedRecords {
		t.Errorf("the manifest says %d records hang on nothing and %d are untraced",
			manifest.Totals.LogsWithoutSpan, manifest.Totals.UntracedRecords)
	}
	t.Logf("%d spans, %d of them without a record",
		manifest.Totals.Spans, manifest.Totals.SpansWithoutLog)
}

// TestTheSpanKinds: **the dataset has all the kinds** — a server, a client,
// an internal, a producer and a consumer.
//
// ⇒ ⇒ **The queue is a pair of its own** ⇒ ⇒ — the caller produces the work
// and the worker consumes it ⇒ ⇒ ⇒ — so those two kinds are in the dataset
// too ⇒ ⇒ ⇒ ⇒.
func TestTheSpanKinds(t *testing.T) {
	// ⇒ ⇒ **The queue worker is the sixth service of the catalogue** ⇒ ⇒ —
	// so the dataset has to reach it to have the producer and the consumer
	// ⇒ ⇒ ⇒.
	config := testConfig()
	config.Services = 6
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	kinds := map[string]int{}
	for _, span := range flattenSpans(dataset) {
		kinds[kindName(span.kind)]++
	}
	for _, kind := range []string{"internal", "server", "client", "producer", "consumer"} {
		if kinds[kind] == 0 {
			t.Errorf("the dataset has no %s span", kind)
		}
	}
	t.Logf("the kinds: %v", kinds)
}

// TestTheSpanNames: **the spans are named after the operation** — the method
// and the route, or the work inside the service.
func TestTheSpanNames(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	servers := 0
	for _, span := range flattenSpans(dataset) {
		switch span.kind {
		case spanKindServer, spanKindClient:
			if !strings.Contains(span.name, " ") {
				t.Errorf("the span %q is named %q, which is not an operation", span.id, span.name)
			}
			servers++
		case spanKindInternal:
			if !strings.Contains(span.name, " ") {
				t.Errorf("the internal span %q is named %q", span.id, span.name)
			}
		}
	}
	if servers == 0 {
		t.Error("the dataset has no server span")
	}
}

// TestTheSpanFilesAreTheManifest: **the files say what the manifest says** —
// the counts per file and in total.
func TestTheSpanFilesAreTheManifest(t *testing.T) {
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
	total := 0
	files := 0
	for _, file := range manifest.Files {
		if file.Kind != "spans" {
			continue
		}
		files++
		body := read(t, dir+"/"+file.Name)
		if len(body) > manifest.Params.MaxBytes {
			t.Errorf("%s is %d bytes, the limit is %d", file.Name, len(body), manifest.Params.MaxBytes)
		}
		total += file.Spans
	}
	if files == 0 {
		t.Fatal("the dataset has no span file")
	}
	if total != manifest.Totals.Spans {
		t.Errorf("the files have %d spans, the manifest says %d", total, manifest.Totals.Spans)
	}
}
