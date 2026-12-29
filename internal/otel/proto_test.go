package otel

import (
	"context"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	datametricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
)

// protoConfig: **a dataset in both encodings** ⇒ ⇒ — the same small one the
// other tests use, with the format set to both ⇒ ⇒ ⇒.
func protoConfig() Config {
	config := testConfig()
	config.Format = FormatBoth
	return config
}

// TestTheProtobufFilesAreThere: **every signal has its protobuf files** ⇒
// ⇒ — the logs, the metrics and the spans, one for each JSON file ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The manifest knows about them** ⇒ ⇒ — the counts are the counts of
// the same records ⇒ ⇒ ⇒ — so a test reads the manifest instead of counting
// the files ⇒ ⇒ ⇒ ⇒.
func TestTheProtobufFilesAreThere(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(protoConfig())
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

	if len(manifest.ProtoFiles) != len(manifest.Files) {
		t.Fatalf("there are %d protobuf files and %d json ones", len(manifest.ProtoFiles), len(manifest.Files))
	}
	kinds := map[string]int{}
	for _, file := range manifest.ProtoFiles {
		if filepath.Ext(file.Name) != ".pb" {
			t.Errorf("the protobuf file %q does not end in .pb", file.Name)
		}
		kinds[file.Kind]++
		body := read(t, filepath.Join(dir, file.Name))
		if len(body) == 0 {
			t.Errorf("the protobuf file %q is empty", file.Name)
		}
		if int64(len(body)) != file.Bytes {
			t.Errorf("the protobuf file %q is %d bytes, the manifest says %d", file.Name, len(body), file.Bytes)
		}
	}
	for _, kind := range []string{SignalLogs, SignalMetrics, SignalSpans} {
		if kinds[kind] == 0 {
			t.Errorf("there are no protobuf files for the %s", kind)
		}
	}

	// ⇒ ⇒ **The counts are the counts of the same records** ⇒ ⇒ — the
	// protobuf files hold what the JSON ones hold ⇒ ⇒ ⇒ ⇒.
	logs := 0
	points := 0
	spans := 0
	for _, file := range manifest.ProtoFiles {
		switch file.Kind {
		case SignalLogs:
			logs += file.Records
		case SignalMetrics:
			points += file.Points
		case SignalSpans:
			spans += file.Spans
		}
	}
	if logs != manifest.Totals.LogRecords {
		t.Errorf("the protobuf files have %d records, the manifest says %d", logs, manifest.Totals.LogRecords)
	}
	if points != manifest.Totals.MetricPoints {
		t.Errorf("the protobuf files have %d points, the manifest says %d", points, manifest.Totals.MetricPoints)
	}
	if spans != manifest.Totals.Spans {
		t.Errorf("the protobuf files have %d spans, the manifest says %d", spans, manifest.Totals.Spans)
	}
}

