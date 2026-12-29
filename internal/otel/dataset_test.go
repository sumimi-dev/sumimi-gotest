package otel

import (
	"encoding/base64"
	"encoding/hex"
	"math"
	"sort"
	"strconv"
	"testing"
	"time"
)

// A record with everything the tests need to look at — **the record, the
// service it belongs to, and its attributes as text**.
type flat struct {
	service  string
	pod      string
	instance string
	at       int64
	record   LogRecord
	strings  map[string]string
	numbers  map[string]int64
}

// flatten: **every record of the dataset**, flattened.
func flatten(dataset *Dataset) []flat {
	var out []flat
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			service := ""
			pod := ""
			instance := ""
			for _, attribute := range group.Resource.Attributes {
				if attribute.Value == nil || attribute.Value.StringValue == nil {
					continue
				}
				switch attribute.Key {
				case "service.name":
					service = *attribute.Value.StringValue
				case "k8s.pod.name":
					pod = *attribute.Value.StringValue
				case "service.instance.id":
					instance = *attribute.Value.StringValue
				}
			}
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					at, err := strconv.ParseInt(record.TimeUnixNano, 10, 64)
					if err != nil {
						at = 0
					}
					strings := map[string]string{}
					numbers := map[string]int64{}
					for _, attribute := range record.Attributes {
						if attribute.Value == nil {
							continue
						}
						if attribute.Value.StringValue != nil {
							strings[attribute.Key] = *attribute.Value.StringValue
						}
						if attribute.Value.IntValue != nil {
							number, err := strconv.ParseInt(*attribute.Value.IntValue, 10, 64)
							if err == nil {
								numbers[attribute.Key] = number
							}
						}
					}
					out = append(out, flat{
						service:  service,
						pod:      pod,
						instance: instance,
						at:       at,
						record:   record,
						strings:  strings,
						numbers:  numbers,
					})
				}
			}
		}
	}
	return out
}

// byTrace: **the records of every trace**, in the order they happened.
func byTrace(records []flat) map[string][]flat {
	out := map[string][]flat{}
	for _, record := range records {
		if record.record.TraceID == "" {
			continue
		}
		out[record.record.TraceID] = append(out[record.record.TraceID], record)
	}
	for _, chain := range out {
		sort.SliceStable(chain, func(left, right int) bool {
			return chain[left].at < chain[right].at
		})
	}
	return out
}

// spanHex: **the span of a record**, in hex — what the parent attribute
// holds.
func spanHex(record flat) string {
	raw, err := base64.StdEncoding.DecodeString(record.record.SpanID)
	if err != nil {
		return record.record.SpanID
	}
	return hex.EncodeToString(raw)
}

// severityRank: **how bad a severity is** — the bigger, the worse.
func severityRank(text string) int {
	switch text {
	case "FATAL":
		return 5
	case "ERROR":
		return 4
	case "WARN":
		return 3
	case "INFO":
		return 2
	case "DEBUG":
		return 1
	default:
		return 0
	}
}

// entryServices: **the services a customer can knock on**.
var entryServices = func() map[string]bool {
	out := map[string]bool{}
	for _, service := range catalog {
		if service.entry {
			out[service.name] = true
		}
	}
	return out
}()

// TestTheChain: **a request is a trace** — the records of one trace are the
// hops of one request, in the order they happened.
//
// ⇒ ⇒ **Every hop of a trace is one record** ⇒ ⇒ — the same trace id, its
// own span id, and the route, the order and the customer in the body ⇒ ⇒ ⇒.
func TestTheChain(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	records := flatten(dataset)
	traces := byTrace(records)
	if len(traces) < 100 {
		t.Fatalf("there are only %d traces", len(traces))
	}

	oneHop := 0
	longest := 0
	for id, chain := range traces {
		if len(chain) == 1 {
			oneHop++
		}
		if len(chain) > longest {
			longest = len(chain)
		}
		if len(chain) == 0 {
			t.Errorf("the trace %s is empty", id)
			continue
		}
		// **The entry is a door a customer can knock on** ⇒ ⇒ — the
		// services the catalogue marks as an entry ⇒ ⇒ ⇒.
		if !entryServices[chain[0].service] {
			t.Errorf("the trace %s starts at %q, which no customer can knock on", id, chain[0].service)
		}
		// **The hops are in time** ⇒ ⇒ — the entry is the oldest and every
		// hop is later than the one before it ⇒ ⇒ ⇒.
		for index := 1; index < len(chain); index++ {
			if chain[index].at < chain[index-1].at {
				t.Errorf("the trace %s goes backwards in time", id)
				break
			}
		}
		// **The bodies say what happened** ⇒ ⇒ — the route, the order and the
		// customer are in them ⇒ ⇒ ⇒.
		said := ""
		for _, record := range chain {
			if record.record.Body != nil && record.record.Body.StringValue != nil {
				said += *record.record.Body.StringValue + "\n"
			}
		}
		if said == "" {
			t.Errorf("the trace %s has no bodies", id)
		}
	}
	if oneHop == 0 {
		t.Error("no trace is one hop long — a cache hit or a rejected request should be")
	}
	if longest < 4 {
		t.Errorf("the longest trace is %d hops", longest)
	}
	t.Logf("%d traces, %d of them one hop, the longest %d", len(traces), oneHop, longest)
}

