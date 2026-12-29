package otel

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// bucketIndexOf: **the bucket a value falls into** — the standard's own rule,
// written out here so the check does not lean on the generator's own
// arithmetic.
func bucketIndexOf(value float64, scale int) int {
	if value <= 0 {
		return -1
	}
	base := math.Pow(2, math.Pow(2, -float64(scale)))
	return int(math.Ceil(math.Log(value)/math.Log(base))) - 1
}

// The tests here are about **the facts a real collector sends** ⇒ ⇒ — the
// ones the generator writes today, the ones it does not, and the ones that
// have to agree with each other ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **Every one of them is checked in the output** ⇒ ⇒ — not in the code,
// and not in the intent ⇒ ⇒ ⇒ — because a fact that is in the code and not
// in the files is not a fact of the dataset ⇒ ⇒ ⇒ ⇒.

// A span, flattened — **the span, its events and its flags** ⇒ ⇒.
type fullSpan struct {
	service string
	trace   string
	id      string
	parent  string
	kind    int
	start   int64
	end     int64
	status  int
	message string
	flags   uint32
	events  []Event
	strings map[string]string
	numbers map[string]int64
}

// flattenFullSpans: **every span of the dataset**, with its events.
func flattenFullSpans(dataset *Dataset) []fullSpan {
	var out []fullSpan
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
					message := ""
					if span.Status != nil {
						status = span.Status.Code
						message = span.Status.Message
					}
					out = append(out, fullSpan{
						service: service,
						trace:   span.TraceID,
						id:      span.SpanID,
						parent:  span.ParentSpanID,
						kind:    span.Kind,
						start:   start,
						end:     end,
						status:  status,
						message: message,
						flags:   span.Flags,
						events:  span.Events,
						strings: text,
						numbers: numbers,
					})
				}
			}
		}
	}
	return out
}

// everyResource: **every resource of the dataset** — the logs', the metrics'
// and the spans' ⇒ ⇒.
func everyResource(dataset *Dataset) []*Resource {
	var out []*Resource
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			out = append(out, group.Resource)
		}
	}
	for _, batch := range dataset.Metrics {
		for _, group := range batch.ResourceMetrics {
			out = append(out, group.Resource)
		}
	}
	for _, batch := range dataset.Spans {
		for _, group := range batch.ResourceSpans {
			out = append(out, group.Resource)
		}
	}
	return out
}

// TestTheResourcesCarryTheSDK: **every resource says which SDK wrote it** ⇒
// ⇒ — the name, the language and the version ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The three of them are never empty** ⇒ ⇒ — a resource with a blank
// one is not what an OpenTelemetry SDK writes ⇒ ⇒ ⇒ — and the same service
// says the same thing on every one of its resources ⇒ ⇒ ⇒ ⇒.
func TestTheResourcesCarryTheSDK(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	resources := everyResource(dataset)
	if len(resources) == 0 {
		t.Fatal("the dataset has no resources")
	}
	byService := map[string]map[string]string{}
	for _, resource := range resources {
		service := resourceText(resource, "service.name")
		for _, key := range []string{"telemetry.sdk.name", "telemetry.sdk.language", "telemetry.sdk.version"} {
			value := resourceText(resource, key)
			if value == "" {
				t.Errorf("the resource of %s has no %s", service, key)
				continue
			}
			if _, ok := byService[service]; !ok {
				byService[service] = map[string]string{}
			}
			if seen, ok := byService[service][key]; ok && seen != value {
				t.Errorf("the resources of %s say %s is %q and %q", service, key, seen, value)
			}
			byService[service][key] = value
		}
	}
	if len(byService) == 0 {
		t.Error("no resource names a service")
	}
	t.Logf("%d resources, %d services, the SDK of %s is %s %s",
		len(resources), len(byService),
		dataset.Manifest.Params.SDKLanguages["web-frontend"],
		dataset.Manifest.Params.SDKName,
		dataset.Manifest.Params.SDKVersions["web-frontend"])
}

