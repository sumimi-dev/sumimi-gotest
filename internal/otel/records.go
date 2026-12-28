package otel

import (
	"math/rand"
	"strconv"
	"strings"
)

// The severities, and their numbers.
//
// **OTel's own numbers** ⇒ ⇒ — TRACE is 1, DEBUG is 5, INFO is 9, WARN is
// 13, ERROR is 17, FATAL is 21 ⇒ ⇒ ⇒ — so a reader of the file knows what
// the severity means without looking it up ⇒ ⇒ ⇒ ⇒.
var severities = []severity{
	{"TRACE", 1, 20},
	{"DEBUG", 5, 80},
	{"INFO", 9, 800},
	{"WARN", 13, 70},
	{"ERROR", 17, 25},
	{"FATAL", 21, 5},
}

// A severity: its text, its number, and how much of it there is.
type severity struct {
	Text   string
	Number int
	// How many of a thousand records carry it, outside the burst.
	Weight int
}

// makeRecords: the log records of one service.
//
// **The records are spread over the whole range** ⇒ ⇒ — the moment of each
// is drawn from it, with the service's own clock offset on top ⇒ ⇒ ⇒ — so
// the records of the services interleave the way the records of a real
// fleet do ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The burst is the one thing that is not even** ⇒ ⇒ — inside the
// burst window the service mostly fails ⇒ ⇒ ⇒ — so a query over the window
// finds something and a query over the rest does not ⇒ ⇒ ⇒ ⇒.
func makeRecords(rng *rand.Rand, service serviceTemplate, config Config, start, span int64, burst Burst, index, serviceCount int) []LogRecord {
	count := shareOf(config.Logs, service.weight, index, serviceCount)
	if count == 0 {
		return nil
	}
	records := make([]LogRecord, 0, count)
	for number := 0; number < count; number++ {
		// **The moment is inside the range** ⇒ ⇒ — and the service's clock
		// is off by a little, so the records of two services do not land
		// on the same nanosecond ⇒ ⇒ ⇒.
		moment := start + rng.Int63n(span) + service.clockSkew

		picked := pickSeverity(rng)
		if service.name == burst.Service && moment >= burst.StartUnixNano && moment < burst.EndUnixNano {
			// **Inside the burst the service is broken** ⇒ ⇒ — most of what
			// it says is a failure ⇒ ⇒ ⇒ — which is what makes the window
			// worth filtering for ⇒ ⇒ ⇒ ⇒.
			picked = pickSeverityWeighted(rng, map[string]int{
				"TRACE": 0, "DEBUG": 20, "INFO": 80, "WARN": 100, "ERROR": 600, "FATAL": 200,
			})
		}

		route := service.routes[rng.Intn(len(service.routes))]
		status := statusFor(picked.Text, rng)
		milliseconds := 1 + rng.Intn(400)
		userID := "user-" + strconv.Itoa(rng.Intn(service.users))
		pod := service.name + "-" + strings.TrimPrefix(service.instance, "-") + "-" + strconv.Itoa(rng.Intn(1000))

		record := LogRecord{
			TimeUnixNano:         strconv.FormatInt(moment, 10),
			ObservedTimeUnixNano: strconv.FormatInt(moment+rng.Int63n(2_000_000), 10),
			SeverityNumber:       picked.Number,
			SeverityText:         picked.Text,
			Body:                 StringValue(fillBody(rng, service, route, status, milliseconds, userID)),
			Attributes:           recordAttributes(service, route, status, milliseconds, userID, pod),
			Flags:                uint32(rng.Intn(2)),
		}

		// **Some of the records belong to a trace** ⇒ ⇒ — a third of them,
		// which is about what a real service produces ⇒ ⇒ ⇒ — so the trace
		// and span columns are not empty everywhere ⇒ ⇒ ⇒ ⇒.
		if rng.Intn(3) == 0 {
			record.TraceID, record.SpanID = traceAndSpan(rng)
		}

		// **Some of the records are a state machine's snapshot** ⇒ ⇒ — a
		// fifth of them ⇒ ⇒ ⇒ — so the bones and the skin have something in
		// them ⇒ ⇒ ⇒ ⇒.
		if rng.Intn(5) == 0 {
			record.Attributes = append(record.Attributes, stateAttributes(rng, service)...)
		}

		records = append(records, record)
	}
	return records
}

// shareOf: how many records one service has.
//
// **The traffic is not even** ⇒ ⇒ — the gateway has more of it than the
// payment service ⇒ ⇒ ⇒ — and the count is exact, so the dataset has the
// number of records that was asked for ⇒ ⇒ ⇒ ⇒.
func shareOf(total, weight, index, serviceCount int) int {
	weights := 0
	for _, service := range catalog[:serviceCount] {
		weights += service.weight
	}
	assigned := 0
	for other, service := range catalog[:serviceCount] {
		if other == index {
			continue
		}
		assigned += total * service.weight / weights
	}
	if index == 0 {
		// **The first service takes the remainder** ⇒ ⇒ — so the counts add
		// up to the number that was asked for, with nothing lost to the
		// division ⇒ ⇒ ⇒.
		return total - assigned
	}
	return total * weight / weights
}

// pickSeverity: a severity, by the ordinary mix.
func pickSeverity(rng *rand.Rand) severity {
	weights := map[string]int{}
	for _, one := range severities {
		weights[one.Text] = one.Weight
	}
	return pickSeverityWeighted(rng, weights)
}

// pickSeverityWeighted: a severity, by the weights given.
//
// **The draw is one number against the total** ⇒ ⇒ — so the mix is the
// mix ⇒ ⇒ ⇒ — and the weights are the same on every run ⇒ ⇒ ⇒ ⇒.
func pickSeverityWeighted(rng *rand.Rand, weights map[string]int) severity {
	total := 0
	for _, one := range severities {
		total += weights[one.Text]
	}
	draw := rng.Intn(total)
	for _, one := range severities {
		if draw < weights[one.Text] {
			return one
		}
		draw -= weights[one.Text]
	}
	return severities[2]
}

// statusFor: the status code a record of this severity carries.
//
// **A failure is a failure on the wire too** ⇒ ⇒ — the status follows the
// severity ⇒ ⇒ ⇒ — so a filter on the status and a filter on the severity
// find the same records ⇒ ⇒ ⇒ ⇒.
func statusFor(text string, rng *rand.Rand) int {
	switch text {
	case "FATAL":
		return 500
	case "ERROR":
		if rng.Intn(2) == 0 {
			return 500
		}
		return 503
	case "WARN":
		if rng.Intn(3) == 0 {
			return 429
		}
		return 503
	case "INFO", "DEBUG", "TRACE":
		if rng.Intn(20) == 0 {
			return 404
		}
		return 200
	}
	return 200
}

// fillBody: the body of a record.
//
// **The body says what happened** ⇒ ⇒ — the route, the status, the time it
// took, the user ⇒ ⇒ ⇒ — because a body of "hello world" tells a reader
// nothing about the dataset ⇒ ⇒ ⇒ ⇒.
func fillBody(rng *rand.Rand, service serviceTemplate, route route, status, milliseconds int, userID string) string {
	body := service.bodies[rng.Intn(len(service.bodies))]
	body = strings.ReplaceAll(body, "{{method}}", route.method)
	body = strings.ReplaceAll(body, "{{route}}", route.path)
	body = strings.ReplaceAll(body, "{{status}}", strconv.Itoa(status))
	body = strings.ReplaceAll(body, "{{ms}}", strconv.Itoa(milliseconds))
	body = strings.ReplaceAll(body, "{{id}}", userID)
	return body
}