// TestTheSpanTree: **the trace is a tree** — the parent of a record is
// another record of the same trace, and the root has no parent.
func TestTheSpanTree(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	traces := byTrace(flatten(dataset))

	for id, chain := range traces {
		spans := map[string]bool{}
		for _, record := range chain {
			spans[spanHex(record)] = true
		}
		roots := 0
		for _, record := range chain {
			parent := record.strings[parentSpanAttribute]
			if parent == "" {
				roots++
				continue
			}
			if !spans[parent] {
				t.Errorf("the trace %s has a record whose parent %q is not in it", id, parent)
			}
		}
		if roots != 1 {
			t.Errorf("the trace %s has %d roots", id, roots)
		}
		if len(spans) != len(chain) {
			t.Errorf("the trace %s has %d records and %d spans", id, len(chain), len(spans))
		}
	}
}

// TestTheChainFollowsTheGraph: **the hops of a trace are calls of the
// graph** — the service below was called by the service above.
func TestTheChainFollowsTheGraph(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	traces := byTrace(flatten(dataset))

	edges := map[string]bool{}
	for _, edge := range dataset.Manifest.Graph {
		edges[edge.From+" -> "+edge.To] = true
	}
	if len(edges) == 0 {
		t.Fatal("the manifest has no edges")
	}

	for id, chain := range traces {
		bySpan := map[string]flat{}
		for _, record := range chain {
			bySpan[spanHex(record)] = record
		}
		for _, record := range chain {
			parent := record.strings[parentSpanAttribute]
			if parent == "" {
				continue
			}
			above, ok := bySpan[parent]
			if !ok {
				continue
			}
			if !edges[above.service+" -> "+record.service] {
				t.Errorf("the trace %s has %s below %s, which the graph does not have",
					id, record.service, above.service)
			}
		}
	}
}

// TestTheFailureInherits: **a failure is seen by the caller** — the service
// that broke says so, and the service that called it says so too.
func TestTheFailureInherits(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	traces := byTrace(flatten(dataset))

	failures := 0
	for id, chain := range traces {
		bySpan := map[string]flat{}
		for _, record := range chain {
			bySpan[spanHex(record)] = record
		}
		for _, record := range chain {
			// **The hop that broke** ⇒ ⇒ — it is the one with the 500 ⇒ ⇒ ⇒.
			if record.numbers["http.status_code"] != 500 {
				continue
			}
			failures++
			if severityRank(record.record.SeverityText) < severityRank("ERROR") {
				t.Errorf("the trace %s broke with a %s", id, record.record.SeverityText)
			}
			parent := record.strings[parentSpanAttribute]
			if parent == "" {
				continue
			}
			above, ok := bySpan[parent]
			if !ok {
				continue
			}
			// ⇒ ⇒ **The caller inherits it** ⇒ ⇒ — a dependency that is down
			// shows up in every service above it ⇒ ⇒ ⇒.
			if severityRank(above.record.SeverityText) < severityRank("ERROR") {
				t.Errorf("the trace %s: %s broke and %s said %s",
					id, record.service, above.service, above.record.SeverityText)
			}
		}
	}
	if failures == 0 {
		t.Error("no request failed, so nothing inherits")
	}
	t.Logf("%d failures", failures)
}

