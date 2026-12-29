package otel

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"sort"
	"strconv"
)

// The spans: **the tree the instrumentation made**, and the log records that
// hang on it.
//
// ⇒ ⇒ **A span is not a log record** ⇒ ⇒ — the span is the operation, and a
// record is an event that happened during it ⇒ ⇒ ⇒ — so the chain is built as
// spans first and the records are attached to them afterwards ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The ids are hex here** ⇒ ⇒ — the OTLP JSON encoding writes a trace id
// as thirty-two hex characters and a span id as sixteen ⇒ ⇒ ⇒ — while the
// logs' own ids are base64, because that is the spelling the server's parser
// reads there ⇒ ⇒ ⇒ ⇒.
const (
	// The kinds of a span — **OTel's own numbers** ⇒ ⇒ — unspecified 0,
	// internal 1, server 2, client 3, producer 4, consumer 5 ⇒ ⇒ ⇒.
	spanKindUnspecified = 0
	spanKindInternal    = 1
	spanKindServer      = 2
	spanKindClient      = 3
	spanKindProducer    = 4
	spanKindConsumer    = 5
)

// The status of a span — **OTel's own numbers** ⇒ ⇒ — unset 0, ok 1, error 2
// ⇒ ⇒ ⇒.
const (
	statusUnset = 0
	statusOK    = 1
	statusError = 2
)

// The queue the worker takes its work from — **the one queue the shop has**
// ⇒ ⇒ — and the worker that takes it ⇒ ⇒ ⇒.
const (
	queueWorker = "order-worker"
	queueName   = "orders"
)

// The store each service works on — **the table its own database holds**
// ⇒ ⇒ — because a service that queries something says what it queried ⇒ ⇒ ⇒.
var serviceTables = map[string]string{
	"checkout-api":         "orders",
	"payment-gateway":      "payments",
	"inventory-service":    "stock",
	"notification-service": "messages",
	"search-service":       "products",
	"order-worker":         "ledger",
}

// A span — **one operation**, as the instrumentation made it.
type spanRecord struct {
	// The service that made it.
	service string
	// The trace it belongs to — hex, thirty-two characters.
	trace string
	// Its own id — hex, sixteen characters.
	id string
	// The span it hangs under — hex, or empty for the root.
	parent string
	// The operation it names.
	name string
	// What kind of operation it is.
	kind int
	// When it started and when it ended.
	start int64
	end   int64
	// How it ended — the standard's own numbers.
	status int
	// What it says about the ending.
	message string
	// **The trace's flags** ⇒ ⇒ — the W3C ones, and every span of a trace
	// carries the same ⇒ ⇒ ⇒.
	flags uint32
	// **The events that happened inside it** ⇒ ⇒ — and the one a failed
	// operation carries is the exception ⇒ ⇒ ⇒.
	events []Event
	// What it knows.
	attributes []KeyValue
}

