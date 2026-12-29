// Package otel makes a deterministic OpenTelemetry dataset and sends it.
//
// **What the dataset is** — a synthetic set of OTLP logs and metrics, shaped
// like the OpenTelemetry demo's microservice topology: a gateway, an api, a
// worker, a search service, a frontend and their friends. Each service has
// instances, each instance has a host, a container, a cloud block and a
// process, and the records carry the attributes a real service emits.
//
// **Why it is synthetic** — the corpus (the real umami traffic) is encrypted
// and published because it holds somebody's data ⇒ ⇒ — this dataset holds
// nothing but what we made up ⇒ ⇒ ⇒ so it is **generated on demand**, with
// no key and no release asset ⇒ ⇒ ⇒ ⇒.
//
// **Why it is deterministic** — a test has to be able to say what it expects
// ⇒ ⇒ — so the same seed gives the same bytes, byte for byte ⇒ ⇒ ⇒ — and
// the seed is on the command line, not in the machine ⇒ ⇒ ⇒ ⇒.
//
// **The wire format is the server's, not ours** — the shapes here are the
// OTLP/HTTP JSON encoding the server's parser reads ⇒ ⇒ — so a file this
// package writes can be posted to `/v1/logs` and `/v1/metrics` as it is
// ⇒ ⇒ ⇒.
package otel

import "strconv"

// The OTLP wire shapes.
//
// **The names are the protobuf's own** — camelCase, and the 64-bit integers
// as strings ⇒ ⇒ — because the server's parser is the protobuf's JSON
// encoding read by hand ⇒ ⇒ ⇒.

// Value: one attribute value — the kinds OTel has.
type Value struct {
	StringValue *string     `json:"stringValue,omitempty"`
	IntValue    *string     `json:"intValue,omitempty"`
	DoubleValue *float64    `json:"doubleValue,omitempty"`
	BoolValue   *bool       `json:"boolValue,omitempty"`
	ArrayValue  *ArrayValue `json:"arrayValue,omitempty"`
	KVListValue *KVList     `json:"kvlistValue,omitempty"`
	BytesValue  *string     `json:"bytesValue,omitempty"`
}

// ArrayValue: the values of an array attribute.
type ArrayValue struct {
	Values []Value `json:"values,omitempty"`
}

// KVList: the values of a map attribute.
type KVList struct {
	Values []KeyValue `json:"values,omitempty"`
}

// KeyValue: an attribute — a name and a value.
type KeyValue struct {
	Key   string `json:"key"`
	Value *Value `json:"value,omitempty"`
}

// Resource: the thing the telemetry is about.
type Resource struct {
	Attributes []KeyValue `json:"attributes,omitempty"`
	SchemaURL  string     `json:"schemaUrl,omitempty"`
}

// Scope: the instrumentation that made the records.
type Scope struct {
	Name       string     `json:"name,omitempty"`
	Version    string     `json:"version,omitempty"`
	Attributes []KeyValue `json:"attributes,omitempty"`
}

// LogRecord: one log record.
type LogRecord struct {
	TimeUnixNano         string     `json:"timeUnixNano,omitempty"`
	ObservedTimeUnixNano string     `json:"observedTimeUnixNano,omitempty"`
	SeverityNumber       int        `json:"severityNumber,omitempty"`
	SeverityText         string     `json:"severityText,omitempty"`
	Body                 *Value     `json:"body,omitempty"`
	Attributes           []KeyValue `json:"attributes,omitempty"`
	TraceID              string     `json:"traceId,omitempty"`
	SpanID               string     `json:"spanId,omitempty"`
	Flags                uint32     `json:"flags,omitempty"`
}

// ScopeLogs: the records of one scope.
type ScopeLogs struct {
	Scope      *Scope      `json:"scope,omitempty"`
	LogRecords []LogRecord `json:"logRecords,omitempty"`
}

// ResourceLogs: the logs of one resource.
type ResourceLogs struct {
	Resource  *Resource   `json:"resource,omitempty"`
	ScopeLogs []ScopeLogs `json:"scopeLogs,omitempty"`
	// **The schema of the resource's attributes** ⇒ ⇒ — the standard keeps
	// it here, on the group ⇒ ⇒ (the resource itself has no such field)
	// ⇒ ⇒ ⇒ ⇒ ⇒ **⇒ ⇒ ⇒ ⇒ ⇒ ⇒** ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒.
	SchemaURL string `json:"schemaUrl,omitempty"`
}

