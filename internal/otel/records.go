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
				uid:       uuidOf(service + "/unknown"),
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

	// ⇒ ⇒ **The path and the query are the customer's own** ⇒ ⇒ — the route
	// says what the request was for, and these say what was asked for ⇒ ⇒ ⇒.
	path := concretePath(hop.route, &request)
	query := queryOf(hop.route, &request)

	attributes := []KeyValue{
		Text("http.method", hop.route.method),
		Text("http.route", hop.route.path),
		Number("http.status_code", int64(hop.status)),
		Text("http.target", requestTargetOf(path, query)),
		Text("url.path", path),
		Text("client.address", clientAddressOf(hop, &request, services)),
		Text("user_agent.original", userAgentOf(hop, &request, services)),
		Text("network.protocol.version", protocolVersionOf(hop, services)),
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
	if query != "" {
		attributes = append(attributes, Text("url.query", query))
	}
	if service.database != "" {
		attributes = append(attributes, Text("db.system", service.database))
	}
	if hop.parent >= 0 {
		// ⇒ ⇒ **The parent's span** ⇒ ⇒ — the record hangs on this hop's
		// own span, and that span hangs on the caller's side of the call ⇒
		// ⇒ ⇒ — so the attribute names the real parent, not the hop above ⇒
		// ⇒ ⇒ ⇒.
		attributes = append(attributes, Text(parentSpanAttribute, hop.callerSpanHex))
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
		Flags:                request.flags,
	}
}

// The lag — **how long after the record was written the collector sees it**
// ⇒ ⇒.
//
// ⇒ ⇒ **It is a few milliseconds** ⇒ ⇒ — the collector is on the same
// network and the record is small ⇒ ⇒ ⇒ — and it is never the same twice,
// because the collector's own work is not the same twice ⇒ ⇒ ⇒ ⇒.
const (
	observedLagMin = 500_000
	observedLagMax = 9_000_000
)

// observedDelay: **how long the record took to be seen** — a few
// milliseconds, and a different one for every record.
func observedDelay(hop *hop) int64 {
	return observedLagMin + int64(hashOf(hop.spanID, "observed")%uint64(observedLagMax-observedLagMin))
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
		ObservedTimeUnixNano: strconv.FormatInt(at+observedDelayOf(service, at), 10),
		SeverityNumber:       severityNumbers["INFO"],
		SeverityText:         "INFO",
		Body:                 StringValue(body),
		Attributes: []KeyValue{
			Text("http.method", route.method),
			Text("http.route", route.path),
			Number("http.status_code", 200),
			Text("http.target", route.path),
			Text("url.path", route.path),
			// ⇒ ⇒ **The monitor is a client of its own** ⇒ ⇒ — it comes from
			// the node, and it says what it is ⇒ ⇒ ⇒.
			Text("client.address", "10.0.255."+strconv.Itoa(1+int(hashOf(service.name, "probe")%254))),
			Text("user_agent.original", "kube-probe/1.31"),
			Text("network.protocol.version", "1.1"),
			Text("deployment.environment", service.environment),
			Text("k8s.namespace.name", service.namespace),
			Text("thread.name", service.thread),
		},
	}
}

// observedDelayOf: **how long a background record took to be seen** — the
// same few milliseconds, and a different one every time.
func observedDelayOf(service serviceTemplate, at int64) int64 {
	return observedLagMin + int64(hashOf(service.name, strconv.FormatInt(at, 10), "observed")%uint64(observedLagMax-observedLagMin))
}

// randomBytes: **a few bytes of randomness** — the ids are bytes, and the
// wire wants them in base64 (the logs) or in hex (the spans) ⇒ ⇒.
func randomBytes(rng *rand.Rand, count int) []byte {
	raw := make([]byte, count)
	for index := range raw {
		raw[index] = byte(rng.Intn(256))
	}
	return raw
}

// base64OfHex: **the base64 of a hex id** — the logs' wire wants the bytes
// in base64, the spans' wire wants them in hex ⇒ ⇒ ⇒.
func base64OfHex(id string) string {
	raw, err := hex.DecodeString(id)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(raw)
}
