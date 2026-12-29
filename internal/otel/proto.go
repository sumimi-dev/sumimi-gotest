package otel

import (
	"encoding/base64"
	"encoding/hex"
	"strconv"

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	commonv1 "go.opentelemetry.io/proto/otlp/common/v1"
	datalogsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	datametricsv1 "go.opentelemetry.io/proto/otlp/metrics/v1"
	resourcev1 "go.opentelemetry.io/proto/otlp/resource/v1"
	datatracev1 "go.opentelemetry.io/proto/otlp/trace/v1"
	"google.golang.org/protobuf/proto"
)

// The protobuf encoding of the same dataset.
//
// **The official definitions are the ones used here** ⇒ ⇒ — the OTLP proto
// module's own generated code, not a hand-written copy of it ⇒ ⇒ ⇒ — so the
// bytes this package writes are the bytes an OpenTelemetry collector would
// write, and a decoder that reads them can be checked against this encoder
// ⇒ ⇒ ⇒ ⇒.
//
// **The structs are made from the same memory the JSON is made from** ⇒ ⇒ —
// the dataset holds its records once, and each encoding is a shape of that
// one ⇒ ⇒ ⇒ — so the two encodings cannot drift apart ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The ids are the one thing that changes shape** ⇒ ⇒ — the JSON
// spelling of a trace id is text and the protobuf spelling is bytes ⇒ ⇒ ⇒ —
// so the ids are decoded on the way in, and the two spellings mean the same
// bytes ⇒ ⇒ ⇒ ⇒.

// The content types of the two encodings.
//
// ⇒ ⇒ **The protobuf one is the spec's own** ⇒ ⇒ — `application/x-protobuf`
// ⇒ ⇒ ⇒ — and the JSON one is the OTLP JSON encoding's own ⇒ ⇒ ⇒ ⇒.
const (
	ContentTypeJSON     = "application/json"
	ContentTypeProtobuf = "application/x-protobuf"
)

// The formats a dataset can be written in.
//
// **The JSON one is the default** ⇒ ⇒ — it is the encoding the server's
// parser reads today ⇒ ⇒ ⇒ — and the protobuf one is there to be measured
// against it, and to be a second opinion on the decoding ⇒ ⇒ ⇒ ⇒.
const (
	FormatJSON     = "json"
	FormatProtobuf = "protobuf"
	FormatBoth     = "both"
)

// protoLogs: **the logs of one batch, in the official protobuf shapes**.
func protoLogs(batch ExportLogsRequest) *collectorlogsv1.ExportLogsServiceRequest {
	out := &collectorlogsv1.ExportLogsServiceRequest{}
	for _, group := range batch.ResourceLogs {
		entry := &datalogsv1.ResourceLogs{
			Resource:  protoResource(group.Resource),
			SchemaUrl: schemaURLOf(group.Resource),
		}
		for _, scope := range group.ScopeLogs {
			scopeLogs := &datalogsv1.ScopeLogs{Scope: protoScope(scope.Scope)}
			for _, record := range scope.LogRecords {
				scopeLogs.LogRecords = append(scopeLogs.LogRecords, protoLogRecord(record))
			}
			entry.ScopeLogs = append(entry.ScopeLogs, scopeLogs)
		}
		out.ResourceLogs = append(out.ResourceLogs, entry)
	}
	return out
}

// protoLogRecord: **one record, in the protobuf's shape**.
//
// ⇒ ⇒ **The moments are numbers here** ⇒ ⇒ — a `fixed64` of nanoseconds, not
// the JSON encoding's decimal text ⇒ ⇒ ⇒ — so the text is read and the
// number is put in its place ⇒ ⇒ ⇒ ⇒.
func protoLogRecord(record LogRecord) *datalogsv1.LogRecord {
	return &datalogsv1.LogRecord{
		TimeUnixNano:         uint64Of(record.TimeUnixNano),
		ObservedTimeUnixNano: uint64Of(record.ObservedTimeUnixNano),
		SeverityNumber:       datalogsv1.SeverityNumber(record.SeverityNumber),
		SeverityText:         record.SeverityText,
		Body:                 protoValue(record.Body),
		Attributes:           protoAttributes(record.Attributes),
		Flags:                record.Flags,
		TraceId:              idBytes(record.TraceID),
		SpanId:               idBytes(record.SpanID),
	}
}

