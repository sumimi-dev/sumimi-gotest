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

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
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

// The encodings a run can send.
//
// ⇒ ⇒ **The JSON one is the default** ⇒ ⇒ — it is the encoding the server's
// parser reads today ⇒ ⇒ ⇒ — and the protobuf one is the official one, with
// its own content type ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The gRPC one is a transport, not a content type** ⇒ ⇒ — it carries
// the protobuf files over the OTLP/gRPC services ⇒ ⇒ ⇒ — so it says
// `protobuf` and `grpc` in one word ⇒ ⇒ ⇒ ⇒.
const (
	EncodingJSON     = "json"
	EncodingProtobuf = "protobuf"
	EncodingGRPC     = "grpc"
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
	// The encoding to send — `json`, `protobuf` or `grpc`. Empty means the
	// JSON one.
	//
	// ⇒ ⇒ **The encoding says which files are sent** ⇒ ⇒ — the JSON files
	// or the protobuf ones ⇒ ⇒ ⇒ — and the content type with them ⇒ ⇒ ⇒ ⇒.
	Encoding string
	// The client to send with. Nil means a fresh one.
	HTTP *http.Client
	// The gRPC channel to send with. Nil means a fresh one, dialed from the
	// base URL's host and port.
	GRPC *grpc.ClientConn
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
//
// ⇒ ⇒ **The encoding says how it travels** ⇒ ⇒ — `json` and `protobuf` post
// the files to the HTTP receivers, and `grpc` calls the OTLP services over
// the channel ⇒ ⇒ ⇒ — so the same dataset reaches the same server by
// either road ⇒ ⇒ ⇒ ⇒.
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
	encoding := options.Encoding
	if encoding == "" {
		encoding = EncodingJSON
	}
	// ⇒ ⇒ **The encoding says which files go** ⇒ ⇒ — the JSON files or the
	// protobuf ones ⇒ ⇒ ⇒ — and the manifest says which ones there are ⇒ ⇒
	// ⇒ ⇒.
	files := manifest.Files
	if encoding == EncodingProtobuf || encoding == EncodingGRPC {
		files = manifest.ProtoFiles
		if len(files) == 0 {
			return nil, fmt.Errorf("the dataset in %s has no protobuf files — make them with --format both", dir)
		}
	}
	client := options.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	// ⇒ ⇒ **The gRPC channel is one, and it is shared** ⇒ ⇒ — a gRPC
	// connection is safe for many calls at once ⇒ ⇒ ⇒ — so the files go out
	// over one channel to the server's three services ⇒ ⇒ ⇒ ⇒.
	conn := options.GRPC
	if encoding == EncodingGRPC && conn == nil {
		target, err := grpcTarget(options.BaseURL)
		if err != nil {
			return nil, err
		}
		conn, err = dialGRPC(target)
		if err != nil {
			return nil, fmt.Errorf("the gRPC channel to %s could not be made: %w", target, err)
		}
		defer conn.Close()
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
			// ⇒ ⇒ **The transport is the encoding's** ⇒ ⇒ — gRPC calls the
			// OTLP service of the signal, and HTTP posts the file to the
			// signal's path ⇒ ⇒ ⇒ — so the bytes are the same and the way
			// they travel is not ⇒ ⇒ ⇒ ⇒.
			var sendErr error
			if encoding == EncodingGRPC {
				sendErr = grpcExport(ctx, conn, options.Token, file.Kind, body)
			} else {
				sendErr = post(ctx, client, options.BaseURL+target, options.Token, body, file.Kind, encoding)
			}
			if sendErr != nil {
				lock.Lock()
				result.Errors = append(result.Errors, fmt.Sprintf("%s: %v", file.Name, sendErr))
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
	for _, file := range files {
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
// **The content type is the encoding's own** ⇒ ⇒ — `application/json` for
// the JSON encoding and `application/x-protobuf` for the protobuf one ⇒ ⇒ ⇒
// — because that is what the receiver looks at ⇒ ⇒ ⇒ ⇒.
//
// **The answer has to be the standard's** ⇒ ⇒ — an empty `partialSuccess`
// ⇒ ⇒ ⇒ — so a payload that was only half taken is a failure here, not a
// number that looks fine ⇒ ⇒ ⇒ ⇒.
func post(ctx context.Context, client *http.Client, url, token string, body []byte, kind, encoding string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	contentType := ContentTypeJSON
	if encoding == EncodingProtobuf {
		contentType = ContentTypeProtobuf
	}
	request.Header.Set("Content-Type", contentType)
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
	if encoding == EncodingProtobuf {
		return checkProtoAnswer(kind, answer)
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

// checkProtoAnswer: **the answer of a protobuf request is a protobuf** ⇒ ⇒
// — the standard's own response message ⇒ ⇒ ⇒ — and a payload that was only
// half taken says so in its partial success ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **An empty answer is an answer** ⇒ ⇒ — a receiver that says nothing
// took the whole thing ⇒ ⇒ ⇒ — and a partial success with rejections in it
// is a failure here ⇒ ⇒ ⇒ ⇒.
func checkProtoAnswer(kind string, answer []byte) error {
	if len(answer) == 0 {
		return nil
	}
	rejected := int64(0)
	switch kind {
	case SignalLogs:
		var response collectorlogsv1.ExportLogsServiceResponse
		if err := proto.Unmarshal(answer, &response); err != nil {
			return fmt.Errorf("the answer is not an OTLP logs response: %w", err)
		}
		rejected = int64(response.GetPartialSuccess().GetRejectedLogRecords())
	case SignalMetrics:
		var response collectormetricsv1.ExportMetricsServiceResponse
		if err := proto.Unmarshal(answer, &response); err != nil {
			return fmt.Errorf("the answer is not an OTLP metrics response: %w", err)
		}
		rejected = int64(response.GetPartialSuccess().GetRejectedDataPoints())
	case SignalSpans:
		var response collectortracev1.ExportTraceServiceResponse
		if err := proto.Unmarshal(answer, &response); err != nil {
			return fmt.Errorf("the answer is not an OTLP traces response: %w", err)
		}
		rejected = int64(response.GetPartialSuccess().GetRejectedSpans())
	default:
		return nil
	}
	if rejected > 0 {
		return fmt.Errorf("the server refused %d of them", rejected)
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
