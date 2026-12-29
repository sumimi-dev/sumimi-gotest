package otel

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math/rand"
	"strconv"
	"time"
)

// The shape of the day.
//
// **The traffic is not even over the day** ⇒ ⇒ — a shop is quiet at night,
// busy in the working hours, and slower over lunch ⇒ ⇒ ⇒ — because a dataset
// that is flat over the day says nothing about when a system is busy ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The multiplier is a function of the hour of the day** ⇒ ⇒ — in UTC,
// because that is what a server's clock says ⇒ ⇒ ⇒ — and it is a table, not a
// curve, so a reader can see the numbers ⇒ ⇒ ⇒ ⇒.
var dayShape = map[int]float64{
	0: 0.12, 1: 0.08, 2: 0.06, 3: 0.06, 4: 0.10, 5: 0.22,
	6: 0.55, 7: 1.05, 8: 1.45, 9: 1.70, 10: 1.80, 11: 1.65,
	12: 0.95, 13: 1.30, 14: 1.65, 15: 1.70, 16: 1.60, 17: 1.35,
	18: 1.00, 19: 0.72, 20: 0.48, 21: 0.34, 22: 0.24, 23: 0.16,
}

// shapeAt: **the multiplier of the day** at a moment.
func shapeAt(moment int64) float64 {
	hour := int(time.Unix(0, moment).UTC().Hour())
	return dayShape[hour]
}

// The severities and their numbers — **OTel's own numbers** ⇒ ⇒ — TRACE is
// 1, DEBUG is 5, INFO is 9, WARN is 13, ERROR is 17, FATAL is 21 ⇒ ⇒ ⇒.
var severityNumbers = map[string]int{
	"TRACE": 1,
	"DEBUG": 5,
	"INFO":  9,
	"WARN":  13,
	"ERROR": 17,
	"FATAL": 21,
}

// The causes of a dependency's failure — **the words a service above the
// break has** ⇒ ⇒.
//
// ⇒ ⇒ **They are about the other service** ⇒ ⇒ — a caller does not blame
// its own code for a dependency that is down ⇒ ⇒ ⇒.
var dependencyCauses = []string{
	"the service below did not answer",
	"the dependency was down",
	"the call came back with an error",
}

// A request — **one customer's action**, from the storefront to the bank.
//
// **The generator makes requests, not records** ⇒ ⇒ — a record is the shadow
// of a hop, and a hop is the shadow of a request ⇒ ⇒ ⇒ — so the number of
// records follows from the number of requests ⇒ ⇒ ⇒ ⇒.
type request struct {
	// When it arrived.
	at int64
	// The kind of customer action.
	key string
	// The route it came in on.
	route route
	// The customer it is for.
	user string
	// The order it belongs to.
	order string
	// The trace — one id for the whole chain.
	traceID string
	// The same trace, in hex — the spelling the spans use.
	traceHex string
	// **The trace's flags** ⇒ ⇒ — the W3C trace flags, and bit 0 says the
	// trace was sampled ⇒ ⇒ ⇒ — and every span of the trace carries the
	// same ones ⇒ ⇒ ⇒ ⇒.
	flags uint32
	// The spans of the chain — the tree the instrumentation made.
	spans []spanRecord
	// The hops, in the order they happened.
	hops []hop
	// What happened to it: `ok`, `timeout` or `failed`.
	outcome string
}

// A hop — **one service's part of a request**.
type hop struct {
	// The service that handled it.
	service string
	// The index of the hop that called it — -1 for the root.
	parent int
	// The span — this hop's own, base64 on the wire.
	spanID string
	// The same span, in hex — what the server keeps in its column.
	spanHex string
	// The caller's side of the call — **the span this hop hangs under**
	// ⇒ ⇒ — the client's or the producer's, on the service above ⇒ ⇒ ⇒.
	callerSpanHex string
	// The route it answered on.
	route route
	// When it happened.
	at int64
	// How long the service itself worked.
	own int64
	// How long the whole subtree took — what the caller waited.
	total int64
	// The status it answered with.
	status int
	// The severity it logged at.
	severity string
	// The state the request is in here — the bone.
	state string
	// The state it came from.
	stateFrom string
	// The state it goes on to.
	stateTo string
	// What a person says about it — the skin.
	comment string
	// The body of the record.
	body string
	// **What went wrong** ⇒ ⇒ — the words the failure is reported in ⇒ ⇒ ⇒.
	failure string
	// **The kind of exception** ⇒ ⇒ — what a real instrumentation would
	// report as the type of the thing that broke ⇒ ⇒ ⇒.
	exception string
	// The service it called, if any.
	callee string
	// Whether this hop is the one where the request broke.
	origin bool
}