// buildRequestSpans: **the spans of one request** — the tree the
// instrumentation made.
//
// ⇒ ⇒ **The tree is the chain, plus the caller's side of every call** ⇒ ⇒ —
// a service that answers a request has a server span, and a service that
// makes a call has a client span ⇒ ⇒ ⇒ — so a hop of the chain is two spans
// and not one ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The queue is a pair of its own** ⇒ ⇒ — the caller produces the work
// and the worker consumes it, and neither of them is an HTTP call ⇒ ⇒ ⇒.
func buildRequestSpans(rng *rand.Rand, out *request, services []serviceTemplate) {
	for index := range out.hops {
		hop := &out.hops[index]
		service := serviceByName(services, hop.service)
		caller := hop.parent

		// **The span of the service that handled the request** ⇒ ⇒ — the
		// server span, or the consumer span when the work came off a queue
		// ⇒ ⇒ ⇒.
		own := newSpanID(rng)
		hop.spanHex = own
		hop.spanID = base64OfHex(own)

		// **The caller's side of the call** ⇒ ⇒ — the client span on the
		// caller, the producer span when the work goes onto a queue ⇒ ⇒ ⇒.
		callerSide := ""
		if caller >= 0 {
			callerSide = newSpanID(rng)
			hop.callerSpanHex = callerSide
		}

		// **The status is the service's own word** ⇒ ⇒ — an error that broke
		// the request is an error on the span too ⇒ ⇒ ⇒.
		code, message := statusOf(hop)

		kind := spanKindServer
		callerKind := spanKindClient
		name := spanName(hop.route)
		if service.name == queueWorker {
			kind = spanKindConsumer
			callerKind = spanKindProducer
			name = queueName + " process"
		}

		// **The span of the callee** ⇒ ⇒ — it hangs under the caller's side
		// of the call ⇒ ⇒ ⇒.
		end := hop.at + hop.total + service.clockSkew
		out.spans = append(out.spans, spanRecord{
			service:    service.name,
			trace:      out.traceHex,
			id:         own,
			parent:     callerSide,
			name:       name,
			kind:       kind,
			start:      hop.at + service.clockSkew,
			end:        end,
			status:     code,
			message:    message,
			flags:      out.flags,
			events:     eventsOf(hop, service, end, message),
			attributes: calleeSpanAttributes(hop, out, service, services),
		})

		if caller >= 0 {
			// **The span of the caller** ⇒ ⇒ — it hangs under the caller's own
			// server span, and it covers the call and the answer ⇒ ⇒ ⇒.
			callerService := serviceByName(services, out.hops[caller].service)
			lead := int64(hashOf(callerSide, "net") % 2_000_000)
			callerEnd := hop.at + hop.total + callerService.clockSkew
			// ⇒ ⇒ **The caller says it in its own words** ⇒ ⇒ — the call it
			// made, and not the work of the service it called ⇒ ⇒ ⇒.
			callerMessage := ""
			if code == statusError {
				callerMessage = callerFailureOf(hop)
			}
			out.spans = append(out.spans, spanRecord{
				service:    callerService.name,
				trace:      out.traceHex,
				id:         callerSide,
				parent:     out.hops[caller].spanHex,
				name:       callerSpanName(hop, callerService),
				kind:       callerKind,
				start:      hop.at - lead + callerService.clockSkew,
				end:        callerEnd,
				status:     code,
				message:    callerMessage,
				flags:      out.flags,
				events:     eventsOf(hop, callerService, callerEnd, callerMessage),
				attributes: callerSpanAttributes(hop, callerService, out, services),
			})
		}

		// **The work inside the service** ⇒ ⇒ — a query against its own
		// store, a look in the cache, a render — each one is an internal
		// span of its own ⇒ ⇒ ⇒ — and the caller never sees them ⇒ ⇒ ⇒ ⇒.
		steps := 1 + int(hashOf(own, "internals")%3)
		for step := 0; step < steps; step++ {
			inner := newSpanID(rng)
			begin := hop.at + hop.own*int64(step)/int64(steps+1) + service.clockSkew
			end := hop.at + hop.own*int64(step+1)/int64(steps+1) + service.clockSkew
			name, attributes := internalStep(hop, service, step)
			out.spans = append(out.spans, spanRecord{
				service:    service.name,
				trace:      out.traceHex,
				id:         inner,
				parent:     own,
				name:       name,
				kind:       spanKindInternal,
				start:      begin,
				end:        end,
				status:     statusOK,
				flags:      out.flags,
				attributes: attributes,
			})
		}
	}
}