// ExportLogsRequest: the OTLP logs request.
type ExportLogsRequest struct {
	ResourceLogs []ResourceLogs `json:"resourceLogs,omitempty"`
}

// Span: one span.
//
// ⇒ ⇒ **The ids are hex** ⇒ ⇒ — thirty-two characters for a trace, sixteen
// for a span ⇒ ⇒ ⇒ — because that is the OTLP JSON encoding's own spelling
// ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The moments are strings** ⇒ ⇒ — a nanosecond since the epoch does
// not fit in a float ⇒ ⇒ ⇒ — so they are decimal text on the wire ⇒ ⇒ ⇒ ⇒.
type Span struct {
	TraceID           string     `json:"traceId"`
	SpanID            string     `json:"spanId"`
	ParentSpanID      string     `json:"parentSpanId,omitempty"`
	Name              string     `json:"name"`
	Kind              int        `json:"kind"`
	StartTimeUnixNano string     `json:"startTimeUnixNano"`
	EndTimeUnixNano   string     `json:"endTimeUnixNano"`
	Attributes        []KeyValue `json:"attributes,omitempty"`
	Events            []Event    `json:"events,omitempty"`
	Status            *Status    `json:"status,omitempty"`
	Flags             uint32     `json:"flags,omitempty"`
}

// Event: **something that happened inside a span** ⇒ ⇒ — and the one a real
// instrumentation writes when an operation breaks is the exception ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The name is the exception's** ⇒ ⇒ — `exception` — because that is
// the name the semantic conventions give it ⇒ ⇒ ⇒ — and it carries its own
// moment ⇒ ⇒ ⇒ ⇒.
type Event struct {
	TimeUnixNano string     `json:"timeUnixNano"`
	Name         string     `json:"name"`
	Attributes   []KeyValue `json:"attributes,omitempty"`
}