// The trace flags — **the W3C ones** ⇒ ⇒ — and bit 0 is the sampled bit ⇒
// ⇒ ⇒.
const (
	// The bit that says the trace was kept.
	sampledFlag = 1
)

// The sampler — **how many traces of a thousand are dropped** ⇒ ⇒.
//
// ⇒ ⇒ **A few** ⇒ ⇒ — a head sampler drops the ones it does not want, and
// a shop keeps most of what it sees ⇒ ⇒ ⇒ — and the ones it drops are still
// written, with the sampled bit clear ⇒ ⇒ ⇒ ⇒.
const unsampledPerMille = 30

// buildRequests: **the requests of the window**, in time order.
//
// **Every draw happens here** ⇒ ⇒ — the requests are made first, in a fixed
// order, and the records are made from them afterwards ⇒ ⇒ ⇒ — so the bytes
// do not depend on how the records were put together ⇒ ⇒ ⇒ ⇒.
func buildRequests(rng *rand.Rand, config Config, services []serviceTemplate, start, end int64, burst Burst) []request {
	minutes := requestsPerMinute(config, start)
	total := 0
	for _, count := range minutes {
		total += count
	}
	if total == 0 {
		return nil
	}

	requests := make([]request, 0, total)
	for index, count := range minutes {
		minuteStart := start + int64(index)*60*int64(time.Second)
		for number := 0; number < count; number++ {
			// **The moment is inside the minute** ⇒ ⇒ — and the shape of the
			// day already decided how many requests this minute has ⇒ ⇒ ⇒.
			at := minuteStart + rng.Int63n(60*int64(time.Second))
			requests = append(requests, buildRequest(rng, services, at, end, burst))
		}
	}
	return requests
}

// requestsPerMinute: **how many requests each minute has**.
//
// **The shape of the day decides** ⇒ ⇒ — a busy hour takes more of the
// requests than a quiet one ⇒ ⇒ ⇒ — and the total is the number that was
// asked for ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The fractions are carried** ⇒ ⇒ — a minute that is a tenth of a
// request passes that tenth to the next one, and a request is given out when
// the fractions add up to one ⇒ ⇒ ⇒ — so a quiet hour still gets its share,
// spread over its minutes, instead of nothing at all ⇒ ⇒ ⇒ ⇒.
func requestsPerMinute(config Config, start int64) []int {
	counts := make([]int, config.Minutes)
	if config.Minutes <= 0 {
		return counts
	}
	weights := make([]float64, config.Minutes)
	total := 0.0
	for index := range counts {
		weights[index] = shapeAt(start + int64(index)*60*int64(time.Second))
		total += weights[index]
	}
	if total <= 0 {
		return counts
	}
	exact := make([]float64, config.Minutes)
	used := 0
	carry := 0.0
	for index := range counts {
		exact[index] = float64(config.Requests) * weights[index] / total
		carry += exact[index]
		whole := int(carry)
		counts[index] = whole
		carry -= float64(whole)
		used += whole
	}
	// **The rest goes to the minutes with the biggest fractions** ⇒ ⇒ — in
	// order, so the outcome does not depend on a map's iteration ⇒ ⇒ ⇒.
	for left := config.Requests - used; left > 0; left-- {
		best := -1
		for index := range counts {
			if best == -1 || exact[index]-float64(counts[index]) > exact[best]-float64(counts[best]) {
				best = index
			}
		}
		if best == -1 {
			break
		}
		counts[best]++
	}
	return counts
}