// TestTheRecordsAreSeenLate: **a collector sees a record a moment after the
// service wrote it** ⇒ ⇒.
//
// ⇒ ⇒ **The observed moment is never before the moment of the record** ⇒ ⇒
// — a collector cannot see the future ⇒ ⇒ ⇒ — and the lag is a few
// milliseconds, and it is not the same one twice ⇒ ⇒ ⇒ ⇒.
func TestTheRecordsAreSeenLate(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	records := flatten(dataset)
	if len(records) == 0 {
		t.Fatal("the dataset has no records")
	}
	lags := map[int64]bool{}
	withObserved := 0
	for _, record := range records {
		if record.record.ObservedTimeUnixNano == "" {
			t.Errorf("the record of %s has no observed moment", record.service)
			continue
		}
		withObserved++
		observed, err := strconv.ParseInt(record.record.ObservedTimeUnixNano, 10, 64)
		if err != nil {
			t.Fatalf("the moment %q is not a number", record.record.ObservedTimeUnixNano)
		}
		if observed < record.at {
			t.Errorf("the record of %s is seen at %d, before it was written at %d",
				record.service, observed, record.at)
			continue
		}
		lag := observed - record.at
		if lag < observedLagMin || lag >= observedLagMax {
			t.Errorf("the record of %s was seen %d ns late", record.service, lag)
		}
		lags[lag] = true
	}
	if len(lags) < 100 {
		t.Errorf("only %d different lags among %d records", len(lags), withObserved)
	}
	if withObserved != dataset.Manifest.Totals.RecordsWithObservedTime {
		t.Errorf("%d records carry an observed moment, the manifest says %d",
			withObserved, dataset.Manifest.Totals.RecordsWithObservedTime)
	}
	t.Logf("%d records, %d different lags, from %d ns to %d ns",
		withObserved, len(lags), observedLagMin, observedLagMax)
}

// TestTheFailedSpansCarryTheException: **a span that broke carries the
// exception** ⇒ ⇒ — and only a span that broke ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **There is exactly one event, and it is the exception** ⇒ ⇒ — the name
// the semantic conventions give it, and the type, the message and the stack
// trace of the thing that broke ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The event happened inside the span** ⇒ ⇒ — its own moment is
// between the span's own two moments ⇒ ⇒ ⇒ ⇒.
func TestTheFailedSpansCarryTheException(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	spans := flattenFullSpans(dataset)
	if len(spans) == 0 {
		t.Fatal("the dataset has no spans")
	}
	failed := 0
	withEvent := 0
	for _, span := range spans {
		if span.status != statusError {
			if len(span.events) > 0 {
				t.Errorf("the span %q is not in error and carries %d events", span.id, len(span.events))
			}
			continue
		}
		failed++
		if len(span.events) != 1 {
			t.Errorf("the failed span %q carries %d events", span.id, len(span.events))
			continue
		}
		withEvent++
		event := span.events[0]
		if event.Name != "exception" {
			t.Errorf("the event of the span %q is named %q", span.id, event.Name)
		}
		text := map[string]string{}
		for _, attribute := range event.Attributes {
			if attribute.Value != nil && attribute.Value.StringValue != nil {
				text[attribute.Key] = *attribute.Value.StringValue
			}
		}
		for _, key := range []string{"exception.type", "exception.message", "exception.stacktrace"} {
			if text[key] == "" {
				t.Errorf("the event of the span %q has no %s", span.id, key)
			}
		}
		moment, err := strconv.ParseInt(event.TimeUnixNano, 10, 64)
		if err != nil {
			t.Fatalf("the moment %q is not a number", event.TimeUnixNano)
		}
		if moment < span.start || moment > span.end {
			t.Errorf("the event of the span %q is at %d, outside the span", span.id, moment)
		}
	}
	if failed == 0 {
		t.Error("no span failed, so no exception was checked")
	}
	if withEvent != dataset.Manifest.Totals.SpansWithEvent {
		t.Errorf("%d spans carry an event, the manifest says %d", withEvent, dataset.Manifest.Totals.SpansWithEvent)
	}
	t.Logf("%d spans in error, %d of them carry the exception", failed, withEvent)
}