// internalStep: **one step of the work inside a service** — its name and
// what it knows.
//
// ⇒ ⇒ **The store comes first** ⇒ ⇒ — a service that has a database queries
// it before it does anything else ⇒ ⇒ ⇒ — and the steps after it are the
// ones every service has ⇒ ⇒ ⇒ ⇒.
func internalStep(hop *hop, service serviceTemplate, step int) (string, []KeyValue) {
	if service.database != "" && step == 0 {
		table := serviceTables[service.name]
		if table == "" {
			table = "records"
		}
		operation := "SELECT"
		if hop.route.method == "POST" {
			operation = "INSERT"
		}
		return operation + " " + table, []KeyValue{
			Text("db.system", service.database),
			Text("db.operation.name", operation),
			Text("db.collection.name", table),
			Text("db.sql.table", table),
		}
	}
	name := internalWork[int(hashOf(service.name, hop.route.path, strconv.Itoa(step))%uint64(len(internalWork)))]
	return name, []KeyValue{
		Text("thread.name", service.thread),
	}
}

// The work inside a service — **the steps nobody sees** ⇒ ⇒ — and their
// names ⇒ ⇒ ⇒.
var internalWork = []string{
	"cache lookup",
	"render the page",
	"serialize the answer",
	"check the session",
}

// statusOf: **how a span ended** — the standard's own numbers.
//
// ⇒ ⇒ **The status the service answered decides** ⇒ ⇒ — an answer of five
// hundred or more is a failure, and a failure is a span in error ⇒ ⇒ ⇒ —
// and a request that was answered is a span that is ok ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The message says what went wrong** ⇒ ⇒ — in the words the record
// of the same hop carries, because the two are about the same thing ⇒ ⇒ ⇒.
func statusOf(hop *hop) (int, string) {
	if hop.status >= 500 {
		message := hop.failure
		if message == "" {
			message = "the request did not go through"
		}
		return statusError, message
	}
	return statusOK, ""
}

// callerFailureOf: **what the caller says about the call that failed** ⇒ ⇒
//
// ⇒ ⇒ **The caller talks about the call, not about the callee's own work**
// ⇒ ⇒ — the caller did not break, the call it made did not come back well
// ⇒ ⇒ ⇒ — and the words are its own ⇒ ⇒ ⇒ ⇒.
func callerFailureOf(hop *hop) string {
	if hop.service == queueWorker {
		return "the work for the queue could not be published"
	}
	switch {
	case hop.status == 504:
		return "the call to " + hop.service + " did not answer in time"
	case hop.origin:
		return "the call to " + hop.service + " did not go through"
	default:
		return "the call to " + hop.service + " came back with an error"
	}
}

// eventsOf: **the events a span carries** ⇒ ⇒ — and a span that did not fail
// carries none, because nothing happened inside it worth writing down ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The one event of a failed span is the exception** ⇒ ⇒ — the name
// the semantic conventions give it, its own moment, and the type, the
// message and the stack trace of the thing that broke ⇒ ⇒ ⇒ ⇒.
func eventsOf(hop *hop, service serviceTemplate, at int64, message string) []Event {
	if hop.status < 500 {
		return nil
	}
	kind := hop.exception
	if kind == "" {
		kind = "InternalError"
	}
	if message == "" {
		message = "the request did not go through"
	}
	return []Event{{
		TimeUnixNano: strconv.FormatInt(at, 10),
		Name:         "exception",
		Attributes: []KeyValue{
			Text("exception.type", kind),
			Text("exception.message", message),
			Text("exception.stacktrace", stacktraceOf(service, kind)),
		},
	}}
}

// stacktraceOf: **the stack a real exception carries** ⇒ ⇒ — the goroutine,
// the frame, the file and the line ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The service's own binary is in it** ⇒ ⇒ — and the line is the one
// the exception came from ⇒ ⇒ ⇒ — so the trace points at something real in
// the service that broke ⇒ ⇒ ⇒ ⇒.
func stacktraceOf(service serviceTemplate, kind string) string {
	goroutine := 1 + int(hashOf(service.name, kind, "goroutine")%512)
	line := 96 + int(hashOf(service.name, kind, "line")%420)
	return fmt.Sprintf("goroutine %d [running]:\nmain.handle(0xc0001a2b3c)\n\t/usr/local/bin/%s/server.go:%d +0x1f5\nruntime.goexit()",
		goroutine, service.process.executable, line)
}

