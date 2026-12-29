package otel

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/proto"
)

// The gRPC transport — **the third one the OTLP specification defines**
// ⇒ ⇒ — the OTLP/gRPC one, beside OTLP/HTTP with its JSON and its protobuf
// ⇒ ⇒ ⇒ — so a server's gRPC receivers can be talked to by the official
// client, and not only by a hand-written one ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The clients are the official ones** ⇒ ⇒ — the OTLP proto module's
// own generated service clients ⇒ ⇒ ⇒ — so what this tool puts on the wire
// is exactly what an OpenTelemetry collector puts on the wire ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The channel is cleartext** ⇒ ⇒ — gRPC's own "insecure" credentials
// ⇒ ⇒ ⇒ — because the server speaks HTTP/2 without TLS, the way the OTLP
// receivers are reached inside a local network ⇒ ⇒ ⇒ ⇒.

// grpcTarget: **the address a gRPC dial takes** ⇒ ⇒ — `host:port`, with no
// scheme ⇒ ⇒ ⇒ — so the `--url` flag is read for its host and its port, the
// way it is read for the HTTP transport ⇒ ⇒ ⇒ ⇒.
func grpcTarget(baseURL string) (string, error) {
	trimmed := strings.TrimSpace(baseURL)
	if trimmed == "" {
		return "", fmt.Errorf("the url is empty")
	}
	if !strings.Contains(trimmed, "://") {
		return trimmed, nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return "", fmt.Errorf("the url %q could not be read: %w", baseURL, err)
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("the url %q has no host", baseURL)
	}
	return parsed.Host, nil
}

// dialGRPC: **the channel to the server** ⇒ ⇒ — cleartext HTTP/2 ⇒ ⇒ ⇒ —
// so the server needs no certificate to be reached ⇒ ⇒ ⇒ ⇒.
func dialGRPC(target string) (*grpc.ClientConn, error) {
	return grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
}

// grpcContext: **the token, in gRPC's own way** ⇒ ⇒ — the `authorization`
// metadata ⇒ ⇒ ⇒ — so a server that wants a bearer finds it where a gRPC
// client puts it ⇒ ⇒ ⇒ ⇒.
func grpcContext(ctx context.Context, token string) context.Context {
	if token == "" {
		return ctx
	}
	return metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
}

// grpcExport: one file, over gRPC.
//
// ⇒ ⇒ **The file is the official request message** ⇒ ⇒ — the bytes of the
// `.pb` file are exactly a `ExportLogsServiceRequest` and its two siblings
// ⇒ ⇒ ⇒ — so the sender unmarshals them into the generated struct and hands
// that struct to the generated client ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The answer is the standard's** ⇒ ⇒ — an `ExportXServiceResponse`
// ⇒ ⇒ ⇒ — so a payload that was only half taken is a failure here, not a
// number that looks fine ⇒ ⇒ ⇒ ⇒.
func grpcExport(ctx context.Context, conn *grpc.ClientConn, token, kind string, body []byte) error {
	ctx = grpcContext(ctx, token)
	switch kind {
	case SignalLogs:
		request := &collectorlogsv1.ExportLogsServiceRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			return fmt.Errorf("the file is not an OTLP logs request: %w", err)
		}
		answer, err := collectorlogsv1.NewLogsServiceClient(conn).Export(ctx, request)
		if err != nil {
			return err
		}
		partial := answer.GetPartialSuccess()
		return grpcPartialSuccess(int64(partial.GetRejectedLogRecords()), partial.GetErrorMessage())
	case SignalMetrics:
		request := &collectormetricsv1.ExportMetricsServiceRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			return fmt.Errorf("the file is not an OTLP metrics request: %w", err)
		}
		answer, err := collectormetricsv1.NewMetricsServiceClient(conn).Export(ctx, request)
		if err != nil {
			return err
		}
		partial := answer.GetPartialSuccess()
		return grpcPartialSuccess(int64(partial.GetRejectedDataPoints()), partial.GetErrorMessage())
	case SignalSpans:
		request := &collectortracev1.ExportTraceServiceRequest{}
		if err := proto.Unmarshal(body, request); err != nil {
			return fmt.Errorf("the file is not an OTLP traces request: %w", err)
		}
		answer, err := collectortracev1.NewTraceServiceClient(conn).Export(ctx, request)
		if err != nil {
			return err
		}
		partial := answer.GetPartialSuccess()
		return grpcPartialSuccess(int64(partial.GetRejectedSpans()), partial.GetErrorMessage())
	default:
		return fmt.Errorf("the kind %q has no OTLP service", kind)
	}
}

// grpcPartialSuccess: **what the standard's answer says was refused** ⇒ ⇒ —
// the rejected count, and the server's own message when it gave one ⇒ ⇒ ⇒ —
// so a payload that was only half taken is a failure here ⇒ ⇒ ⇒ ⇒.
func grpcPartialSuccess(rejected int64, message string) error {
	if rejected <= 0 {
		return nil
	}
	if message != "" {
		return fmt.Errorf("the server refused %d of them: %s", rejected, message)
	}
	return fmt.Errorf("the server refused %d of them", rejected)
}