// TestTheStatusSaysWhatWentWrong: **the status message and the exception
// say the same thing** ⇒ ⇒ — because they are about the same failure ⇒ ⇒ ⇒.
func TestTheStatusSaysWhatWentWrong(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	for _, span := range flattenFullSpans(dataset) {
		if span.status != statusError {
			if span.message != "" {
				t.Errorf("the span %q is not in error and says %q", span.id, span.message)
			}
			continue
		}
		if span.message == "" {
			t.Errorf("the failed span %q says nothing", span.id)
			continue
		}
		if len(span.events) != 1 {
			continue
		}
		text := map[string]string{}
		for _, attribute := range span.events[0].Attributes {
			if attribute.Value != nil && attribute.Value.StringValue != nil {
				text[attribute.Key] = *attribute.Value.StringValue
			}
		}
		if text["exception.message"] != span.message {
			t.Errorf("the span %q says %q and its exception says %q",
				span.id, span.message, text["exception.message"])
		}
	}
}

// TestTheFlagsAreTheTraceFlags: **the flags are the trace's own** ⇒ ⇒ — and
// every span of a trace says the same thing ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **Only the sampled bit is ever set** ⇒ ⇒ — the W3C flags have one bit
// that is used here ⇒ ⇒ ⇒ — and there are traces of both kinds ⇒ ⇒ ⇒ ⇒.
func TestTheFlagsAreTheTraceFlags(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	spans := flattenFullSpans(dataset)
	byTrace := map[string][]fullSpan{}
	for _, span := range spans {
		if span.flags&^uint32(sampledFlag) != 0 {
			t.Errorf("the span %q has the flags %d", span.id, span.flags)
		}
		byTrace[span.trace] = append(byTrace[span.trace], span)
	}
	sampled := 0
	unsampled := 0
	for id, chain := range byTrace {
		flags := chain[0].flags
		for _, span := range chain {
			if span.flags != flags {
				t.Errorf("the trace %s has a span with the flags %d and another with %d",
					id, flags, span.flags)
			}
		}
		if flags&sampledFlag != 0 {
			sampled++
			continue
		}
		unsampled++
	}
	if sampled == 0 || unsampled == 0 {
		t.Errorf("%d sampled traces and %d unsampled ones", sampled, unsampled)
	}
	if sampled != dataset.Manifest.Totals.SampledTraces {
		t.Errorf("%d sampled traces, the manifest says %d", sampled, dataset.Manifest.Totals.SampledTraces)
	}
	if unsampled != dataset.Manifest.Totals.UnsampledTraces {
		t.Errorf("%d unsampled traces, the manifest says %d", unsampled, dataset.Manifest.Totals.UnsampledTraces)
	}

	// ⇒ ⇒ **The records say the same thing as the span they hang on** ⇒ ⇒ —
	// a record and its span are of one trace ⇒ ⇒ ⇒ ⇒.
	byID := map[string]fullSpan{}
	for _, span := range spans {
		byID[span.id] = span
	}
	for _, record := range flatten(dataset) {
		if record.record.SpanID == "" {
			continue
		}
		span, ok := byID[hexOfBase64(record.record.SpanID)]
		if !ok {
			continue
		}
		if record.record.Flags != span.flags {
			t.Errorf("the record says the flags %d and its span says %d", record.record.Flags, span.flags)
		}
	}
	t.Logf("%d traces, %d of them sampled", len(byTrace), sampled)
}

// TestTheSummaryCarriesItsQuantiles: **the summary carries its four
// quantiles** ⇒ ⇒ — the middle, the one before the tail, the tail and the
// far tail ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **They are the ones the manifest names** ⇒ ⇒ — and they come in order
// ⇒ ⇒ ⇒ — and the values do not go backwards ⇒ ⇒ ⇒ ⇒.
func TestTheSummaryCarriesItsQuantiles(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	wanted := dataset.Manifest.Params.SummaryQuantiles
	if len(wanted) != 4 {
		t.Fatalf("the manifest names %d quantiles", len(wanted))
	}
	points := 0
	for _, batch := range dataset.Metrics {
		for _, group := range batch.ResourceMetrics {
			for _, scope := range group.ScopeMetrics {
				for _, metric := range scope.Metrics {
					if metric.Name != "http.server.request.duration" || metric.Summary == nil {
						continue
					}
					for _, point := range metric.Summary.DataPoints {
						points++
						if len(point.QuantileValues) != len(wanted) {
							t.Errorf("the summary point has %d quantiles, %d were wanted",
								len(point.QuantileValues), len(wanted))
							continue
						}
						previous := 0.0
						for index, value := range point.QuantileValues {
							if value.Quantile == nil || value.Value == nil {
								t.Errorf("the summary point has a quantile without a number")
								continue
							}
							if *value.Quantile != wanted[index] {
								t.Errorf("the summary point has the quantile %v, the manifest says %v",
									*value.Quantile, wanted[index])
							}
							if *value.Value < previous {
								t.Errorf("the summary point's quantiles go backwards: %v after %v",
									*value.Value, previous)
							}
							previous = *value.Value
						}
					}
				}
			}
		}
	}
	if points == 0 {
		t.Error("the dataset has no summary points")
	}
	t.Logf("%d summary points, %d quantiles each", points, len(wanted))
}