// TestTheProtobufDecodesBack: **the protobuf files decode into the same
// data** ⇒ ⇒ — with the official structs, the official decoder ⇒ ⇒ ⇒ — so
// the encoder here is not the only thing that has to be right ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The ids and the moments are compared, not the lengths** ⇒ ⇒ — the
// counts can agree while the records are different ⇒ ⇒ ⇒ — so a record's
// trace id, span id and moment are checked one by one ⇒ ⇒ ⇒ ⇒.
func TestTheProtobufDecodesBack(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(protoConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	// ⇒ ⇒ **The logs** ⇒ ⇒ — the records, the ids and the moments ⇒ ⇒ ⇒.
	for index, batch := range dataset.Logs {
		body := read(t, filepath.Join(dir, protoFileName(SignalLogs, index)))
		var decoded collectorlogsv1.ExportLogsServiceRequest
		if err := proto.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("the protobuf file %d is not an OTLP logs request: %v", index, err)
		}
		groups := batch.ResourceLogs
		if len(decoded.GetResourceLogs()) != len(groups) {
			t.Fatalf("the file %d has %d groups, the dataset has %d", index, len(decoded.GetResourceLogs()), len(groups))
		}
		for groupIndex, group := range groups {
			scopes := decoded.GetResourceLogs()[groupIndex].GetScopeLogs()
			if len(scopes) != len(group.ScopeLogs) {
				t.Fatalf("the file %d has %d scopes, the dataset has %d", index, len(scopes), len(group.ScopeLogs))
			}
			for scopeIndex, scope := range group.ScopeLogs {
				records := scopes[scopeIndex].GetLogRecords()
				if len(records) != len(scope.LogRecords) {
					t.Fatalf("the file %d has %d records, the dataset has %d", index, len(records), len(scope.LogRecords))
				}
				for recordIndex, record := range scope.LogRecords {
					got := records[recordIndex]
					if got.GetSeverityText() != record.SeverityText {
						t.Errorf("the record %d says %q, the dataset says %q", recordIndex, got.GetSeverityText(), record.SeverityText)
					}
					if got.GetTimeUnixNano() != uint64Of(record.TimeUnixNano) {
						t.Errorf("the record %d is at %d, the dataset says %s", recordIndex, got.GetTimeUnixNano(), record.TimeUnixNano)
					}
					if got.GetObservedTimeUnixNano() != uint64Of(record.ObservedTimeUnixNano) {
						t.Errorf("the record %d was seen at %d, the dataset says %s",
							recordIndex, got.GetObservedTimeUnixNano(), record.ObservedTimeUnixNano)
					}
					if got.GetFlags() != record.Flags {
						t.Errorf("the record %d has the flags %d, the dataset says %d",
							recordIndex, got.GetFlags(), record.Flags)
					}
					if hex.EncodeToString(got.GetTraceId()) != hexOfBase64(record.TraceID) {
						t.Errorf("the record %d has the trace id %x, the dataset says %s", recordIndex, got.GetTraceId(), record.TraceID)
					}
					if hex.EncodeToString(got.GetSpanId()) != hexOfBase64(record.SpanID) {
						t.Errorf("the record %d has the span id %x, the dataset says %s", recordIndex, got.GetSpanId(), record.SpanID)
					}
					if got.GetBody().GetStringValue() != stringOf(record.Body) {
						t.Errorf("the record %d has another body", recordIndex)
					}
				}
			}
		}
	}

	// ⇒ ⇒ **The spans** ⇒ ⇒ — the ids, the kinds and the moments ⇒ ⇒ ⇒.
	for index, batch := range dataset.Spans {
		body := read(t, filepath.Join(dir, protoFileName(SignalSpans, index)))
		var decoded collectortracev1.ExportTraceServiceRequest
		if err := proto.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("the protobuf file %d is not an OTLP traces request: %v", index, err)
		}
		groups := batch.ResourceSpans
		if len(decoded.GetResourceSpans()) != len(groups) {
			t.Fatalf("the file %d has %d groups, the dataset has %d", index, len(decoded.GetResourceSpans()), len(groups))
		}
		for groupIndex, group := range groups {
			scopes := decoded.GetResourceSpans()[groupIndex].GetScopeSpans()
			for scopeIndex, scope := range group.ScopeSpans {
				spans := scopes[scopeIndex].GetSpans()
				if len(spans) != len(scope.Spans) {
					t.Fatalf("the file %d has %d spans, the dataset has %d", index, len(spans), len(scope.Spans))
				}
				for spanIndex, span := range scope.Spans {
					got := spans[spanIndex]
					if hex.EncodeToString(got.GetTraceId()) != span.TraceID {
						t.Errorf("the span %d has the trace id %x, the dataset says %s", spanIndex, got.GetTraceId(), span.TraceID)
					}
					if hex.EncodeToString(got.GetSpanId()) != span.SpanID {
						t.Errorf("the span %d has the span id %x, the dataset says %s", spanIndex, got.GetSpanId(), span.SpanID)
					}
					if hex.EncodeToString(got.GetParentSpanId()) != span.ParentSpanID {
						t.Errorf("the span %d has the parent %x, the dataset says %s", spanIndex, got.GetParentSpanId(), span.ParentSpanID)
					}
					if int(got.GetKind()) != span.Kind {
						t.Errorf("the span %d is a %d, the dataset says %d", spanIndex, got.GetKind(), span.Kind)
					}
					if got.GetStartTimeUnixNano() != uint64Of(span.StartTimeUnixNano) {
						t.Errorf("the span %d starts at %d, the dataset says %s", spanIndex, got.GetStartTimeUnixNano(), span.StartTimeUnixNano)
					}
					if got.GetEndTimeUnixNano() != uint64Of(span.EndTimeUnixNano) {
						t.Errorf("the span %d ends at %d, the dataset says %s", spanIndex, got.GetEndTimeUnixNano(), span.EndTimeUnixNano)
					}
					if got.GetName() != span.Name {
						t.Errorf("the span %d is named %q, the dataset says %q", spanIndex, got.GetName(), span.Name)
					}
					if int(got.GetStatus().GetCode()) != span.Status.Code {
						t.Errorf("the span %d has the status %d, the dataset says %d", spanIndex, got.GetStatus().GetCode(), span.Status.Code)
					}
					if got.GetStatus().GetMessage() != span.Status.Message {
						t.Errorf("the span %d has the message %q, the dataset says %q",
							spanIndex, got.GetStatus().GetMessage(), span.Status.Message)
					}
					// ⇒ ⇒ **The events are the same events** ⇒ ⇒ — the
					// exception and its moment ⇒ ⇒ ⇒.
					if len(got.GetEvents()) != len(span.Events) {
						t.Errorf("the span %d has %d events, the dataset says %d",
							spanIndex, len(got.GetEvents()), len(span.Events))
						continue
					}
					for eventIndex, event := range span.Events {
						other := got.GetEvents()[eventIndex]
						if other.GetName() != event.Name {
							t.Errorf("the event %d of the span %d is named %q, the dataset says %q",
								eventIndex, spanIndex, other.GetName(), event.Name)
						}
						if other.GetTimeUnixNano() != uint64Of(event.TimeUnixNano) {
							t.Errorf("the event %d of the span %d is at %d, the dataset says %s",
								eventIndex, spanIndex, other.GetTimeUnixNano(), event.TimeUnixNano)
						}
						if len(other.GetAttributes()) != len(event.Attributes) {
							t.Errorf("the event %d of the span %d has %d attributes, the dataset says %d",
								eventIndex, spanIndex, len(other.GetAttributes()), len(event.Attributes))
						}
					}
					if got.GetFlags() != span.Flags {
						t.Errorf("the span %d has the flags %d, the dataset says %d",
							spanIndex, got.GetFlags(), span.Flags)
					}
				}
			}
		}
	}

	// ⇒ ⇒ **The metrics** ⇒ ⇒ — the points and their numbers ⇒ ⇒ ⇒.
	for index, batch := range dataset.Metrics {
		body := read(t, filepath.Join(dir, protoFileName(SignalMetrics, index)))
		var decoded collectormetricsv1.ExportMetricsServiceRequest
		if err := proto.Unmarshal(body, &decoded); err != nil {
			t.Fatalf("the protobuf file %d is not an OTLP metrics request: %v", index, err)
		}
		groups := batch.ResourceMetrics
		if len(decoded.GetResourceMetrics()) != len(groups) {
			t.Fatalf("the file %d has %d groups, the dataset has %d", index, len(decoded.GetResourceMetrics()), len(groups))
		}
		for groupIndex, group := range groups {
			scopes := decoded.GetResourceMetrics()[groupIndex].GetScopeMetrics()
			for scopeIndex, scope := range group.ScopeMetrics {
				metrics := scopes[scopeIndex].GetMetrics()
				if len(metrics) != len(scope.Metrics) {
					t.Fatalf("the file %d has %d metrics, the dataset has %d", index, len(metrics), len(scope.Metrics))
				}
				for metricIndex, metric := range scope.Metrics {
					got := metrics[metricIndex]
					if got.GetName() != metric.Name {
						t.Errorf("the metric %d is named %q, the dataset says %q", metricIndex, got.GetName(), metric.Name)
					}
					if metricPointCount(metric) != protoMetricPoints(got) {
						t.Errorf("the metric %q has %d points, the dataset has %d", metric.Name, protoMetricPoints(got), metricPointCount(metric))
					}
				}
			}
		}
	}
}

