package otel

import (
	"encoding/base64"
	"encoding/hex"
	"math/rand"
	"sort"
	"strconv"
	"time"
)

// A group of records — **the records of one pod**, under one resource.
//
// ⇒ ⇒ **The pod is the resource** ⇒ ⇒ — every pod of a service has its own
// instance id, its own node and its own process ⇒ ⇒ ⇒ — because that is what
// a collector sees ⇒ ⇒ ⇒ ⇒.
type logGroup struct {
	// The service the pod belongs to.
	service string
	// The pod the records came from.
	pod pod
	// The records, in time order.
	records []LogRecord
}

// The parent span id attribute — **the name the collector uses**.
//
// ⇒ ⇒ **The semantic conventions have no attribute for it** ⇒ ⇒ — the log
// data model carries a trace id and a span id and nothing else ⇒ ⇒ ⇒ — so
// the parent is carried as a plain attribute, and the name is the one the
// collector's own path uses: `span.parent_span_id` ⇒ ⇒ ⇒ ⇒.
const parentSpanAttribute = "span.parent_span_id"

// buildRecords: **the log records of the dataset**, grouped by pod.
//
// ⇒ ⇒ **The records come from the requests** ⇒ ⇒ — one record per hop, in
// the order the hops happened ⇒ ⇒ ⇒ — and the background records are the
// ones a service logs when no request is around ⇒ ⇒ ⇒ ⇒.
func buildRecords(rng *rand.Rand, requests []request, services []serviceTemplate, fleet *fleet, start, end int64) []logGroup {
	groups := map[string]*logGroup{}
	order := []string{}

	groupFor := func(service string, at int64, key string) *logGroup {
		one, ok := fleet.podFor(service, at, key)
		if !ok {
			one = pod{
				name:      service + "-unknown",
				instance:  service + "-unknown",
				container: "0000000000000000",
				host:      services[0].hosts[0],
				pid:       1,
			}
		}
		id := service + "|" + one.instance
		group, ok := groups[id]
		if !ok {
			group = &logGroup{service: service, pod: one}
			groups[id] = group
			order = append(order, id)
		}
		return group
	}

	for _, request := range requests {
		for index := range request.hops {
			hop := &request.hops[index]
			group := groupFor(hop.service, hop.at, request.traceID)
			group.records = append(group.records, recordOf(hop, request, services))
		}
	}

	// **The background records** ⇒ ⇒ — the ones a service logs when no
	// request is around: a health check, a scheduled job, a periodic task
	// ⇒ ⇒ ⇒.
	for _, service := range services {
		for minute := 0; minute < int((end-start)/int64(time.Minute)); minute++ {
			at := start + int64(minute)*int64(time.Minute)
			for repeat := 0; repeat < 2; repeat++ {
				at += 30 * int64(time.Second)
				if at >= end {
					break
				}
				group := groupFor(service.name, at, service.name+strconv.Itoa(minute))
				group.records = append(group.records, backgroundRecord(service, at))
			}
		}
	}

	out := make([]logGroup, 0, len(order))
	for _, id := range order {
		group := groups[id]
		sort.SliceStable(group.records, func(left, right int) bool {
			return group.records[left].TimeUnixNano < group.records[right].TimeUnixNano
		})
		out = append(out, *group)
	}
	return out
}

// recordOf: **the log record of one hop**.
func recordOf(hop *hop, request request, services []serviceTemplate) LogRecord {
	service := serviceByName(services, hop.service)
	at := hop.at + service.clockSkew

	attributes := []KeyValue{
		Text("http.method", hop.route.method),
		Text("http.route", hop.route.path),
		Number("http.status_code", int64(hop.status)),
		Text("http.target", hop.route.path),
		Text("user.id", request.user),
		Text("deployment.environment", service.environment),
		Text("k8s.namespace.name", service.namespace),
		Text("thread.name", service.thread),
		// ⇒ ⇒ **The bones of the state machine** ⇒ ⇒ — the state, where it
		// came from, where it goes, and what a person says ⇒ ⇒ ⇒ ⇒.
		Text("state", hop.state),
		Text("state_from", hop.stateFrom),
		Text("state_to", hop.stateTo),
		Text("comment", hop.comment),
	}
	if service.database != "" {
		attributes = append(attributes, Text("db.system", service.database))
	}
	if hop.parent >= 0 {
		// ⇒ ⇒ **The parent's span** ⇒ ⇒ — the trace is a tree, and the
		// attribute says which branch a record is on ⇒ ⇒ ⇒ ⇒.
		attributes = append(attributes, Text(parentSpanAttribute, request.hops[hop.parent].spanHex))
	}

	return LogRecord{
		TimeUnixNano:         strconv.FormatInt(at, 10),
		ObservedTimeUnixNano: strconv.FormatInt(at+observedDelay(hop), 10),
		SeverityNumber:       severityNumbers[hop.severity],
		SeverityText:         hop.severity,
		Body:                 StringValue(hop.body),
		Attributes:           attributes,
		TraceID:              request.traceID,
		SpanID:               hop.spanID,
		Flags:                1,
	}
}

// observedDelay: **how long the record took to be seen** — a few
// milliseconds, and the same for the same hop every time.
func observedDelay(hop *hop) int64 {
	return int64(hashOf(hop.spanID, "observed") % 3_000_000)
}

// backgroundRecord: **a record a service writes when no request is around**.
//
// ⇒ ⇒ **No trace id** ⇒ ⇒ — there is no request to be part of ⇒ ⇒ ⇒ — and
// the body says what the service was doing on its own ⇒ ⇒ ⇒ ⇒.
func backgroundRecord(service serviceTemplate, at int64) LogRecord {
	body := service.background[int(hashOf(service.name, strconv.FormatInt(at, 10))%uint64(len(service.background)))]
	milliseconds := 1 + int(hashOf(service.name, strconv.FormatInt(at, 10), "ms")%40)
	body = replaceAll(body, "{{ms}}", strconv.Itoa(milliseconds))
	route := service.routes[0]
	return LogRecord{
		TimeUnixNano:         strconv.FormatInt(at, 10),
		ObservedTimeUnixNano: strconv.FormatInt(at+1_000_000, 10),
		SeverityNumber:       severityNumbers["INFO"],
		SeverityText:         "INFO",
		Body:                 StringValue(body),
		Attributes: []KeyValue{
			Text("http.method", route.method),
			Text("http.route", route.path),
			Number("http.status_code", 200),
			Text("http.target", route.path),
			Text("deployment.environment", service.environment),
			Text("k8s.namespace.name", service.namespace),
			Text("thread.name", service.thread),
		},
	}
}

// traceAndSpan: **the ids of a trace and a span** — base64 on the wire, the
// protobuf's own encoding of bytes ⇒ ⇒.
func traceAndSpan(rng *rand.Rand) (string, string) {
	trace := make([]byte, 16)
	span := make([]byte, 8)
	for index := range trace {
		trace[index] = byte(rng.Intn(256))
	}
	for index := range span {
		span[index] = byte(rng.Intn(256))
	}
	return base64.StdEncoding.EncodeToString(trace), base64.StdEncoding.EncodeToString(span)
}

// hexOf: **the hex of a base64 id** — what the server keeps in its column.
func hexOf(encoded string) string {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return encoded
	}
	return hex.EncodeToString(raw)
}