// protoSpans: **the spans of one batch, in the official protobuf shapes**.
func protoSpans(batch ExportSpansRequest) *collectortracev1.ExportTraceServiceRequest {
	out := &collectortracev1.ExportTraceServiceRequest{}
	for _, group := range batch.ResourceSpans {
		entry := &datatracev1.ResourceSpans{
			Resource:  protoResource(group.Resource),
			SchemaUrl: schemaURLOf(group.Resource),
		}
		for _, scope := range group.ScopeSpans {
			scopeSpans := &datatracev1.ScopeSpans{Scope: protoScope(scope.Scope)}
			for _, span := range scope.Spans {
				scopeSpans.Spans = append(scopeSpans.Spans, protoSpan(span))
			}
			entry.ScopeSpans = append(entry.ScopeSpans, scopeSpans)
		}
		out.ResourceSpans = append(out.ResourceSpans, entry)
	}
	return out
}

// protoSpan: **one span, in the protobuf's shape**.
//
// ⇒ ⇒ **The ids are bytes** ⇒ ⇒ — a trace id is sixteen of them, a span id
// eight ⇒ ⇒ ⇒ — and the JSON spelling is text, so it is read on the way in
// ⇒ ⇒ ⇒ ⇒.
func protoSpan(span Span) *datatracev1.Span {
	out := &datatracev1.Span{
		TraceId:           idBytes(span.TraceID),
		SpanId:            idBytes(span.SpanID),
		ParentSpanId:      idBytes(span.ParentSpanID),
		Name:              span.Name,
		Kind:              datatracev1.Span_SpanKind(span.Kind),
		StartTimeUnixNano: uint64Of(span.StartTimeUnixNano),
		EndTimeUnixNano:   uint64Of(span.EndTimeUnixNano),
		Attributes:        protoAttributes(span.Attributes),
		Flags:             span.Flags,
	}
	if span.Status != nil {
		out.Status = &datatracev1.Status{
			Message: span.Status.Message,
			Code:    datatracev1.Status_StatusCode(span.Status.Code),
		}
	}
	for _, event := range span.Events {
		out.Events = append(out.Events, protoEvent(event))
	}
	return out
}

// protoEvent: **one event of a span, in the protobuf's shape**.
//
// ⇒ ⇒ **The moment is a number here** ⇒ ⇒ — the JSON encoding writes it as
// decimal text and the protobuf as a `fixed64` ⇒ ⇒ ⇒ — so the text is read
// on the way in ⇒ ⇒ ⇒ ⇒.
func protoEvent(event Event) *datatracev1.Span_Event {
	return &datatracev1.Span_Event{
		TimeUnixNano: uint64Of(event.TimeUnixNano),
		Name:         event.Name,
		Attributes:   protoAttributes(event.Attributes),
	}
}

// protoMetrics: **the metrics of one batch, in the official protobuf
// shapes**.
func protoMetrics(batch ExportMetricsRequest) *collectormetricsv1.ExportMetricsServiceRequest {
	out := &collectormetricsv1.ExportMetricsServiceRequest{}
	for _, group := range batch.ResourceMetrics {
		entry := &datametricsv1.ResourceMetrics{
			Resource:  protoResource(group.Resource),
			SchemaUrl: schemaURLOf(group.Resource),
		}
		for _, scope := range group.ScopeMetrics {
			scopeMetrics := &datametricsv1.ScopeMetrics{Scope: protoScope(scope.Scope)}
			for _, metric := range scope.Metrics {
				scopeMetrics.Metrics = append(scopeMetrics.Metrics, protoMetric(metric))
			}
			entry.ScopeMetrics = append(entry.ScopeMetrics, scopeMetrics)
		}
		out.ResourceMetrics = append(out.ResourceMetrics, entry)
	}
	return out
}