// TestTheBytesAreRecorded: **the manifest carries the bytes of both
// encodings** ⇒ ⇒ — per signal and in total ⇒ ⇒ ⇒ — so the comparison is
// assertable and reproducible ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The numbers are the numbers on the disk** ⇒ ⇒ — the manifest says
// what the files weigh, not what they should weigh ⇒ ⇒ ⇒ ⇒.
func TestTheBytesAreRecorded(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(protoConfig())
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

	jsonTotal := int64(0)
	for _, file := range manifest.Files {
		size := int64(len(read(t, filepath.Join(dir, file.Name))))
		if size != file.Bytes {
			t.Errorf("the file %q is %d bytes, the manifest says %d", file.Name, size, file.Bytes)
		}
		jsonTotal += size
	}
	protoTotal := int64(0)
	for _, file := range manifest.ProtoFiles {
		size := int64(len(read(t, filepath.Join(dir, file.Name))))
		if size != file.Bytes {
			t.Errorf("the file %q is %d bytes, the manifest says %d", file.Name, size, file.Bytes)
		}
		protoTotal += size
	}

	if manifest.Bytes.JSON.Total != jsonTotal {
		t.Errorf("the manifest says %d json bytes, the files are %d", manifest.Bytes.JSON.Total, jsonTotal)
	}
	if manifest.Bytes.Protobuf.Total != protoTotal {
		t.Errorf("the manifest says %d protobuf bytes, the files are %d", manifest.Bytes.Protobuf.Total, protoTotal)
	}
	// ⇒ ⇒ **The protobuf is the smaller one** ⇒ ⇒ — that is the claim the
	// measurement is for ⇒ ⇒ ⇒ — so a dataset where it is not smaller is a
	// dataset worth a look ⇒ ⇒ ⇒ ⇒.
	if manifest.Bytes.Protobuf.Total >= manifest.Bytes.JSON.Total {
		t.Errorf("the protobuf is %d bytes and the json %d — the protobuf should be the smaller one",
			manifest.Bytes.Protobuf.Total, manifest.Bytes.JSON.Total)
	}
	t.Logf("the json is %d bytes, the protobuf %d — %.3f of it",
		manifest.Bytes.JSON.Total, manifest.Bytes.Protobuf.Total,
		float64(manifest.Bytes.Protobuf.Total)/float64(manifest.Bytes.JSON.Total))
}