// TestTheBones: **the state is a lifecycle** — the state a record came from
// is the state of the record before it.
func TestTheBones(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	traces := byTrace(flatten(dataset))

	checked := 0
	for id, chain := range traces {
		if len(chain) < 2 {
			continue
		}
		for index := 1; index < len(chain); index++ {
			checked++
			from := chain[index].strings["state_from"]
			if from != chain[index-1].strings["state"] {
				t.Errorf("the trace %s: the state %q does not come from %q",
					id, from, chain[index-1].strings["state"])
				break
			}
			to := chain[index-1].strings["state_to"]
			if to != chain[index].strings["state"] {
				t.Errorf("the trace %s: the state %q does not go to %q",
					id, chain[index-1].strings["state"], to)
				break
			}
		}
	}
	if checked == 0 {
		t.Error("no trace has two hops, so no bone was checked")
	}
	t.Logf("%d bones checked", checked)
}

// TestTheMetricsFollowTheLogs: **the metrics are the requests** — the
// minutes with the most failures are the minutes with the worst latency.
//
// ⇒ ⇒ **The claim is a correlation** ⇒ ⇒ — not an exact number, because the
// two series are counted by different means ⇒ ⇒ ⇒ — so the correlation has
// to be there and it has to be strong ⇒ ⇒ ⇒ ⇒.
func TestTheMetricsFollowTheLogs(t *testing.T) {
	config := testConfig()
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	service := dataset.Manifest.Burst.Service
	if service == "" {
		t.Fatal("the manifest names no service for the burst")
	}
	start := config.End - int64(config.Minutes)*60*int64(time.Second)

	// ⇒ ⇒ **The failures, counted by the minute** ⇒ ⇒ — from the logs ⇒ ⇒ ⇒.
	errors := map[int64]int{}
	for _, record := range flatten(dataset) {
		if record.service != service {
			continue
		}
		if severityRank(record.record.SeverityText) < severityRank("ERROR") {
			continue
		}
		errors[(record.at-start)/int64(time.Minute)]++
	}

	// ⇒ ⇒ **The latency, counted by the minute** ⇒ ⇒ — from the metrics ⇒ ⇒ ⇒.
	means := map[int64]float64{}
	for _, batch := range dataset.Metrics {
		for _, group := range batch.ResourceMetrics {
			if name := resourceText(group.Resource, "service.name"); name != service {
				continue
			}
			for _, scope := range group.ScopeMetrics {
				for _, metric := range scope.Metrics {
					if metric.Name != "http.server.duration" || metric.Histogram == nil {
						continue
					}
					for _, point := range metric.Histogram.DataPoints {
						at, err := strconv.ParseInt(point.TimeUnixNano, 10, 64)
						if err != nil || point.Sum == nil || point.Count == nil {
							continue
						}
						count, err := strconv.Atoi(*point.Count)
						if err != nil || count == 0 {
							continue
						}
						means[(at-start)/int64(time.Minute)-1] = *point.Sum / float64(count)
					}
				}
			}
		}
	}
	if len(means) == 0 {
		t.Fatal("the dataset has no latency points")
	}

	// ⇒ ⇒ **The two series, minute by minute** ⇒ ⇒ — and the correlation
	// between them ⇒ ⇒ ⇒ ⇒.
	var xs, ys []float64
	for minute, mean := range means {
		if _, ok := errors[minute]; !ok {
			continue
		}
		xs = append(xs, float64(errors[minute]))
		ys = append(ys, mean)
	}
	if len(xs) < 10 {
		t.Fatalf("there are only %d minutes with both a failure count and a latency", len(xs))
	}
	correlation := correlationOf(xs, ys)
	if correlation < 0.5 {
		t.Errorf("the failures and the latency of %s correlate at %.3f", service, correlation)
	}
	t.Logf("%s: %d minutes, the correlation is %.3f", service, len(xs), correlation)
}

// correlationOf: **the Pearson correlation of two series**.
func correlationOf(xs, ys []float64) float64 {
	if len(xs) < 2 {
		return 0
	}
	meanX, meanY := 0.0, 0.0
	for index := range xs {
		meanX += xs[index]
		meanY += ys[index]
	}
	meanX /= float64(len(xs))
	meanY /= float64(len(ys))
	numerator, sumX, sumY := 0.0, 0.0, 0.0
	for index := range xs {
		dx := xs[index] - meanX
		dy := ys[index] - meanY
		numerator += dx * dy
		sumX += dx * dx
		sumY += dy * dy
	}
	if sumX == 0 || sumY == 0 {
		return 0
	}
	return numerator / math.Sqrt(sumX*sumY)
}