// protoMetric: **one metric, in the protobuf's shape**.
//
// ⇒ ⇒ **The kind is a oneof in the protobuf** ⇒ ⇒ — a gauge, a sum, a
// histogram, an exponential histogram or a summary, and only one of them can
// be there ⇒ ⇒ ⇒ — so the one that is there is the one that goes in ⇒ ⇒ ⇒ ⇒.
func protoMetric(metric Metric) *datametricsv1.Metric {
	out := &datametricsv1.Metric{
		Name:        metric.Name,
		Description: metric.Description,
		Unit:        metric.Unit,
	}
	switch {
	case metric.Gauge != nil:
		gauge := &datametricsv1.Gauge{}
		for _, point := range metric.Gauge.DataPoints {
			gauge.DataPoints = append(gauge.DataPoints, protoNumberPoint(point))
		}
		out.Data = &datametricsv1.Metric_Gauge{Gauge: gauge}
	case metric.Sum != nil:
		sum := &datametricsv1.Sum{
			AggregationTemporality: datametricsv1.AggregationTemporality(metric.Sum.AggregationTemporality),
			IsMonotonic:            metric.Sum.IsMonotonic,
		}
		for _, point := range metric.Sum.DataPoints {
			sum.DataPoints = append(sum.DataPoints, protoNumberPoint(point))
		}
		out.Data = &datametricsv1.Metric_Sum{Sum: sum}
	case metric.Histogram != nil:
		histogram := &datametricsv1.Histogram{
			AggregationTemporality: datametricsv1.AggregationTemporality(metric.Histogram.AggregationTemporality),
		}
		for _, point := range metric.Histogram.DataPoints {
			histogram.DataPoints = append(histogram.DataPoints, protoHistogramPoint(point))
		}
		out.Data = &datametricsv1.Metric_Histogram{Histogram: histogram}
	case metric.Exponential != nil:
		exponential := &datametricsv1.ExponentialHistogram{
			AggregationTemporality: datametricsv1.AggregationTemporality(metric.Exponential.AggregationTemporality),
		}
		for _, point := range metric.Exponential.DataPoints {
			exponential.DataPoints = append(exponential.DataPoints, protoExponentialPoint(point))
		}
		out.Data = &datametricsv1.Metric_ExponentialHistogram{ExponentialHistogram: exponential}
	case metric.Summary != nil:
		summary := &datametricsv1.Summary{}
		for _, point := range metric.Summary.DataPoints {
			summary.DataPoints = append(summary.DataPoints, protoSummaryPoint(point))
		}
		out.Data = &datametricsv1.Metric_Summary{Summary: summary}
	}
	return out
}

// protoNumberPoint: **one point of a gauge or a sum**.
func protoNumberPoint(point NumberPoint) *datametricsv1.NumberDataPoint {
	out := &datametricsv1.NumberDataPoint{
		Attributes:        protoAttributes(point.Attributes),
		StartTimeUnixNano: uint64Of(point.StartTimeUnixNano),
		TimeUnixNano:      uint64Of(point.TimeUnixNano),
	}
	switch {
	case point.AsDouble != nil:
		out.Value = &datametricsv1.NumberDataPoint_AsDouble{AsDouble: *point.AsDouble}
	case point.AsInt != nil:
		number, err := strconv.ParseInt(*point.AsInt, 10, 64)
		if err == nil {
			out.Value = &datametricsv1.NumberDataPoint_AsInt{AsInt: number}
		}
	}
	return out
}

// protoHistogramPoint: **one point of a histogram**.
//
// ⇒ ⇒ **The counts are numbers here** ⇒ ⇒ — the JSON encoding writes them as
// decimal text, the protobuf writes them as `fixed64` ⇒ ⇒ ⇒ — so the text is
// read on the way in ⇒ ⇒ ⇒ ⇒.
func protoHistogramPoint(point HistogramPoint) *datametricsv1.HistogramDataPoint {
	out := &datametricsv1.HistogramDataPoint{
		Attributes:        protoAttributes(point.Attributes),
		StartTimeUnixNano: uint64Of(point.StartTimeUnixNano),
		TimeUnixNano:      uint64Of(point.TimeUnixNano),
		Count:             uint64Of(textOf(point.Count)),
		Sum:               point.Sum,
		Min:               point.Min,
		Max:               point.Max,
		ExplicitBounds:    point.ExplicitBounds,
	}
	for _, count := range point.BucketCounts {
		out.BucketCounts = append(out.BucketCounts, uint64Of(count))
	}
	return out
}

// protoExponentialPoint: **one point of an exponential histogram**.
func protoExponentialPoint(point ExponentialPoint) *datametricsv1.ExponentialHistogramDataPoint {
	out := &datametricsv1.ExponentialHistogramDataPoint{
		Attributes:        protoAttributes(point.Attributes),
		StartTimeUnixNano: uint64Of(point.StartTimeUnixNano),
		TimeUnixNano:      uint64Of(point.TimeUnixNano),
		Count:             uint64Of(textOf(point.Count)),
		Sum:               point.Sum,
		Min:               point.Min,
		Max:               point.Max,
		ZeroCount:         uint64Of(textOf(point.ZeroCount)),
	}
	if point.Scale != nil {
		out.Scale = *point.Scale
	}
	out.Positive = protoBuckets(point.Positive)
	out.Negative = protoBuckets(point.Negative)
	return out
}