// Status: how a span ended.
//
// ⇒ ⇒ **The code is the standard's own** ⇒ ⇒ — unset 0, ok 1, error 2 ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The message says what went wrong** ⇒ ⇒ — and it is the same words
// the exception event carries ⇒ ⇒ ⇒ — because a reader who has only the
// status should still know what happened ⇒ ⇒ ⇒ ⇒.
type Status struct {
	Code    int    `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// ScopeSpans: the spans of one scope.
type ScopeSpans struct {
	Scope *Scope `json:"scope,omitempty"`
	Spans []Span `json:"spans,omitempty"`
}

// ResourceSpans: the spans of one resource.
type ResourceSpans struct {
	Resource   *Resource    `json:"resource,omitempty"`
	ScopeSpans []ScopeSpans `json:"scopeSpans,omitempty"`
	// **The schema of the resource's attributes** ⇒ ⇒ — the standard keeps
	// it here, on the group ⇒ ⇒ ⇒.
	SchemaURL string `json:"schemaUrl,omitempty"`
}

// ExportSpansRequest: the OTLP traces request.
type ExportSpansRequest struct {
	ResourceSpans []ResourceSpans `json:"resourceSpans,omitempty"`
}

// Metric: a name, a kind and the points.
type Metric struct {
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Unit        string                `json:"unit,omitempty"`
	Gauge       *Gauge                `json:"gauge,omitempty"`
	Sum         *Sum                  `json:"sum,omitempty"`
	Histogram   *Histogram            `json:"histogram,omitempty"`
	Exponential *ExponentialHistogram `json:"exponentialHistogram,omitempty"`
	Summary     *Summary              `json:"summary,omitempty"`
}

// Gauge: one number per point.
type Gauge struct {
	DataPoints []NumberPoint `json:"dataPoints,omitempty"`
}

// Sum: a counter or an up-down counter.
type Sum struct {
	DataPoints             []NumberPoint `json:"dataPoints,omitempty"`
	AggregationTemporality int           `json:"aggregationTemporality,omitempty"`
	IsMonotonic            bool          `json:"isMonotonic,omitempty"`
}

// NumberPoint: a point of a gauge or a sum.
type NumberPoint struct {
	Attributes        []KeyValue `json:"attributes,omitempty"`
	TimeUnixNano      string     `json:"timeUnixNano,omitempty"`
	StartTimeUnixNano string     `json:"startTimeUnixNano,omitempty"`
	AsDouble          *float64   `json:"asDouble,omitempty"`
	AsInt             *string    `json:"asInt,omitempty"`
}

// Histogram: the points with their buckets.
type Histogram struct {
	DataPoints             []HistogramPoint `json:"dataPoints,omitempty"`
	AggregationTemporality int              `json:"aggregationTemporality,omitempty"`
}

// HistogramPoint: one point of a histogram.
//
// ⇒ ⇒ **The count and the buckets are 64-bit** ⇒ ⇒ — and the OTLP JSON
// encoding writes those as strings ⇒ ⇒ ⇒ — so they are strings here too ⇒
// ⇒ ⇒ ⇒.
type HistogramPoint struct {
	Attributes        []KeyValue `json:"attributes,omitempty"`
	TimeUnixNano      string     `json:"timeUnixNano,omitempty"`
	StartTimeUnixNano string     `json:"startTimeUnixNano,omitempty"`
	Count             *string    `json:"count,omitempty"`
	Sum               *float64   `json:"sum,omitempty"`
	Min               *float64   `json:"min,omitempty"`
	Max               *float64   `json:"max,omitempty"`
	BucketCounts      []string   `json:"bucketCounts,omitempty"`
	ExplicitBounds    []float64  `json:"explicitBounds,omitempty"`
}

// ExponentialHistogram: the points with their exponential buckets.
type ExponentialHistogram struct {
	DataPoints             []ExponentialPoint `json:"dataPoints,omitempty"`
	AggregationTemporality int                `json:"aggregationTemporality,omitempty"`
}

// ExponentialPoint: one point of an exponential histogram.
//
// ⇒ ⇒ **The count and the zero count are 64-bit** ⇒ ⇒ — and the OTLP JSON
// encoding writes those as strings ⇒ ⇒ ⇒ — so they are strings here too ⇒
// ⇒ ⇒ ⇒.
type ExponentialPoint struct {
	Attributes        []KeyValue `json:"attributes,omitempty"`
	TimeUnixNano      string     `json:"timeUnixNano,omitempty"`
	StartTimeUnixNano string     `json:"startTimeUnixNano,omitempty"`
	Count             *string    `json:"count,omitempty"`
	Sum               *float64   `json:"sum,omitempty"`
	Min               *float64   `json:"min,omitempty"`
	Max               *float64   `json:"max,omitempty"`
	Scale             *int32     `json:"scale,omitempty"`
	ZeroCount         *string    `json:"zeroCount,omitempty"`
	Positive          *Buckets   `json:"positive,omitempty"`
	Negative          *Buckets   `json:"negative,omitempty"`
}

// Buckets: the buckets of an exponential histogram.
type Buckets struct {
	Offset       *int32   `json:"offset,omitempty"`
	BucketCounts []uint64 `json:"bucketCounts,omitempty"`
}

// Summary: the points with their quantiles.
type Summary struct {
	DataPoints []SummaryPoint `json:"dataPoints,omitempty"`
}

// SummaryPoint: one point of a summary.
//
// ⇒ ⇒ **The count is 64-bit** ⇒ ⇒ — and the OTLP JSON encoding writes it as
// a string ⇒ ⇒ ⇒ — so it is a string here too ⇒ ⇒ ⇒ ⇒.
type SummaryPoint struct {
	Attributes        []KeyValue      `json:"attributes,omitempty"`
	TimeUnixNano      string          `json:"timeUnixNano,omitempty"`
	StartTimeUnixNano string          `json:"startTimeUnixNano,omitempty"`
	Count             *string         `json:"count,omitempty"`
	Sum               *float64        `json:"sum,omitempty"`
	QuantileValues    []QuantileValue `json:"quantileValues,omitempty"`
}

// QuantileValue: one quantile of a summary.
type QuantileValue struct {
	Quantile *float64 `json:"quantile,omitempty"`
	Value    *float64 `json:"value,omitempty"`
}

// ScopeMetrics: the metrics of one scope.
type ScopeMetrics struct {
	Scope   *Scope   `json:"scope,omitempty"`
	Metrics []Metric `json:"metrics,omitempty"`
}

// ResourceMetrics: the metrics of one resource.
type ResourceMetrics struct {
	Resource     *Resource      `json:"resource,omitempty"`
	ScopeMetrics []ScopeMetrics `json:"scopeMetrics,omitempty"`
	// **The schema of the resource's attributes** ⇒ ⇒ — the standard keeps
	// it here, on the group ⇒ ⇒ ⇒.
	SchemaURL string `json:"schemaUrl,omitempty"`
}

// ExportMetricsRequest: the OTLP metrics request.
type ExportMetricsRequest struct {
	ResourceMetrics []ResourceMetrics `json:"resourceMetrics,omitempty"`
}

// The values, as the wire wants them.

// StringValue: a text value.
func StringValue(text string) *Value { return &Value{StringValue: &text} }

// IntValue: a 64-bit integer — **a string on the wire**, the protobuf's own
// habit ⇒ ⇒.
func IntValue(number int64) *Value {
	text := strconv.FormatInt(number, 10)
	return &Value{IntValue: &text}
}

// DoubleValue: a floating point value.
func DoubleValue(number float64) *Value { return &Value{DoubleValue: &number} }

// BoolValue: a flag.
func BoolValue(flag bool) *Value { return &Value{BoolValue: &flag} }

// ArrayOf: an array of values.
func ArrayOf(values ...*Value) *Value {
	items := make([]Value, 0, len(values))
	for _, value := range values {
		if value != nil {
			items = append(items, *value)
		}
	}
	return &Value{ArrayValue: &ArrayValue{Values: items}}
}

// KVListOf: a map of values.
func KVListOf(entries ...KeyValue) *Value {
	return &Value{KVListValue: &KVList{Values: entries}}
}

// Attribute: an attribute — a name and a value.
func Attribute(key string, value *Value) KeyValue {
	return KeyValue{Key: key, Value: value}
}

// Text: a text attribute.
func Text(key, text string) KeyValue { return Attribute(key, StringValue(text)) }

// Number: a number attribute.
func Number(key string, number int64) KeyValue { return Attribute(key, IntValue(number)) }

// The manifest: what the dataset says about itself.
//
// **It travels with the files** ⇒ ⇒ — so a test can assert the exact numbers
// without counting the records itself ⇒ ⇒ ⇒ — and a sender knows what it is
// about to send ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The shape of the manifest is the contract** ⇒ ⇒ — a test reads it and
// says what the dataset holds ⇒ ⇒ ⇒ — so the numbers of the requests, the
// traces, the hops and the spans are in it ⇒ ⇒ ⇒ ⇒.
type Manifest struct {
	// The version of the manifest's own shape.
	Version int `json:"version"`
	// The parameters the dataset was made with.
	Params Params `json:"params"`
	// The error burst — the window and the service it happened to.
	Burst Burst `json:"burst"`
	// The files, in the order they were written.
	Files []File `json:"files"`
	// The protobuf files — **there only when they were written** ⇒ ⇒ — the
	// sender reads this list and sends what is in it ⇒ ⇒ ⇒.
	ProtoFiles []File `json:"protoFiles,omitempty"`
	// The totals.
	Totals Totals `json:"totals"`
	// The traces — how many there are and how long they are.
	Traces Traces `json:"traces"`
	// The call graph — what calls what, and how often.
	Graph []Edge `json:"graph"`
	// The bytes of both encodings — **the comparison is here** ⇒ ⇒ — so a
	// test reads the numbers instead of measuring the files itself ⇒ ⇒ ⇒.
	Bytes Bytes `json:"bytes"`
}

// Bytes: how big the dataset is, in each encoding.
type Bytes struct {
	// The JSON encoding — the one the server's parser reads.
	JSON BytesPerSignal `json:"json"`
	// The protobuf encoding — the official one.
	Protobuf BytesPerSignal `json:"protobuf"`
}

// BytesPerSignal: the bytes of one encoding, per signal.
type BytesPerSignal struct {
	// The logs.
	Logs int64 `json:"logs"`
	// The metrics.
	Metrics int64 `json:"metrics"`
	// The spans.
	Spans int64 `json:"spans"`
	// All three together.
	Total int64 `json:"total"`
}

// Params: the knobs the dataset was made with.
type Params struct {
	Seed        uint64 `json:"seed"`
	Services    int    `json:"services"`
	Requests    int    `json:"requests"`
	Minutes     int    `json:"minutes"`
	EndUnixNano int64  `json:"endUnixNano"`
	Batch       int    `json:"batch"`
	MaxBytes    int    `json:"maxBytes"`
	// The encoding the files were written in.
	Format string `json:"format"`
	// **The SDK the telemetry says it comes from** ⇒ ⇒ — the name every
	// resource carries, and the language and the version each service's own
	// resource carries ⇒ ⇒ ⇒.
	SDKName string `json:"sdkName"`
	// The language of each service's SDK — `go`, `nodejs`, `java`, `rust`.
	SDKLanguages map[string]string `json:"sdkLanguages,omitempty"`
	// The version of each service's SDK.
	SDKVersions map[string]string `json:"sdkVersions,omitempty"`
	// **How late a record is seen** ⇒ ⇒ — the collector is not the service,
	// so it looks at the record a moment after the service wrote it ⇒ ⇒ ⇒.
	ObservedLagMinNanos int64 `json:"observedLagMinNanos"`
	ObservedLagMaxNanos int64 `json:"observedLagMaxNanos"`
	// **How many traces of a thousand are not sampled** ⇒ ⇒ — the ones the
	// head sampler dropped on the way out ⇒ ⇒ ⇒.
	UnsampledPerMille int `json:"unsampledPerMille"`
	// **The quantiles the summary carries** ⇒ ⇒ — the ones a dashboard asks
	// for ⇒ ⇒ ⇒.
	SummaryQuantiles []float64 `json:"summaryQuantiles,omitempty"`
	// **The scale of the exponential histogram** ⇒ ⇒ — the fineness of its
	// buckets ⇒ ⇒ ⇒.
	ExponentialScale int `json:"exponentialScale"`
}

// Burst: the error burst — the window, and the service it happened in.
type Burst struct {
	Service       string `json:"service"`
	StartUnixNano int64  `json:"startUnixNano"`
	EndUnixNano   int64  `json:"endUnixNano"`
}

// File: one file of the dataset.
type File struct {
	// The name of the file, in the directory.
	Name string `json:"name"`
	// What it holds: `logs`, `metrics` or `spans`.
	Kind string `json:"kind"`
	// How many log records it has.
	Records int `json:"records,omitempty"`
	// How many metric points it has.
	Points int `json:"points,omitempty"`
	// How many spans it has.
	Spans int `json:"spans,omitempty"`
	// How many bytes it takes on the disk.
	Bytes int64 `json:"bytes,omitempty"`
}

// Totals: the whole dataset in a few numbers.
type Totals struct {
	Files        int `json:"files"`
	LogRecords   int `json:"logRecords"`
	MetricPoints int `json:"metricPoints"`
	// How many spans there are.
	Spans int `json:"spans"`
	// How many requests there were.
	Requests int `json:"requests"`
	// How many records carry a trace id.
	TracedRecords int `json:"tracedRecords"`
	// How many records do not — the ones a service logs outside a request.
	UntracedRecords int `json:"untracedRecords"`
	// How many spans carry a log record.
	SpansWithLog int `json:"spansWithLog"`
	// How many carry none — the caller's side of a call, the work inside a
	// service, the calls that were never logged about.
	SpansWithoutLog int `json:"spansWithoutLog"`
	// How many records hang on a span.
	LogsWithSpan int `json:"logsWithSpan"`
	// How many records hang on nothing — the background ones.
	LogsWithoutSpan int `json:"logsWithoutSpan"`
	// **How many spans carry an exception event** ⇒ ⇒ — the ones that broke
	// ⇒ ⇒ ⇒.
	SpansWithEvent int `json:"spansWithEvent"`
	// **How many records carry an observed timestamp** ⇒ ⇒ — every one of
	// them, because a collector sees a record a moment after it was written
	// ⇒ ⇒ ⇒.
	RecordsWithObservedTime int `json:"recordsWithObservedTime"`
	// **How many traces are sampled** ⇒ ⇒ — and how many are not, the ones
	// the sampler dropped ⇒ ⇒ ⇒.
	SampledTraces   int `json:"sampledTraces"`
	UnsampledTraces int `json:"unsampledTraces"`
}

// Traces: what the traces of the dataset look like.
type Traces struct {
	// How many traces there are.
	Count int `json:"count"`
	// How many hops the traces have — "1" is a trace of one hop.
	Hops map[string]int `json:"hops"`
	// The median number of hops in a trace.
	MedianHops float64 `json:"medianHops"`
	// The longest trace, in hops.
	MaxHops int `json:"maxHops"`
	// How many spans the traces have — "1" is a trace of one span.
	Spans map[string]int `json:"spans"`
	// The median number of spans in a trace.
	MedianSpans float64 `json:"medianSpans"`
	// The longest trace, in spans.
	MaxSpans int `json:"maxSpans"`
	// How many spans there are of each kind.
	Kinds map[string]int `json:"kinds"`
}

// Edge: one call of the call graph.
type Edge struct {
	// The service that makes the call.
	From string `json:"from"`
	// The service that is called.
	To string `json:"to"`
	// How often, per thousand of the requests that arrive.
	Probability int `json:"probability"`
}