// TestTheExponentialHistogramAddsUp: **the buckets of the exponential
// histogram add up** ⇒ ⇒ — every value is in one of them ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The count is the buckets and the zero count** ⇒ ⇒ — and a point
// with values has buckets ⇒ ⇒ ⇒ — and the scale is the one the manifest
// names ⇒ ⇒ ⇒ ⇒.
func TestTheExponentialHistogramAddsUp(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	points := 0
	empty := 0
	for _, batch := range dataset.Metrics {
		for _, group := range batch.ResourceMetrics {
			for _, scope := range group.ScopeMetrics {
				for _, metric := range scope.Metrics {
					if metric.Exponential == nil {
						continue
					}
					for _, point := range metric.Exponential.DataPoints {
						points++
						if point.Count == nil || point.ZeroCount == nil {
							t.Errorf("the point of %s has no count", metric.Name)
							continue
						}
						count, err := strconv.Atoi(*point.Count)
						if err != nil {
							t.Fatalf("the count %q is not a number", *point.Count)
						}
						zero, err := strconv.Atoi(*point.ZeroCount)
						if err != nil {
							t.Fatalf("the zero count %q is not a number", *point.ZeroCount)
						}
						positive := 0
						if point.Positive != nil {
							for _, bucket := range point.Positive.BucketCounts {
								positive += int(bucket)
							}
						}
						negative := 0
						if point.Negative != nil {
							for _, bucket := range point.Negative.BucketCounts {
								negative += int(bucket)
							}
						}
						if positive+negative+zero != count {
							t.Errorf("the point of %s has %d values in the buckets and %d in the zero bucket, the count is %d",
								metric.Name, positive+negative, zero, count)
						}
						if count > 0 && positive == 0 && negative == 0 {
							t.Errorf("the point of %s has %d values and no buckets", metric.Name, count)
							empty++
						}
						if point.Scale == nil || *point.Scale != int32(dataset.Manifest.Params.ExponentialScale) {
							t.Errorf("the point of %s has the scale %v", metric.Name, point.Scale)
						}
						if count > 0 && point.Positive != nil && point.Positive.Offset == nil {
							t.Errorf("the point of %s has no offset", metric.Name)
						}
						// ⇒ ⇒ **The scale and the buckets agree** ⇒ ⇒ — the
						// smallest and the largest value of the point fall
						// in the buckets the point names ⇒ ⇒ ⇒.
						if point.Scale != nil && point.Min != nil && point.Max != nil && count > 0 &&
							point.Positive != nil && point.Positive.Offset != nil {
							lowest := int(*point.Positive.Offset)
							highest := lowest + len(point.Positive.BucketCounts) - 1
							for _, value := range []float64{*point.Min, *point.Max} {
								index := bucketIndexOf(value, int(*point.Scale))
								if index < lowest || index > highest {
									t.Errorf("the point of %s has the value %v, which is in the bucket %d, and the buckets run from %d to %d",
										metric.Name, value, index, lowest, highest)
								}
							}
						}
						// ⇒ ⇒ **The zero count is the zero bucket's own** ⇒ ⇒ —
						// and a point whose smallest value is above zero
						// has no value in it ⇒ ⇒ ⇒.
						if point.Min != nil && *point.Min > 0 && zero != 0 {
							t.Errorf("the point of %s has %d values in the zero bucket, and its smallest value is %v",
								metric.Name, zero, *point.Min)
						}
					}
				}
			}
		}
	}
	if points == 0 {
		t.Error("the dataset has no exponential histogram points")
	}
	if empty > 0 {
		t.Errorf("%d points have values and no buckets", empty)
	}
	t.Logf("%d exponential points, %d of them empty", points, empty)
}

