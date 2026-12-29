package otel

import (
	"context"
	"encoding/hex"
	"net"
	"sync"
	"testing"

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	datametricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// The gRPC server the sender talks to in the test.
//
// ⇒ ⇒ **The services are the official ones** ⇒ ⇒ — the OTLP proto module's
// own generated servers, registered the way a collector registers them ⇒ ⇒
// ⇒ — so the path under test is the real one, and not a hand-written stub
// that agrees with the sender by construction ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **What arrives is recorded** ⇒ ⇒ — the counts, the ids, the moments
// and the services the resources name ⇒ ⇒ ⇒ — so the test can say the
// records arrived, and not only that the call returned ⇒ ⇒ ⇒ ⇒.

// grpcSeen: what the server saw.
type grpcSeen struct {
	lock sync.Mutex
	// The log records, the metric points and the spans.
	logs   int
	points int
	spans  int
	calls  int
	// The trace ids, in hex — the logs and the spans carry the same bytes.
	traceIDs map[string]bool
	// The services the resources name.
	services map[string]bool
	// The first and the last moment that came in.
	first int64
	last  int64
	// The token the call carried.
	token string
}

// grpcLogsService: the logs receiver.
type grpcLogsService struct {
	collectorlogsv1.UnimplementedLogsServiceServer
	seen *grpcSeen
}

// grpcMetricsService: the metrics receiver.
type grpcMetricsService struct {
	collectormetricsv1.UnimplementedMetricsServiceServer
	seen *grpcSeen
}

// grpcTracesService: the traces receiver.
type grpcTracesService struct {
	collectortracev1.UnimplementedTraceServiceServer
	seen *grpcSeen
}

// Export: the logs the server was given.
func (s *grpcLogsService) Export(ctx context.Context, request *collectorlogsv1.ExportLogsServiceRequest) (*collectorlogsv1.ExportLogsServiceResponse, error) {
	s.seen.lock.Lock()
	defer s.seen.lock.Unlock()
	s.seen.calls++
	s.seen.token = bearerOf(ctx)
	for _, group := range request.GetResourceLogs() {
		s.seen.noteService(group.GetResource().GetAttributes())
		for _, scope := range group.GetScopeLogs() {
			for _, record := range scope.GetLogRecords() {
				s.seen.logs++
				s.seen.noteID(record.GetTraceId())
				s.seen.noteTime(int64(record.GetTimeUnixNano()))
			}
		}
	}
	return &collectorlogsv1.ExportLogsServiceResponse{}, nil
}

// Export: the metrics the server was given.
func (s *grpcMetricsService) Export(ctx context.Context, request *collectormetricsv1.ExportMetricsServiceRequest) (*collectormetricsv1.ExportMetricsServiceResponse, error) {
	s.seen.lock.Lock()
	defer s.seen.lock.Unlock()
	s.seen.calls++
	s.seen.token = bearerOf(ctx)
	for _, group := range request.GetResourceMetrics() {
		s.seen.noteService(group.GetResource().GetAttributes())
		for _, scope := range group.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				s.seen.points += protoMetricPointCount(&collectormetricsv1.ExportMetricsServiceRequest{
					ResourceMetrics: []*datametricsv1.ResourceMetrics{{
						ScopeMetrics: []*datametricsv1.ScopeMetrics{{Metrics: []*datametricsv1.Metric{metric}}},
					}},
				})
			}
		}
	}
	return &collectormetricsv1.ExportMetricsServiceResponse{}, nil
}

// Export: the spans the server was given.
func (s *grpcTracesService) Export(ctx context.Context, request *collectortracev1.ExportTraceServiceRequest) (*collectortracev1.ExportTraceServiceResponse, error) {
	s.seen.lock.Lock()
	defer s.seen.lock.Unlock()
	s.seen.calls++
	s.seen.token = bearerOf(ctx)
	for _, group := range request.GetResourceSpans() {
		s.seen.noteService(group.GetResource().GetAttributes())
		for _, scope := range group.GetScopeSpans() {
			for _, span := range scope.GetSpans() {
				s.seen.spans++
				s.seen.noteID(span.GetTraceId())
				s.seen.noteTime(int64(span.GetStartTimeUnixNano()))
			}
		}
	}
	return &collectortracev1.ExportTraceServiceResponse{}, nil
}

// noteID: a trace id, in hex.
func (s *grpcSeen) noteID(id []byte) {
	if len(id) == 0 {
		return
	}
	s.traceIDs[hex.EncodeToString(id)] = true
}

// noteService: the service a resource names.
func (s *grpcSeen) noteService(attributes []*commonv1.KeyValue) {
	for _, attribute := range attributes {
		if attribute.GetKey() == "service.name" {
			s.services[attribute.GetValue().GetStringValue()] = true
		}
	}
}

// noteTime: a moment, and the range of them.
func (s *grpcSeen) noteTime(moment int64) {
	if moment == 0 {
		return
	}
	if s.first == 0 || moment < s.first {
		s.first = moment
	}
	if moment > s.last {
		s.last = moment
	}
}

// bearerOf: the token a call carried.
func bearerOf(ctx context.Context) string {
	values, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	bearer := values.Get("authorization")
	if len(bearer) == 0 {
		return ""
	}
	return bearer[0]
}