// protoBuckets: **one side of an exponential histogram's buckets**.
func protoBuckets(buckets *Buckets) *datametricsv1.ExponentialHistogramDataPoint_Buckets {
	if buckets == nil {
		return nil
	}
	out := &datametricsv1.ExponentialHistogramDataPoint_Buckets{
		BucketCounts: buckets.BucketCounts,
	}
	if buckets.Offset != nil {
		out.Offset = *buckets.Offset
	}
	return out
}

// protoSummaryPoint: **one point of a summary**.
func protoSummaryPoint(point SummaryPoint) *datametricsv1.SummaryDataPoint {
	out := &datametricsv1.SummaryDataPoint{
		Attributes:        protoAttributes(point.Attributes),
		StartTimeUnixNano: uint64Of(point.StartTimeUnixNano),
		TimeUnixNano:      uint64Of(point.TimeUnixNano),
		Count:             uint64Of(textOf(point.Count)),
	}
	if point.Sum != nil {
		out.Sum = *point.Sum
	}
	for _, quantile := range point.QuantileValues {
		value := &datametricsv1.SummaryDataPoint_ValueAtQuantile{}
		if quantile.Quantile != nil {
			value.Quantile = *quantile.Quantile
		}
		if quantile.Value != nil {
			value.Value = *quantile.Value
		}
		out.QuantileValues = append(out.QuantileValues, value)
	}
	return out
}

// protoResource: **the resource, in the protobuf's shape**.
func protoResource(resource *Resource) *resourcev1.Resource {
	if resource == nil {
		return nil
	}
	return &resourcev1.Resource{Attributes: protoAttributes(resource.Attributes)}
}

// protoScope: **the scope, in the protobuf's shape**.
func protoScope(scope *Scope) *commonv1.InstrumentationScope {
	if scope == nil {
		return nil
	}
	return &commonv1.InstrumentationScope{
		Name:       scope.Name,
		Version:    scope.Version,
		Attributes: protoAttributes(scope.Attributes),
	}
}

// protoAttributes: **the attributes, in the protobuf's shape**.
func protoAttributes(attributes []KeyValue) []*commonv1.KeyValue {
	if len(attributes) == 0 {
		return nil
	}
	out := make([]*commonv1.KeyValue, 0, len(attributes))
	for _, attribute := range attributes {
		out = append(out, &commonv1.KeyValue{
			Key:   attribute.Key,
			Value: protoValue(attribute.Value),
		})
	}
	return out
}

// protoValue: **one attribute value, in the protobuf's shape**.
//
// ⇒ ⇒ **The kinds are the same ones** ⇒ ⇒ — a string, an int, a double, a
// bool, an array, a map and bytes ⇒ ⇒ ⇒ — and each one is the protobuf's own
// field for it ⇒ ⇒ ⇒ ⇒.
func protoValue(value *Value) *commonv1.AnyValue {
	if value == nil {
		return nil
	}
	switch {
	case value.StringValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_StringValue{StringValue: *value.StringValue}}
	case value.IntValue != nil:
		number, err := strconv.ParseInt(*value.IntValue, 10, 64)
		if err != nil {
			return nil
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_IntValue{IntValue: number}}
	case value.DoubleValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_DoubleValue{DoubleValue: *value.DoubleValue}}
	case value.BoolValue != nil:
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_BoolValue{BoolValue: *value.BoolValue}}
	case value.ArrayValue != nil:
		values := make([]*commonv1.AnyValue, 0, len(value.ArrayValue.Values))
		for index := range value.ArrayValue.Values {
			values = append(values, protoValue(&value.ArrayValue.Values[index]))
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_ArrayValue{ArrayValue: &commonv1.ArrayValue{Values: values}}}
	case value.KVListValue != nil:
		entries := make([]*commonv1.KeyValue, 0, len(value.KVListValue.Values))
		for _, entry := range value.KVListValue.Values {
			entries = append(entries, &commonv1.KeyValue{Key: entry.Key, Value: protoValue(entry.Value)})
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_KvlistValue{KvlistValue: &commonv1.KeyValueList{Values: entries}}}
	case value.BytesValue != nil:
		raw, err := base64.StdEncoding.DecodeString(*value.BytesValue)
		if err != nil {
			return nil
		}
		return &commonv1.AnyValue{Value: &commonv1.AnyValue_BytesValue{BytesValue: raw}}
	}
	return nil
}