// TestThePodsCarryTheirKubernetes: **a pod's resource carries the whole
// Kubernetes set** ⇒ ⇒ — the namespace, the pod, the node, the container
// and the deployment ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **A pod's uid and its node belong to that pod alone** ⇒ ⇒ — the same
// pod name always says the same thing, and two pods never say the same ⇒
// ⇒ ⇒ ⇒.
func TestThePodsCarryTheirKubernetes(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	resources := everyResource(dataset)
	if len(resources) == 0 {
		t.Fatal("the dataset has no resources")
	}
	needed := []string{
		"k8s.namespace.name", "k8s.pod.name", "k8s.pod.uid",
		"k8s.node.name", "k8s.container.name", "k8s.deployment.name",
	}
	uids := map[string]map[string]bool{}
	nodes := map[string]map[string]bool{}
	pods := 0
	for _, resource := range resources {
		name := resourceText(resource, "k8s.pod.name")
		if name == "" {
			continue
		}
		pods++
		for _, key := range needed {
			if resourceText(resource, key) == "" {
				t.Errorf("the pod %s has no %s", name, key)
			}
		}
		uid := resourceText(resource, "k8s.pod.uid")
		node := resourceText(resource, "k8s.node.name")
		if _, ok := uids[name]; !ok {
			uids[name] = map[string]bool{}
			nodes[name] = map[string]bool{}
		}
		uids[name][uid] = true
		nodes[name][node] = true
	}
	if pods == 0 {
		t.Fatal("no resource names a pod")
	}
	for name, seen := range uids {
		if len(seen) != 1 {
			t.Errorf("the pod %s has %d uids", name, len(seen))
		}
		if len(nodes[name]) != 1 {
			t.Errorf("the pod %s has %d nodes", name, len(nodes[name]))
		}
	}
	// ⇒ ⇒ **Two pods never share a uid** ⇒ ⇒ — the uid is what tells them
	// apart ⇒ ⇒ ⇒ ⇒.
	byUID := map[string]string{}
	for name, seen := range uids {
		for uid := range seen {
			if other, ok := byUID[uid]; ok {
				t.Errorf("the pods %s and %s share the uid %s", name, other, uid)
			}
			byUID[uid] = name
		}
	}
	t.Logf("%d pods over %d resources, %d uids", len(uids), pods, len(byUID))
}

// The methods a service answers on.
var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"}