// buildRequest: **one request**, from the storefront down.
func buildRequest(rng *rand.Rand, services []serviceTemplate, at, end int64, burst Burst) request {
	// ⇒ ⇒ **The request knocks on a door** ⇒ ⇒ — the services a customer can
	// reach, in proportion to their weight ⇒ ⇒ ⇒ — so the traffic starts
	// where the traffic starts ⇒ ⇒ ⇒ ⇒.
	entry := pickEntry(rng, services)

	// **The route decides the flow** ⇒ ⇒ — a browse or a checkout ⇒ ⇒ ⇒.
	entryRoute := pickRoute(rng, entry, "")
	key := entryRoute.key
	user := "user-" + strconv.Itoa(rng.Intn(entry.users))
	order := "ord-" + fmt.Sprintf("%06d", rng.Intn(1000000))

	// **The chain is built** ⇒ ⇒ — the calls of the catalogue, one service
	// after the other ⇒ ⇒ ⇒.
	hops := buildChain(rng, services, entry, entryRoute, key, at, end)

	// **The outcome decides the whole chain** ⇒ ⇒ — a success is INFO all
	// the way down, a failure is ERROR where it broke and ERROR in every
	// service that saw it ⇒ ⇒ ⇒.
	outcome, origin := decideOutcome(rng, hops, at, burst)

	// **The ids come last** ⇒ ⇒ — the trace is one id and every hop has its
	// own span ⇒ ⇒ ⇒.
	out := request{
		at:      at,
		key:     key,
		route:   entryRoute,
		user:    user,
		order:   order,
		hops:    hops,
		outcome: outcome,
	}
	traceRaw := randomBytes(rng, 16)
	out.traceID = base64.StdEncoding.EncodeToString(traceRaw)
	out.traceHex = hex.EncodeToString(traceRaw)

	// ⇒ ⇒ **The sampler decides** ⇒ ⇒ — the trace is kept, or it is dropped
	// on the way out ⇒ ⇒ ⇒ — and every span of it says the same thing ⇒ ⇒
	// ⇒ ⇒.
	out.flags = sampledFlag
	if rng.Intn(1000) < unsampledPerMille {
		out.flags = 0
	}

	// ⇒ ⇒ **The words come before the spans** ⇒ ⇒ — the span says how it
	// went, so the span is made after the chain knows ⇒ ⇒ ⇒.
	describe(rng, services, &out, origin)

	// ⇒ ⇒ **The spans come after the words** ⇒ ⇒ — the tree is built from
	// the chain, and the records are attached to it afterwards ⇒ ⇒ ⇒ ⇒.
	buildRequestSpans(rng, &out, services)
	return out
}

// decideOutcome: **what happened to the request**, and where.
//
// ⇒ ⇒ **The burst is the one thing that is not even** ⇒ ⇒ — inside the
// window the service breaks most of what passes through it ⇒ ⇒ ⇒ — so a
// query over the window finds something and a query over the rest does not
// ⇒ ⇒ ⇒ ⇒.
func decideOutcome(rng *rand.Rand, hops []hop, at int64, burst Burst) (string, int) {
	if len(hops) < 2 {
		return "ok", -1
	}
	// **The burst breaks what passes through it** ⇒ ⇒.
	if burst.Service != "" && at >= burst.StartUnixNano && at < burst.EndUnixNano {
		for index := range hops {
			if hops[index].service == burst.Service && rng.Intn(1000) < burstPressure(at, burst) {
				return "failed", index
			}
		}
	}
	// **The ordinary rate is small** ⇒ ⇒ — a service that fails one time in
	// seven is not shipping ⇒ ⇒ ⇒.
	switch draw := rng.Intn(1000); {
	case draw >= 990:
		return "failed", pickOrigin(rng, hops)
	case draw >= 980:
		return "timeout", pickOrigin(rng, hops)
	}
	return "ok", -1
}

// burstPressure: **how hard the burst is pushing** at a moment.
//
// ⇒ ⇒ **The pressure is a triangle** ⇒ ⇒ — it is worst in the middle of the
// window and gone at its edges ⇒ ⇒ ⇒ — so the burst has a heart, and the
// minute at the heart is both the worst minute for errors and the worst
// minute for latency ⇒ ⇒ ⇒ ⇒.
func burstPressure(at int64, burst Burst) int {
	width := burst.EndUnixNano - burst.StartUnixNano
	if width <= 0 {
		return 0
	}
	middle := burst.StartUnixNano + width/2
	distance := at - middle
	if distance < 0 {
		distance = -distance
	}
	pressure := 1 - float64(distance)/float64(width/2)
	if pressure < 0 {
		pressure = 0
	}
	return int(800 * pressure)
}