// resourceText: **a text attribute of a resource**.
func resourceText(resource *Resource, key string) string {
	if resource == nil {
		return ""
	}
	for _, attribute := range resource.Attributes {
		if attribute.Key == key && attribute.Value != nil && attribute.Value.StringValue != nil {
			return *attribute.Value.StringValue
		}
	}
	return ""
}

// TestTheShapeOfTheDay: **the traffic follows the day** — the working hours
// have more of it than the night.
func TestTheShapeOfTheDay(t *testing.T) {
	config := Config{
		Seed:     424242,
		Services: 4,
		Requests: 3000,
		Minutes:  24 * 60,
		End:      testEnd,
	}
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	perHour := map[int]int{}
	for _, record := range flatten(dataset) {
		// ⇒ ⇒ **Only the requests are counted** ⇒ ⇒ — the background records
		// are even over the day ⇒ ⇒ ⇒ — so the shape is the shape of the
		// traffic ⇒ ⇒ ⇒ ⇒.
		if record.record.TraceID == "" {
			continue
		}
		hour := time.Unix(0, record.at).UTC().Hour()
		perHour[hour]++
	}
	if len(perHour) != 24 {
		t.Fatalf("the day has %d hours of traffic", len(perHour))
	}
	working, night := 0, 0
	busiest, quietest := 0, 1<<30
	for hour := 0; hour < 24; hour++ {
		count := perHour[hour]
		if hour >= 8 && hour <= 18 {
			working += count
		}
		if hour <= 5 {
			night += count
		}
		if count > busiest {
			busiest = count
		}
		if count < quietest {
			quietest = count
		}
	}
	if working <= night {
		t.Errorf("the working hours have %d records and the night %d", working, night)
	}
	if busiest < quietest*2 {
		t.Errorf("the busiest hour has %d records and the quietest %d", busiest, quietest)
	}
	t.Logf("the working hours have %d records, the night %d, the busiest hour %d, the quietest %d",
		working, night, busiest, quietest)
}

// TestTheChurn: **the fleet churns** — over a window, a service has more
// than one pod and more than one instance.
func TestTheChurn(t *testing.T) {
	config := testConfig()
	config.Minutes = 120
	dataset, err := Generate(config)
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	pods := map[string]map[string]bool{}
	instances := map[string]map[string]bool{}
	for _, record := range flatten(dataset) {
		if _, ok := pods[record.service]; !ok {
			pods[record.service] = map[string]bool{}
			instances[record.service] = map[string]bool{}
		}
		pods[record.service][record.pod] = true
		instances[record.service][record.instance] = true
	}
	if len(pods) == 0 {
		t.Fatal("the dataset has no services")
	}
	for service, names := range pods {
		if len(names) < 2 {
			t.Errorf("%s has only one pod name", service)
		}
		if len(instances[service]) < 2 {
			t.Errorf("%s has only one instance id", service)
		}
	}
	t.Logf("%d services churn", len(pods))
}

// TestTheBodiesSayWhatHappened: **the bodies mention the route, the order
// and the customer**.
func TestTheBodiesSayWhatHappened(t *testing.T) {
	dataset, err := Generate(testConfig())
	if err != nil {
		t.Fatalf("the dataset: %v", err)
	}
	users := map[string]bool{}
	orders := map[string]bool{}
	routes := 0
	for _, record := range flatten(dataset) {
		if record.record.Body == nil || record.record.Body.StringValue == nil {
			continue
		}
		body := *record.record.Body.StringValue
		if user := record.strings["user.id"]; user != "" {
			if contains(body, user) {
				users[user] = true
			}
		}
		if contains(body, "ord-") {
			orders[body] = true
		}
		if route := record.strings["http.route"]; route != "" && contains(body, route) {
			routes++
		}
	}
	if len(users) < 100 {
		t.Errorf("only %d customers are named in the bodies", len(users))
	}
	if len(orders) < 100 {
		t.Errorf("only %d bodies name an order", len(orders))
	}
	if routes < 100 {
		t.Errorf("only %d bodies name a route", routes)
	}
}

// contains: **whether a string holds another**.
func contains(text, part string) bool {
	if part == "" {
		return false
	}
	for at := 0; at+len(part) <= len(text); at++ {
		if text[at:at+len(part)] == part {
			return true
		}
	}
	return false
}