// TestTheJSONFilesAreNotWrittenWhenTheFormatIsProtobuf: **the format says
// what is written** ⇒ ⇒ — the protobuf one writes the protobuf files and
// nothing else ⇒ ⇒ ⇒.
func TestTheJSONFilesAreNotWrittenWhenTheFormatIsProtobuf(t *testing.T) {
	dir := t.TempDir()
	config := testConfig()
	config.Format = FormatProtobuf
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}
	for _, name := range fileNames(t, dir) {
		if name == "manifest.json" {
			continue
		}
		if filepath.Ext(name) != ".pb" {
			t.Errorf("the file %q is not a protobuf file", name)
		}
	}
}

// TestTheSenderSendsTheProtobuf: **the protobuf files go out as protobuf**
// ⇒ ⇒ — the content type is the spec's own, `application/x-protobuf` ⇒ ⇒ ⇒
// — and the body is the protobuf the official decoder reads ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The other signals stay quiet** ⇒ ⇒ — a run that asks for the logs
// does not send the metrics ⇒ ⇒ ⇒ ⇒.
func TestTheSenderSendsTheProtobuf(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(protoConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	var lock sync.Mutex
	records := 0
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
		if r.Header.Get("Content-Type") != ContentTypeProtobuf {
			t.Errorf("the content type is %q, it should be %q", r.Header.Get("Content-Type"), ContentTypeProtobuf)
		}
		if r.URL.Path != LogsPath {
			t.Errorf("the file went to %s", r.URL.Path)
		}
		var decoded collectorlogsv1.ExportLogsServiceRequest
		if err := proto.Unmarshal(body, &decoded); err != nil {
			t.Errorf("the payload of %s is not an OTLP logs request: %v", r.URL.Path, err)
		}
		for _, group := range decoded.GetResourceLogs() {
			for _, scope := range group.GetScopeLogs() {
				records += len(scope.GetLogRecords())
			}
		}
		lock.Unlock()
		// ⇒ ⇒ **The answer is the protobuf one** ⇒ ⇒ — the standard's own
		// response message ⇒ ⇒ ⇒ ⇒.
		answer, err := proto.Marshal(&collectorlogsv1.ExportLogsServiceResponse{})
		if err != nil {
			t.Errorf("the answer could not be made: %v", err)
			return
		}
		w.Header().Set("Content-Type", ContentTypeProtobuf)
		_, _ = w.Write(answer)
	}))
	defer server.Close()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL:     server.URL,
		Token:       "test-token",
		Concurrency: 2,
		Signals:     []string{SignalLogs},
		Encoding:    EncodingProtobuf,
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
	if records != dataset.Manifest.Totals.LogRecords {
		t.Errorf("the server saw %d records, the manifest says %d", records, dataset.Manifest.Totals.LogRecords)
	}
}