// pickOrigin: **the hop where the request broke** — the deeper ones are the
// likelier, because a dependency is what is down.
func pickOrigin(rng *rand.Rand, hops []hop) int {
	total := 0
	weights := make([]int, len(hops))
	for index := range hops {
		weights[index] = index + 1
		total += weights[index]
	}
	draw := rng.Intn(total)
	for index := range hops {
		if draw < weights[index] {
			return index
		}
		draw -= weights[index]
	}
	return len(hops) - 1
}

// buildChain: **the hops of a request**, in the order they happened.
//
// ⇒ ⇒ **A service either stops the request or calls onward** ⇒ ⇒ — a cache
// hit stops it, a call continues it ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The calls are one after the other** ⇒ ⇒ — the service waits for the
// first before it makes the second, so the records are in the order the
// work happened ⇒ ⇒ ⇒ ⇒.
func buildChain(rng *rand.Rand, services []serviceTemplate, entry serviceTemplate, entryRoute route, key string, at, end int64) []hop {
	hops := make([]hop, 0, 8)

	// **The walk is a recursion** ⇒ ⇒ — a service calls what it calls, and
	// the calls happen one after the other ⇒ ⇒ ⇒ ⇒.
	var walk func(service serviceTemplate, parent int, route route, key string, at int64, depth int)
	walk = func(service serviceTemplate, parent int, route route, key string, at int64, depth int) {
		index := len(hops)
		own := int64(float64(service.baseMillis) * (0.6 + 1.4*rng.Float64()) * float64(time.Millisecond))
		hops = append(hops, hop{
			service:  service.name,
			parent:   parent,
			route:    route,
			at:       at,
			own:      own,
			state:    service.state,
			severity: "INFO",
			status:   200,
			comment:  service.comment,
		})

		// **The request may stop here** ⇒ ⇒ — a cache hit, a rate limit, a
		// route that is not there ⇒ ⇒ ⇒.
		if behavior, ok := pickEnd(rng, service, key); ok {
			hops[index].status = behavior.status
			hops[index].severity = behavior.severity
			hops[index].state = behavior.state
			hops[index].comment = behavior.comment
			hops[index].body = behavior.body
			return
		}

		// **The calls happen one after the other** ⇒ ⇒ — the service waits
		// for the first before it makes the second ⇒ ⇒ ⇒ ⇒.
		childAt := at + own
		for _, out := range service.calls {
			if out.key != "" && out.key != key {
				continue
			}
			if rng.Intn(1000) >= out.p {
				continue
			}
			target, there := lookupService(services, out.to)
			if !there {
				// **The service is not in this dataset** ⇒ ⇒ — the call is
				// not made ⇒ ⇒ ⇒.
				continue
			}
			// ⇒ ⇒ **The kind of work goes on** ⇒ ⇒ — a call that does not
			// change the kind keeps the kind it was given ⇒ ⇒ ⇒ — so a
			// checkout stays a checkout all the way down ⇒ ⇒ ⇒ ⇒.
			childKey := out.toKey
			if childKey == "" {
				childKey = key
			}
			childRoute := pickRoute(rng, target, childKey)
			hops[index].callee = target.name
			walk(target, index, childRoute, childKey, childAt, depth+1)
			child := hops[len(hops)-1]
			childAt = child.at + child.total
		}
	}
	walk(entry, -1, entryRoute, key, at, 0)

	// **The totals run up the chain** ⇒ ⇒ — a caller waits for everything
	// below it ⇒ ⇒ ⇒.
	for index := len(hops) - 1; index >= 0; index-- {
		total := hops[index].own
		for other := index + 1; other < len(hops); other++ {
			if hops[other].parent == index {
				total += hops[other].total
			}
		}
		hops[index].total = total
	}

	// **The chain stays inside the window** ⇒ ⇒ — a request that would end
	// after the window starts a moment earlier ⇒ ⇒ ⇒.
	if len(hops) > 0 {
		last := hops[len(hops)-1]
		if last.at+last.total > end {
			shift := last.at + last.total - end
			for index := range hops {
				hops[index].at -= shift
			}
		}
	}
	return hops
}