// spanName: **the name of an operation** — the method and the route.
//
// ⇒ ⇒ **The route, not the path with the ids in it** ⇒ ⇒ — a span is named
// by the shape of the request, so the same route is one name everywhere ⇒ ⇒ ⇒.
func spanName(route route) string {
	method := route.method
	if method == "" {
		method = "GET"
	}
	path := route.path
	if path == "" {
		path = "/"
	}
	return method + " " + path
}

// callerSpanName: **the name of the call the caller made**.
func callerSpanName(hop *hop, caller serviceTemplate) string {
	if hop.service == queueWorker {
		return queueName + " publish"
	}
	return spanName(hop.route)
}

// calleeSpanAttributes: **what the callee's span knows** ⇒ ⇒ — the request
// it answered, the state it was in, and the store it works on ⇒ ⇒ ⇒.
func calleeSpanAttributes(hop *hop, request *request, service serviceTemplate, services []serviceTemplate) []KeyValue {
	path := concretePath(hop.route, request)
	query := queryOf(hop.route, request)
	attributes := []KeyValue{
		Text("http.method", hop.route.method),
		Text("http.route", hop.route.path),
		Text("http.target", requestTargetOf(path, query)),
		Number("http.status_code", int64(hop.status)),
		Text("user.id", request.user),
		Text("server.address", service.name),
		Text("deployment.environment", service.environment),
		Text("k8s.namespace.name", service.namespace),
		Text("thread.name", service.thread),
		// ⇒ ⇒ **The bones of the state machine** ⇒ ⇒ — the span says where
		// the request was when it was here ⇒ ⇒ ⇒.
		Text("state", hop.state),
		Text("state_from", hop.stateFrom),
		Text("state_to", hop.stateTo),
		Text("comment", hop.comment),
	}
	if hop.service != queueWorker {
		// ⇒ ⇒ **The wire's own facts** ⇒ ⇒ — the path that was asked for,
		// the client it came from and the protocol it came in on ⇒ ⇒ ⇒.
		attributes = append(attributes,
			Text("url.path", path),
			Text("client.address", clientAddressOf(hop, request, services)),
			Text("user_agent.original", userAgentOf(hop, request, services)),
			Text("network.protocol.version", protocolVersionOf(hop, services)),
		)
		if query != "" {
			attributes = append(attributes, Text("url.query", query))
		}
	}
	if service.database != "" {
		attributes = append(attributes, Text("db.system", service.database))
	}
	if hop.service == queueWorker {
		// ⇒ ⇒ **The queue is named** ⇒ ⇒ — the work went onto it, and that
		// is what the span is about ⇒ ⇒ ⇒.
		attributes = append(attributes,
			Text("messaging.system", service.database),
			Text("messaging.destination.name", queueName),
			Text("messaging.operation.type", "process"),
		)
	}
	return attributes
}

// callerSpanAttributes: **what the caller's span knows** ⇒ ⇒ — who it
// called, and how it went ⇒ ⇒ ⇒.
func callerSpanAttributes(hop *hop, caller serviceTemplate, request *request, services []serviceTemplate) []KeyValue {
	if hop.service == queueWorker {
		return []KeyValue{
			Text("messaging.system", caller.database),
			Text("messaging.destination.name", queueName),
			Text("messaging.operation.type", "publish"),
			Text("server.address", hop.service),
			Text("deployment.environment", caller.environment),
		}
	}
	path := concretePath(hop.route, request)
	query := queryOf(hop.route, request)
	attributes := []KeyValue{
		Text("rpc.system", "http"),
		Text("rpc.service", hop.service),
		Text("rpc.method", hop.route.method),
		Text("server.address", hop.service),
		Text("http.method", hop.route.method),
		Text("http.route", hop.route.path),
		Text("http.target", requestTargetOf(path, query)),
		Number("http.status_code", int64(hop.status)),
		Text("url.path", path),
		Text("network.protocol.version", protocolVersionOf(hop, services)),
		Text("deployment.environment", caller.environment),
	}
	if query != "" {
		attributes = append(attributes, Text("url.query", query))
	}
	return attributes
}