// TestTheRecordsCarryTheirHTTPFacts: **a record carries the facts of the
// request it is about** ⇒ ⇒ — the method, the route, the path, the client
// and the protocol ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The method and the route go together** ⇒ ⇒ — the service answers on
// that route with that method ⇒ ⇒ ⇒ — and the path is the route's own, with
// the placeholders filled in ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The status code agrees with the severity** ⇒ ⇒ — an error is five
// hundred or more, a warning is four hundred or more, and an ordinary
// answer is below four hundred ⇒ ⇒ ⇒ ⇒.
func TestTheRecordsCarryTheirHTTPFacts(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	records := flatten(dataset)
	if len(records) == 0 {
		t.Fatal("the dataset has no records")
	}
	for _, record := range records {
		needed := []string{
			"http.method", "http.route", "url.path",
			"client.address", "user_agent.original", "network.protocol.version",
		}
		for _, key := range needed {
			if record.strings[key] == "" {
				t.Errorf("the record of %s has no %s", record.service, key)
			}
		}
		if _, ok := record.numbers["http.status_code"]; !ok {
			t.Errorf("the record of %s has no http.status_code", record.service)
		}
		method := record.strings["http.method"]
		found := false
		for _, one := range httpMethods {
			if one == method {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("the record of %s has the method %q", record.service, method)
		}
		// ⇒ ⇒ **The route is one the service answers on** ⇒ ⇒ — with the
		// method it answers it with ⇒ ⇒ ⇒.
		route := record.strings["http.route"]
		service := serviceByName(catalog, record.service)
		matched := false
		for _, one := range service.routes {
			if one.path == route && one.method == method {
				matched = true
				break
			}
		}
		if !matched {
			t.Errorf("the record of %s has the route %q with the method %q, and the service answers neither",
				record.service, route, method)
		}
		// ⇒ ⇒ **The path is the route's own** ⇒ ⇒ — the same shape, with the
		// placeholders filled in ⇒ ⇒ ⇒.
		if !pathFits(route, record.strings["url.path"]) {
			t.Errorf("the record of %s has the path %q for the route %q",
				record.service, record.strings["url.path"], route)
		}
		// ⇒ ⇒ **The target is the path and the query** ⇒ ⇒ — the one line of
		// the request ⇒ ⇒ ⇒.
		target := record.strings["http.target"]
		if target != requestTargetOf(record.strings["url.path"], record.strings["url.query"]) {
			t.Errorf("the record of %s has the target %q, the path %q and the query %q",
				record.service, target, record.strings["url.path"], record.strings["url.query"])
		}
		// ⇒ ⇒ **A query is only there when there is one** ⇒ ⇒ — and it is on
		// the paths that take one ⇒ ⇒ ⇒.
		if query := record.strings["url.query"]; query != "" {
			if !strings.Contains(query, "q=") {
				t.Errorf("the record of %s has the query %q", record.service, query)
			}
		}
		// ⇒ ⇒ **The status code agrees with the severity** ⇒ ⇒.
		status := record.numbers["http.status_code"]
		switch record.record.SeverityText {
		case "ERROR", "FATAL":
			if status < 500 {
				t.Errorf("the record of %s is %s with the status %d", record.service, record.record.SeverityText, status)
			}
		case "INFO":
			if status >= 400 {
				t.Errorf("the record of %s is INFO with the status %d", record.service, status)
			}
		case "WARN":
			if status < 400 {
				t.Errorf("the record of %s is WARN with the status %d", record.service, status)
			}
		}
	}
	t.Logf("%d records, each with the facts of its request", len(records))
}

// pathFits: **whether a path is the one a route stands for** — the route's
// own shape, with the placeholders filled in.
func pathFits(route, path string) bool {
	if route == "" || path == "" {
		return false
	}
	pattern := regexp.QuoteMeta(route)
	pattern = strings.ReplaceAll(pattern, `\{id\}`, `[^/]+`)
	pattern = strings.ReplaceAll(pattern, `\{sku\}`, `[^/]+`)
	matched, err := regexp.MatchString("^"+pattern+"$", path)
	return err == nil && matched
}

// TestTheTraceCrossesTheServices: **a trace that crosses three services is
// a call graph** ⇒ ⇒ — the caller's side hangs under the caller's own span
// ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The resource says the service the span belongs to** ⇒ ⇒ — a span
// under a resource of another service is a span a reader cannot place ⇒
// ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The call is in the graph** ⇒ ⇒ — the service below was called by the
// service above ⇒ ⇒ ⇒ ⇒.
func TestTheTraceCrossesTheServices(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	spans := flattenFullSpans(dataset)
	byTrace := map[string][]fullSpan{}
	for _, span := range spans {
		byTrace[span.trace] = append(byTrace[span.trace], span)
	}
	edges := map[string]bool{}
	for _, edge := range dataset.Manifest.Graph {
		edges[edge.From+" -> "+edge.To] = true
	}
	crossing := 0
	for id, chain := range byTrace {
		services := map[string]bool{}
		for _, span := range chain {
			services[span.service] = true
		}
		if len(services) < 3 {
			continue
		}
		crossing++
		byID := map[string]fullSpan{}
		for _, span := range chain {
			byID[span.id] = span
		}
		for _, span := range chain {
			if span.kind != spanKindClient && span.kind != spanKindProducer {
				continue
			}
			above, ok := byID[span.parent]
			if !ok {
				t.Errorf("the trace %s has a client span whose parent is not in it", id)
				continue
			}
			// ⇒ ⇒ **The client span hangs under its own service's span** ⇒ ⇒
			// — the caller's server span is the one above it ⇒ ⇒ ⇒.
			if above.service != span.service {
				t.Errorf("the trace %s has a %s client span under a %s span",
					id, span.service, above.service)
			}
			if above.kind != spanKindServer && above.kind != spanKindConsumer {
				t.Errorf("the trace %s has a client span under a span of the kind %d",
					id, above.kind)
			}
			// ⇒ ⇒ **And the call is one the graph has** ⇒ ⇒.
			if !edges[above.service+" -> "+span.strings["rpc.service"]] {
				t.Errorf("the trace %s calls %s, which the graph does not have",
					id, span.strings["rpc.service"])
			}
		}
	}
	if crossing == 0 {
		t.Error("no trace crosses three services")
	}
	t.Logf("%d traces cross three services", crossing)
}

// TestTheRecordAndItsSpanShareThePod: **a record and the span it hangs on
// are under one resource** ⇒ ⇒ — the pod that wrote the record is the pod
// that made the span ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The pod's own facts agree** ⇒ ⇒ — the same pod name, the same uid
// and the same node on both sides ⇒ ⇒ ⇒ ⇒.
func TestTheRecordAndItsSpanShareThePod(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	// ⇒ ⇒ **The spans, with the pod they are under** ⇒ ⇒.
	pods := map[string]string{}
	uids := map[string]string{}
	for _, batch := range dataset.Spans {
		for _, group := range batch.ResourceSpans {
			name := resourceText(group.Resource, "k8s.pod.name")
			uid := resourceText(group.Resource, "k8s.pod.uid")
			for _, scope := range group.ScopeSpans {
				for _, span := range scope.Spans {
					pods[span.SpanID] = name
					uids[span.SpanID] = uid
				}
			}
		}
	}
	checked := 0
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			name := resourceText(group.Resource, "k8s.pod.name")
			uid := resourceText(group.Resource, "k8s.pod.uid")
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					if record.SpanID == "" {
						continue
					}
					id := hexOfBase64(record.SpanID)
					pod, ok := pods[id]
					if !ok {
						t.Errorf("the record hangs on the span %q, which is not in the dataset", id)
						continue
					}
					checked++
					if pod != name {
						t.Errorf("the record is under the pod %q and its span under %q", name, pod)
					}
					if uids[id] != uid {
						t.Errorf("the record's pod has the uid %q and its span's pod %q", uid, uids[id])
					}
				}
			}
		}
	}
	if checked == 0 {
		t.Error("no record hangs on a span")
	}
	t.Logf("%d records hang on a span of the same pod", checked)
}