// pickEntry: **the service a request knocks on** — the ones a customer can
// reach, in proportion to their weight.
func pickEntry(rng *rand.Rand, services []serviceTemplate) serviceTemplate {
	total := 0
	for _, service := range services {
		if service.entry && service.weight > 0 {
			total += service.weight
		}
	}
	if total <= 0 {
		return services[0]
	}
	draw := rng.Intn(total)
	for _, service := range services {
		if !service.entry || service.weight <= 0 {
			continue
		}
		if draw < service.weight {
			return service
		}
		draw -= service.weight
	}
	return services[0]
}

// serviceByName: **the template of a service**, by name.
func serviceByName(services []serviceTemplate, name string) serviceTemplate {
	for _, service := range services {
		if service.name == name {
			return service
		}
	}
	return serviceTemplate{name: name}
}

// lookupService: **the template of a service**, and whether it is in the
// dataset at all.
//
// ⇒ ⇒ **The dataset has a number of services** ⇒ ⇒ — the catalogue has
// eight, and a dataset takes the first few ⇒ ⇒ ⇒ — so a call to a service
// that is not in the dataset is a call that is not made ⇒ ⇒ ⇒ ⇒.
func lookupService(services []serviceTemplate, name string) (serviceTemplate, bool) {
	for _, service := range services {
		if service.name == name {
			return service, true
		}
	}
	return serviceTemplate{}, false
}

// pickEnd: **the way a request stops at a service**, if it stops here.
func pickEnd(rng *rand.Rand, service serviceTemplate, key string) (behavior, bool) {
	var matching []behavior
	total := 0
	for _, one := range service.ends {
		if one.key != "" && one.key != key {
			continue
		}
		matching = append(matching, one)
		total += one.p
	}
	if total == 0 || rng.Intn(1000) >= total {
		return behavior{}, false
	}
	draw := rng.Intn(total)
	for _, one := range matching {
		if draw < one.p {
			return one, true
		}
		draw -= one.p
	}
	return matching[0], true
}

// pickRoute: **the route a service answers on**, for a key.
func pickRoute(rng *rand.Rand, service serviceTemplate, key string) route {
	var matching []route
	for _, one := range service.routes {
		if one.key == "" || one.key == key {
			matching = append(matching, one)
		}
	}
	if len(matching) == 0 {
		matching = service.routes
	}
	return matching[rng.Intn(len(matching))]
}