// schemaURLOf: **the schema url of a resource** — it belongs to the group in
// the protobuf, not to the resource itself ⇒ ⇒ ⇒.
func schemaURLOf(resource *Resource) string {
	if resource == nil {
		return ""
	}
	return resource.SchemaURL
}

// idBytes: **the bytes of an id** — the two spellings, read on their own
// terms.
//
// ⇒ ⇒ **The spellings have their own lengths** ⇒ ⇒ — a trace id is
// thirty-two hex characters or twenty-four base64 ones, a span id is sixteen
// or twelve ⇒ ⇒ ⇒ — so the length says which spelling it is, and no id is
// ever read the wrong way ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The two spellings are the same bytes** ⇒ ⇒ — the logs write base64
// and the spans write hex, and the protobuf wants the bytes themselves ⇒ ⇒
// ⇒ — so one id is one id in both files ⇒ ⇒ ⇒ ⇒.
func idBytes(id string) []byte {
	if id == "" {
		return nil
	}
	if len(id) == 32 || len(id) == 16 {
		if raw, err := hex.DecodeString(id); err == nil {
			return raw
		}
	}
	if len(id) == 24 || len(id) == 12 {
		if raw, err := base64.StdEncoding.DecodeString(id); err == nil {
			return raw
		}
	}
	return nil
}

// uint64Of: **a number written in a string** — the JSON encoding's habit,
// read on the way to the protobuf's number ⇒ ⇒ ⇒.
func uint64Of(text string) uint64 {
	if text == "" {
		return 0
	}
	number, err := strconv.ParseUint(text, 10, 64)
	if err != nil {
		return 0
	}
	return number
}

// textOf: **a number written in a string, or nothing**.
func textOf(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

// protoBytesOf: **how many bytes the protobuf encoding of a message takes**.
func protoBytesOf(message proto.Message) int64 {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return 0
	}
	return int64(len(encoded))
}

// protoFilesOf: **the names the protobuf files have** — the kind and a
// counter, with the protobuf's own suffix ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The suffix is what tells them apart** ⇒ ⇒ — the JSON files end in
// `.json` and these end in `.pb` ⇒ ⇒ ⇒ — so both encodings can sit in one
// directory ⇒ ⇒ ⇒ ⇒.
func protoFileName(kind string, index int) string {
	return kind + "-" + padIndex(index) + ".pb"
}

// protoLogCount: **how many records a protobuf batch carries**.
func protoLogCount(batch *collectorlogsv1.ExportLogsServiceRequest) int {
	count := 0
	for _, group := range batch.GetResourceLogs() {
		for _, scope := range group.GetScopeLogs() {
			count += len(scope.GetLogRecords())
		}
	}
	return count
}

// protoSpanCount: **how many spans a protobuf batch carries**.
func protoSpanCount(batch *collectortracev1.ExportTraceServiceRequest) int {
	count := 0
	for _, group := range batch.GetResourceSpans() {
		for _, scope := range group.GetScopeSpans() {
			count += len(scope.GetSpans())
		}
	}
	return count
}

// protoMetricPointCount: **how many points a protobuf batch carries**.
func protoMetricPointCount(batch *collectormetricsv1.ExportMetricsServiceRequest) int {
	count := 0
	for _, group := range batch.GetResourceMetrics() {
		for _, scope := range group.GetScopeMetrics() {
			for _, metric := range scope.GetMetrics() {
				switch data := metric.GetData().(type) {
				case *datametricsv1.Metric_Gauge:
					count += len(data.Gauge.GetDataPoints())
				case *datametricsv1.Metric_Sum:
					count += len(data.Sum.GetDataPoints())
				case *datametricsv1.Metric_Histogram:
					count += len(data.Histogram.GetDataPoints())
				case *datametricsv1.Metric_ExponentialHistogram:
					count += len(data.ExponentialHistogram.GetDataPoints())
				case *datametricsv1.Metric_Summary:
					count += len(data.Summary.GetDataPoints())
				}
			}
		}
	}
	return count
}