// TestTheSenderRefusesWithoutProtobufFiles: **a dataset without protobuf
// files cannot be sent as protobuf** ⇒ ⇒ — that is an answer, not a crash
// ⇒ ⇒ ⇒.
func TestTheSenderRefusesWithoutProtobufFiles(t *testing.T) {
	dir := t.TempDir()
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}
	if _, err := Send(context.Background(), dir, SendOptions{
		BaseURL:  "http://127.0.0.1:1",
		Encoding: EncodingProtobuf,
	}); err == nil {
		t.Error("the sending of a dataset without protobuf files was taken for a success")
	}
}

// TestTheIdsAreTheSameBytes: **the two spellings are the same bytes** ⇒ ⇒
// — the logs write base64, the spans write hex, and the protobuf wants the
// bytes ⇒ ⇒ ⇒ — so one trace is one trace in both files ⇒ ⇒ ⇒ ⇒.
func TestTheIdsAreTheSameBytes(t *testing.T) {
	dataset, err := Generate(protoConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}

	// ⇒ ⇒ **The trace ids of the records** ⇒ ⇒ — from the logs' protobuf ⇒
	// ⇒ ⇒.
	fromLogs := map[string]bool{}
	for _, batch := range dataset.ProtoLogs {
		for _, group := range batch.GetResourceLogs() {
			for _, scope := range group.GetScopeLogs() {
				for _, record := range scope.GetLogRecords() {
					if len(record.GetTraceId()) == 0 {
						continue
					}
					fromLogs[hex.EncodeToString(record.GetTraceId())] = true
				}
			}
		}
	}
	if len(fromLogs) == 0 {
		t.Fatal("no record carries a trace id")
	}

	// ⇒ ⇒ **The trace ids of the spans** ⇒ ⇒ — from the spans' protobuf ⇒
	// ⇒ ⇒ — and they are the same ids ⇒ ⇒ ⇒ ⇒.
	fromSpans := map[string]bool{}
	for _, batch := range dataset.ProtoSpans {
		for _, group := range batch.GetResourceSpans() {
			for _, scope := range group.GetScopeSpans() {
				for _, span := range scope.GetSpans() {
					fromSpans[hex.EncodeToString(span.GetTraceId())] = true
				}
			}
		}
	}
	shared := 0
	for id := range fromSpans {
		if fromLogs[id] {
			shared++
		}
	}
	if shared == 0 {
		t.Errorf("no trace id is in both the logs and the spans (%d and %d of them)", len(fromLogs), len(fromSpans))
	}
	t.Logf("%d of the %d trace ids are in both the logs and the spans", shared, len(fromSpans))
}

// hexOfBase64 is in spans_test.go — the two spellings are the same bytes.

// stringOf: **the text of a value** — the empty string when there is none.
func stringOf(value *Value) string {
	if value == nil || value.StringValue == nil {
		return ""
	}
	return *value.StringValue
}

// protoMetricPoints: **how many points a metric carries** — the protobuf's
// own shapes ⇒ ⇒ ⇒.
func protoMetricPoints(metric *datametricsv1.Metric) int {
	switch data := metric.GetData().(type) {
	case *datametricsv1.Metric_Gauge:
		return len(data.Gauge.GetDataPoints())
	case *datametricsv1.Metric_Sum:
		return len(data.Sum.GetDataPoints())
	case *datametricsv1.Metric_Histogram:
		return len(data.Histogram.GetDataPoints())
	case *datametricsv1.Metric_ExponentialHistogram:
		return len(data.ExponentialHistogram.GetDataPoints())
	case *datametricsv1.Metric_Summary:
		return len(data.Summary.GetDataPoints())
	}
	return 0
}