// describe: **the words of a request** — the states, the statuses, the
// bodies and the comments.
func describe(rng *rand.Rand, services []serviceTemplate, out *request, origin int) {
	// ⇒ ⇒ **The failure walks the whole chain** ⇒ ⇒ — a dependency that is
	// down shows up in every service that touched it ⇒ ⇒ ⇒.
	for index := range out.hops {
		hop := &out.hops[index]
		service := serviceByName(services, hop.service)
		if origin >= 0 {
			switch {
			case index == origin:
				// **The hop that broke** ⇒ ⇒ — it is the one that says so
				// ⇒ ⇒ ⇒.
				hop.origin = true
				hop.status = 500
				hop.severity = "ERROR"
				if out.outcome == "timeout" {
					hop.severity = "WARN"
					hop.status = 504
				} else if rng.Intn(1000) < 150 {
					hop.severity = "FATAL"
				}
				hop.state = service.failedState
				hop.comment = "the request broke here"
				// **A broken call takes its time** ⇒ ⇒ — the acquirer that
				// finally says no does not say it at once ⇒ ⇒ ⇒.
				hop.own = int64(time.Duration(800+rng.Intn(4200)) * time.Millisecond)
			case index < origin:
				// **The callers see it too** ⇒ ⇒ — the dependency is down
				// ⇒ ⇒ ⇒.
				hop.status = 503
				hop.severity = "ERROR"
				if out.outcome == "timeout" {
					hop.severity = "WARN"
					hop.status = 504
				}
				hop.comment = "the service below broke"
			default:
				// **The hops below inherit it** ⇒ ⇒ — the work that was part
				// of the failed request did not happen either ⇒ ⇒ ⇒.
				hop.status = 503
				hop.severity = "ERROR"
				if out.outcome == "timeout" {
					hop.severity = "WARN"
					hop.status = 504
				}
				hop.comment = "the request failed above"
			}
		}
	}

	// **The bodies say what the hop did** ⇒ ⇒ — in terms of the route, the
	// order and the customer ⇒ ⇒ ⇒.
	for index := range out.hops {
		hop := &out.hops[index]
		service := serviceByName(services, hop.service)
		switch {
		case hop.origin:
			// ⇒ ⇒ **The hop that broke names the exception** ⇒ ⇒ — the
			// cause and the kind of thing that caused it go together ⇒ ⇒ ⇒.
			pick := rng.Intn(len(service.causes))
			cause := service.causes[pick]
			if out.outcome == "timeout" {
				hop.body = fill(service.timeouts[0], out, hop, "")
				hop.exception = "TimeoutError"
				break
			}
			hop.body = fill(service.failures[rng.Intn(len(service.failures))], out, hop, cause)
			hop.exception = service.exceptions[pick]
		case origin >= 0:
			// ⇒ ⇒ **The service above the break did not break itself** ⇒ ⇒ —
			// it is the dependency that is down ⇒ ⇒ ⇒.
			cause := dependencyCauses[rng.Intn(len(dependencyCauses))]
			if out.outcome == "timeout" {
				cause = "the call did not answer in time"
				hop.exception = "TimeoutError"
			} else {
				hop.exception = "ServiceUnavailableError"
			}
			hop.body = fill(service.upstream[rng.Intn(len(service.upstream))], out, hop, cause)
		case hop.body == "":
			hop.body = fill(service.bodies[rng.Intn(len(service.bodies))], out, hop, "")
		default:
			// ⇒ ⇒ **The ends say their own words** ⇒ ⇒ — a cache hit, a rate
			// limit ⇒ ⇒ ⇒ — and they have their own placeholders in them ⇒
			// ⇒ ⇒ ⇒.
			hop.body = fill(hop.body, out, hop, "")
		}
		// ⇒ ⇒ **A hop that failed says what went wrong** ⇒ ⇒ — the same
		// words the exception event and the span's status carry ⇒ ⇒ ⇒.
		if hop.status >= 500 {
			hop.failure = hop.body
		}
	}

	// ⇒ ⇒ **The totals run up the chain again** ⇒ ⇒ — a broken call takes
	// longer, so the callers wait longer too ⇒ ⇒ ⇒ ⇒.
	for index := len(out.hops) - 1; index >= 0; index-- {
		total := out.hops[index].own
		for other := index + 1; other < len(out.hops); other++ {
			if out.hops[other].parent == index {
				total += out.hops[other].total
			}
		}
		out.hops[index].total = total
	}

	// **The states follow the chain** ⇒ ⇒ — a record's state is where the
	// request is, the state it came from is where it was, and the state it
	// goes to is where it will be ⇒ ⇒ ⇒ ⇒.
	for index := range out.hops {
		out.hops[index].stateFrom = ""
		if index > 0 {
			out.hops[index].stateFrom = out.hops[index-1].state
		}
		out.hops[index].stateTo = out.hops[index].state
		if index+1 < len(out.hops) {
			out.hops[index].stateTo = out.hops[index+1].state
		}
	}
}

// fill: **the placeholders of a body**, filled in.
func fill(body string, out *request, hop *hop, cause string) string {
	method := hop.route.method
	if method == "" {
		method = "GET"
	}
	path := hop.route.path
	if path == "" {
		path = "/"
	}
	milliseconds := int(hop.own / int64(time.Millisecond))
	text := body
	text = replaceAll(text, "{{method}}", method)
	text = replaceAll(text, "{{route}}", path)
	text = replaceAll(text, "{{status}}", strconv.Itoa(hop.status))
	text = replaceAll(text, "{{ms}}", strconv.Itoa(milliseconds))
	text = replaceAll(text, "{{id}}", out.user)
	text = replaceAll(text, "{{user}}", out.user)
	text = replaceAll(text, "{{order}}", out.order)
	text = replaceAll(text, "{{callee}}", hop.callee)
	text = replaceAll(text, "{{cause}}", cause)
	return text
}

// replaceAll: **a string, with every occurrence replaced**.
func replaceAll(text, from, to string) string {
	if from == "" {
		return text
	}
	out := ""
	for {
		at := indexOf(text, from)
		if at < 0 {
			return out + text
		}
		out += text[:at] + to
		text = text[at+len(from):]
	}
}

// indexOf: **where a string appears**, or -1.
func indexOf(text, part string) int {
	for at := 0; at+len(part) <= len(text); at++ {
		if text[at:at+len(part)] == part {
			return at
		}
	}
	return -1
}