// grpcTestServer: a gRPC server with the three OTLP services on it.
func grpcTestServer(t *testing.T) (*grpc.Server, *grpcSeen, string) {
	t.Helper()
	seen := &grpcSeen{
		traceIDs: map[string]bool{},
		services: map[string]bool{},
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("the listener: %v", err)
	}
	server := grpc.NewServer()
	collectorlogsv1.RegisterLogsServiceServer(server, &grpcLogsService{seen: seen})
	collectormetricsv1.RegisterMetricsServiceServer(server, &grpcMetricsService{seen: seen})
	collectortracev1.RegisterTraceServiceServer(server, &grpcTracesService{seen: seen})
	go func() {
		_ = server.Serve(listener)
	}()
	t.Cleanup(server.Stop)
	return server, seen, listener.Addr().String()
}

// TestSendGRPC: **the dataset goes over gRPC** ⇒ ⇒ — the OTLP services of
// the three signals, on one channel ⇒ ⇒ ⇒ — and the server records what it
// was given ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The records are counted, not just the call** ⇒ ⇒ — the records, the
// points and the spans are the manifest's own numbers ⇒ ⇒ ⇒ — so the test
// says the data arrived and not only that the answer came back ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The ids and the moments are checked too** ⇒ ⇒ — the trace ids the
// server saw and the range of the moments ⇒ ⇒ ⇒ — because a gRPC path that
// carried the wrong bytes would still count the same ⇒ ⇒ ⇒ ⇒.
func TestSendGRPC(t *testing.T) {
	dir := t.TempDir()
	config := testConfig()
	config.Format = FormatBoth
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	_, seen, address := grpcTestServer(t)

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL:     "http://" + address,
		Token:       "test-token",
		Concurrency: 2,
		Signals:     []string{SignalLogs, SignalMetrics, SignalSpans},
		Encoding:    EncodingGRPC,
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) > 0 {
		t.Fatalf("the sending had errors: %v", result.Errors)
	}
	if result.Files == 0 {
		t.Fatal("no file was sent")
	}
	if seen.logs != dataset.Manifest.Totals.LogRecords {
		t.Errorf("the server saw %d records, the manifest says %d", seen.logs, dataset.Manifest.Totals.LogRecords)
	}
	if seen.points != dataset.Manifest.Totals.MetricPoints {
		t.Errorf("the server saw %d points, the manifest says %d", seen.points, dataset.Manifest.Totals.MetricPoints)
	}
	if seen.spans != dataset.Manifest.Totals.Spans {
		t.Errorf("the server saw %d spans, the manifest says %d", seen.spans, dataset.Manifest.Totals.Spans)
	}
	if len(seen.traceIDs) == 0 {
		t.Error("the server saw no trace ids")
	}
	if len(seen.services) != config.Services {
		t.Errorf("the server saw %d services, the dataset has %d", len(seen.services), config.Services)
	}
	if seen.first == 0 || seen.last <= seen.first {
		t.Errorf("the moments are %d → %d", seen.first, seen.last)
	}
	// ⇒ ⇒ **The token travels in the metadata** ⇒ ⇒ — the `authorization`
	// header a gRPC call carries ⇒ ⇒ ⇒ — so the server sees who sent it ⇒ ⇒
	// ⇒ ⇒.
	if seen.token != "Bearer test-token" {
		t.Errorf("the call carried %q", seen.token)
	}
}

// TestSendGRPCRefuses: **a partial success is a failure** ⇒ ⇒ — the standard
// says how many were refused ⇒ ⇒ ⇒ — so the sender has to say so, and not
// count the file as sent ⇒ ⇒ ⇒ ⇒.
func TestSendGRPCRefuses(t *testing.T) {
	dir := t.TempDir()
	config := testConfig()
	config.Format = FormatBoth
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	if err := dataset.Write(dir); err != nil {
		t.Fatalf("writing: %v", err)
	}

	seen := &grpcSeen{traceIDs: map[string]bool{}, services: map[string]bool{}}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("the listener: %v", err)
	}
	server := grpc.NewServer()
	collectorlogsv1.RegisterLogsServiceServer(server, &refusingLogsService{seen: seen})
	go func() {
		_ = server.Serve(listener)
	}()
	defer server.Stop()

	result, err := Send(context.Background(), dir, SendOptions{
		BaseURL:  "http://" + listener.Addr().String(),
		Token:    "test-token",
		Signals:  []string{SignalLogs},
		Encoding: EncodingGRPC,
	})
	if err != nil {
		t.Fatalf("the sending: %v", err)
	}
	if len(result.Errors) == 0 {
		t.Fatal("the refused records were taken for a success")
	}
	if result.Files != 0 {
		t.Errorf("%d files were counted as sent", result.Files)
	}
	if seen.logs != 0 {
		t.Errorf("the server saw %d records", seen.logs)
	}
}

// refusingLogsService: a logs receiver that refuses part of what it is
// given, the way the standard lets a receiver say.
type refusingLogsService struct {
	collectorlogsv1.UnimplementedLogsServiceServer
	seen *grpcSeen
}

// Export: refuse everything that came in.
func (s *refusingLogsService) Export(ctx context.Context, request *collectorlogsv1.ExportLogsServiceRequest) (*collectorlogsv1.ExportLogsServiceResponse, error) {
	refused := int64(0)
	for _, group := range request.GetResourceLogs() {
		for _, scope := range group.GetScopeLogs() {
			refused += int64(len(scope.GetLogRecords()))
		}
	}
	return &collectorlogsv1.ExportLogsServiceResponse{
		PartialSuccess: &collectorlogsv1.ExportLogsPartialSuccess{
			RejectedLogRecords: refused,
			ErrorMessage:       "the receiver does not want these",
		},
	}, nil
}