// newSpanID: **eight bytes of id**, in hex — the OTLP JSON's own spelling.
//
// ⇒ ⇒ **The bytes are drawn, not written** ⇒ ⇒ — so an id is as unique as
// the generator's randomness makes it ⇒ ⇒ ⇒.
func newSpanID(rng *rand.Rand) string {
	raw := make([]byte, 8)
	for index := range raw {
		raw[index] = byte(rng.Intn(256))
	}
	return hex.EncodeToString(raw)
}

// A group of spans — **the spans of one pod**, under one resource.
//
// ⇒ ⇒ **The pod is the resource** ⇒ ⇒ — the same as the records' ⇒ ⇒ ⇒ — so
// the spans of one service land on the pods that made them ⇒ ⇒ ⇒ ⇒.
type spanGroup struct {
	// The service the pod belongs to.
	service string
	// The pod the spans came from.
	pod pod
	// The spans, in time order.
	spans []Span
}

// buildSpans: **the spans of the dataset**, grouped by pod.
//
// ⇒ ⇒ **The spans come from the requests** ⇒ ⇒ — the tree each request made
// ⇒ ⇒ ⇒ — and a request's spans all land on the same pod of their service
// ⇒ ⇒ ⇒ ⇒.
func buildSpans(requests []request, services []serviceTemplate, fleet *fleet) []spanGroup {
	groups := map[string]*spanGroup{}
	order := []string{}

	groupFor := func(service string, at int64, key string) *spanGroup {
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
			group = &spanGroup{service: service, pod: one}
			groups[id] = group
			order = append(order, id)
		}
		return group
	}

	for _, request := range requests {
		for _, span := range request.spans {
			// ⇒ ⇒ **The pod is the one of the span's own moment** ⇒ ⇒ — the
			// same pod the record of the same hop lands on ⇒ ⇒ ⇒ — so a
			// reader finds the record and its span under one resource ⇒ ⇒ ⇒ ⇒.
			group := groupFor(span.service, span.start, request.traceID)
			group.spans = append(group.spans, span.toWire())
		}
	}

	out := make([]spanGroup, 0, len(order))
	for _, id := range order {
		group := groups[id]
		sort.SliceStable(group.spans, func(left, right int) bool {
			return group.spans[left].StartTimeUnixNano < group.spans[right].StartTimeUnixNano
		})
		out = append(out, *group)
	}
	return out
}

// toWire: **the span, in the shape the receiver reads** ⇒ ⇒ — the ids in
// hex, the moments as decimal strings, the status as the standard's own
// numbers ⇒ ⇒ ⇒.
func (s spanRecord) toWire() Span {
	return Span{
		TraceID:           s.trace,
		SpanID:            s.id,
		ParentSpanID:      s.parent,
		Name:              s.name,
		Kind:              s.kind,
		StartTimeUnixNano: strconv.FormatInt(s.start, 10),
		EndTimeUnixNano:   strconv.FormatInt(s.end, 10),
		Attributes:        s.attributes,
		Events:            s.events,
		Status:            &Status{Code: s.status, Message: s.message},
		Flags:             s.flags,
	}
}

// kindName: **the name of a kind** — for the manifest.
func kindName(kind int) string {
	switch kind {
	case spanKindInternal:
		return "internal"
	case spanKindServer:
		return "server"
	case spanKindClient:
		return "client"
	case spanKindProducer:
		return "producer"
	case spanKindConsumer:
		return "consumer"
	default:
		return "unspecified"
	}
}