// TestTheManifestCountsTheNewFacts: **the manifest says what the dataset
// now holds** ⇒ ⇒ — the facts that were added, counted ⇒ ⇒ ⇒.
func TestTheManifestCountsTheNewFacts(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	manifest := dataset.Manifest
	if manifest.Version < 5 {
		t.Errorf("the manifest is version %d", manifest.Version)
	}
	if manifest.Params.SDKName == "" {
		t.Error("the manifest names no SDK")
	}
	if len(manifest.Params.SDKLanguages) == 0 {
		t.Error("the manifest names no SDK language")
	}
	if len(manifest.Params.SDKVersions) == 0 {
		t.Error("the manifest names no SDK version")
	}
	if manifest.Params.ObservedLagMaxNanos <= manifest.Params.ObservedLagMinNanos {
		t.Error("the manifest's lag is not a range")
	}
	if manifest.Params.UnsampledPerMille <= 0 {
		t.Error("the manifest says no trace is ever dropped")
	}
	if len(manifest.Params.SummaryQuantiles) != 4 {
		t.Errorf("the manifest names %d quantiles", len(manifest.Params.SummaryQuantiles))
	}
	if manifest.Params.ExponentialScale <= 0 {
		t.Error("the manifest says the exponential histogram has no scale")
	}
	if manifest.Totals.SpansWithEvent == 0 {
		t.Error("the manifest says no span carries an event")
	}
	if manifest.Totals.RecordsWithObservedTime != manifest.Totals.LogRecords {
		t.Errorf("%d records carry an observed moment, there are %d records",
			manifest.Totals.RecordsWithObservedTime, manifest.Totals.LogRecords)
	}
	if manifest.Totals.SampledTraces+manifest.Totals.UnsampledTraces != manifest.Totals.Requests {
		t.Errorf("the manifest counts %d traces of %d requests",
			manifest.Totals.SampledTraces+manifest.Totals.UnsampledTraces, manifest.Totals.Requests)
	}
}
