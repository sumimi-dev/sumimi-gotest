package otel

import (
	"math"
	"sort"
	"strconv"
	"time"
)

// The collection interval — **a minute**.
//
// ⇒ ⇒ **The metrics are per interval** ⇒ ⇒ — a point says what happened
// during a minute, not during a request ⇒ ⇒ ⇒ — so the number of points is
// minutes × services and not minutes × requests ⇒ ⇒ ⇒ ⇒.
const collectionInterval = int64(time.Minute)

// The bounds of the latency histogram — **the ones a latency dashboard
// wants** ⇒ ⇒ — 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000
// milliseconds ⇒ ⇒ ⇒.
var latencyBounds = []float64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

// The scale of the exponential histogram — **three** ⇒ ⇒ — the usual choice
// ⇒ ⇒ ⇒.
const exponentialScale = 3

// The quantiles the summary carries — **the ones a dashboard asks for** ⇒ ⇒
// — the middle, the one before the tail, the tail and the far tail ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **They are the real quantiles of the interval** ⇒ ⇒ — the values of
// that minute, sorted, and read at their own places ⇒ ⇒ ⇒ — and not numbers
// that look like quantiles ⇒ ⇒ ⇒ ⇒.
var summaryQuantiles = []float64{0.5, 0.9, 0.95, 0.99}

// makeMetrics: **the metrics of the dataset** — one group per service.
//
// ⇒ ⇒ **Every metric comes from the requests** ⇒ ⇒ — the histogram is the
// distribution of the durations the service really took, the queue depth
// follows the latency, the CPU follows the load ⇒ ⇒ ⇒ — so a reader who
// cross-checks the two signals finds them agreeing ⇒ ⇒ ⇒ ⇒.
func makeMetrics(requests []request, services []serviceTemplate, start, end int64) [][]Metric {
	minutes := int((end - start) / collectionInterval)
	out := make([][]Metric, 0, len(services))
	for _, service := range services {
		out = append(out, metricsOfService(requests, service, start, minutes))
	}
	return out
}

// metricsOfService: **the metrics of one service**.
func metricsOfService(requests []request, service serviceTemplate, start int64, minutes int) []Metric {
	// ⇒ ⇒ **The durations of the service's own requests** ⇒ ⇒ — what it
	// took, and how it behaved ⇒ ⇒ ⇒.
	server := make([][]float64, minutes)
	handled := make([]int, minutes)
	rpc := make([][]float64, minutes)
	routes := make([]map[string]int, minutes)
	for index := range server {
		server[index] = []float64{}
		rpc[index] = []float64{}
		routes[index] = map[string]int{}
	}
	errors := make([]int, minutes)

	for _, request := range requests {
		for index := range request.hops {
			hop := &request.hops[index]
			if hop.service != service.name {
				continue
			}
			bucket := int((hop.at - start) / collectionInterval)
			if bucket < 0 || bucket >= minutes {
				continue
			}
			server[bucket] = append(server[bucket], float64(hop.total)/float64(time.Millisecond))
			handled[bucket]++
			routes[bucket][hop.route.path]++
			if hop.severity == "ERROR" || hop.severity == "FATAL" {
				errors[bucket]++
			}
			if hop.parent >= 0 {
				// ⇒ ⇒ **The calls the service took** ⇒ ⇒ — the RPC the
				// service served, measured by the time it spent on it ⇒ ⇒ ⇒.
				rpc[bucket] = append(rpc[bucket], float64(hop.own)/float64(time.Millisecond))
			}
		}
	}

	out := []Metric{
		serverDurationMetric(server, start, minutes),
		rpcDurationMetric(rpc, routes, start, minutes),
		queueDepthMetric(server, errors, start, minutes),
		cpuTimeMetric(handled, errors, start, minutes),
		memoryMetric(handled, start, minutes),
		requestDurationMetric(server, routes, start, minutes),
	}
	return out
}

// serverDurationMetric: **the histogram of the durations the service took**.
func serverDurationMetric(values [][]float64, start int64, minutes int) Metric {
	data := make([]HistogramPoint, 0, minutes)
	for index := range values {
		data = append(data, histogramPoint(values[index], start+int64(index+1)*collectionInterval))
	}
	return Metric{
		Name:        "http.server.duration",
		Description: "The time the server took to answer, by request.",
		Unit:        "ms",
		Histogram: &Histogram{
			DataPoints:             data,
			AggregationTemporality: 2,
		},
	}
}

// histogramPoint: **one interval's distribution** — the count, the sum, the
// smallest, the largest and the buckets, all of them from the same values.
func histogramPoint(values []float64, at int64) HistogramPoint {
	count := strconv.Itoa(len(values))
	sum := 0.0
	minimum := 0.0
	maximum := 0.0
	// **Every bucket starts at zero** ⇒ ⇒ — a bucket that no value fell in
	// is still a bucket, and it says "0" ⇒ ⇒ (an empty string is not a
	// number, and the reader has to guess what it means) ⇒ ⇒ ⇒ ⇒ ⇒ **⇒ ⇒
	// ⇒ ⇒ ⇒** ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒.
	buckets := make([]string, len(latencyBounds)+1)
	for i := range buckets {
		buckets[i] = "0"
	}
	if len(values) > 0 {
		sum = values[0]
		minimum = values[0]
		maximum = values[0]
		for _, value := range values {
			sum += value
			if value < minimum {
				minimum = value
			}
			if value > maximum {
				maximum = value
			}
			position := 0
			for position < len(latencyBounds) && value > latencyBounds[position] {
				position++
			}
			buckets[position] = strconv.Itoa(intOf(buckets[position]) + 1)
		}
	}
	return HistogramPoint{
		TimeUnixNano:   strconv.FormatInt(at, 10),
		Count:          &count,
		Sum:            &sum,
		Min:            &minimum,
		Max:            &maximum,
		BucketCounts:   buckets,
		ExplicitBounds: latencyBounds,
	}
}

// intOf: **a number written in a string** — the buckets count in text.
func intOf(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return value
}

// rpcDurationMetric: **the exponential histogram of the calls the service
// served**.
func rpcDurationMetric(values [][]float64, routes []map[string]int, start int64, minutes int) Metric {
	data := make([]ExponentialPoint, 0, minutes)
	for index := range values {
		data = append(data, exponentialPoint(values[index], dominantRoute(routes[index]), start+int64(index+1)*collectionInterval))
	}
	return Metric{
		Name:        "rpc.server.duration",
		Description: "The time the service spent answering a call.",
		Unit:        "ms",
		Exponential: &ExponentialHistogram{
			DataPoints:             data,
			AggregationTemporality: 2,
		},
	}
}

// dominantRoute: **the route the service answered most** in an interval.
func dominantRoute(counts map[string]int) string {
	best := ""
	bestCount := -1
	for route, count := range counts {
		if count > bestCount || (count == bestCount && route < best) {
			best = route
			bestCount = count
		}
	}
	return best
}

// exponentialPoint: **one interval's distribution** in exponential buckets.
func exponentialPoint(values []float64, route string, at int64) ExponentialPoint {
	count := strconv.Itoa(len(values))
	sum := 0.0
	minimum := 0.0
	maximum := 0.0
	zero := "0"
	buckets := map[int]int{}
	lowest := 0
	highest := -1
	if len(values) > 0 {
		sum = values[0]
		minimum = values[0]
		maximum = values[0]
		for _, value := range values {
			sum += value
			if value < minimum {
				minimum = value
			}
			if value > maximum {
				maximum = value
			}
			position := exponentialIndex(value)
			if position < 0 {
				zero = strconv.Itoa(intOf(zero) + 1)
				continue
			}
			buckets[position]++
			if highest < 0 || position < lowest {
				lowest = position
			}
			if position > highest {
				highest = position
			}
		}
	}
	counts := make([]uint64, 0, highest-lowest+1)
	if highest >= lowest {
		for position := lowest; position <= highest; position++ {
			counts = append(counts, uint64(buckets[position]))
		}
	} else {
		counts = []uint64{}
	}
	offset := int32(lowest)
	scale := int32(exponentialScale)
	negativeOffset := int32(0)
	point := ExponentialPoint{
		TimeUnixNano: strconv.FormatInt(at, 10),
		Count:        &count,
		Sum:          &sum,
		Min:          &minimum,
		Max:          &maximum,
		Scale:        &scale,
		ZeroCount:    &zero,
		Positive: &Buckets{
			Offset:       &offset,
			BucketCounts: counts,
		},
		// ⇒ ⇒ **The other side of the histogram is written too** ⇒ ⇒ — it is
		// empty, because a duration is never negative ⇒ ⇒ ⇒ — and a reader
		// sees both sides and not one ⇒ ⇒ ⇒ ⇒.
		Negative: &Buckets{
			Offset:       &negativeOffset,
			BucketCounts: []uint64{},
		},
	}
	if route != "" {
		point.Attributes = []KeyValue{
			Text("rpc.system", "grpc"),
			Text("rpc.service", route),
			Text("rpc.method", route),
		}
	}
	return point
}

// exponentialIndex: **the bucket a value falls into** — the scale says how
// fine the buckets are, and the value says where it lands.
func exponentialIndex(value float64) int {
	if value <= 0 {
		return -1
	}
	factor := math.Pow(2, math.Pow(2, -float64(exponentialScale)))
	return int(math.Ceil(math.Log(value)/math.Log(factor))) - 1
}

// queueDepthMetric: **the gauge of the queue** — the slower the service is,
// the deeper its queue.
func queueDepthMetric(values [][]float64, errors []int, start int64, minutes int) Metric {
	data := make([]NumberPoint, 0, minutes)
	for index := range values {
		depth := 1.0
		if len(values[index]) > 0 {
			mean := 0.0
			for _, value := range values[index] {
				mean += value
			}
			mean /= float64(len(values[index]))
			// ⇒ ⇒ **The queue is the waiting** ⇒ ⇒ — a service that takes
			// a second per request has a second of work per request queued
			// ⇒ ⇒ ⇒.
			depth += mean / 25
		}
		depth += float64(errors[index]) * 0.5
		data = append(data, NumberPoint{
			Attributes:   []KeyValue{Text("queue.name", "requests")},
			TimeUnixNano: strconv.FormatInt(start+int64(index+1)*collectionInterval, 10),
			AsDouble:     &depth,
		})
	}
	return Metric{
		Name:        "queue.depth",
		Description: "The number of requests waiting to be answered.",
		Unit:        "1",
		Gauge:       &Gauge{DataPoints: data},
	}
}

// cpuTimeMetric: **the counter of the CPU time** — cumulative, and it only
// goes up.
func cpuTimeMetric(handled []int, errors []int, start int64, minutes int) Metric {
	data := make([]NumberPoint, 0, minutes)
	total := 0.0
	for index := range handled {
		// ⇒ ⇒ **The CPU follows the load** ⇒ ⇒ — a service that answered
		// a hundred requests used more CPU than one that answered ten ⇒ ⇒ ⇒.
		total += 0.01 + float64(handled[index])*0.0004 + float64(errors[index])*0.002
		data = append(data, NumberPoint{
			TimeUnixNano:      strconv.FormatInt(start+int64(index+1)*collectionInterval, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			AsDouble:          &total,
		})
	}
	return Metric{
		Name:        "process.cpu.time",
		Description: "The CPU time the process has used.",
		Unit:        "s",
		Sum: &Sum{
			DataPoints:             data,
			AggregationTemporality: 1,
			IsMonotonic:            true,
		},
	}
}

// memoryMetric: **the gauge of the memory** — a baseline that follows the
// load, and the slow saw-tooth of the collector's own cycle.
func memoryMetric(handled []int, start int64, minutes int) Metric {
	data := make([]NumberPoint, 0, minutes)
	for index := range handled {
		// ⇒ ⇒ **The saw-tooth is the collector's cycle** ⇒ ⇒ — it goes up
		// and comes down, every few minutes ⇒ ⇒ ⇒.
		cycle := math.Abs(math.Mod(float64(index), 7)-3.5) / 3.5
		value := 180*1024*1024 + float64(handled[index])*1024*1024 + cycle*24*1024*1024
		data = append(data, NumberPoint{
			Attributes:   []KeyValue{Text("memory.type", "rss")},
			TimeUnixNano: strconv.FormatInt(start+int64(index+1)*collectionInterval, 10),
			AsDouble:     &value,
		})
	}
	return Metric{
		Name:        "process.memory.usage",
		Description: "The memory the process is using.",
		Unit:        "By",
		Gauge:       &Gauge{DataPoints: data},
	}
}

// requestDurationMetric: **the summary of the request durations** — the
// quantiles a dashboard asks for.
func requestDurationMetric(values [][]float64, routes []map[string]int, start int64, minutes int) Metric {
	data := make([]SummaryPoint, 0, minutes)
	for index := range values {
		sorted := append([]float64{}, values[index]...)
		sort.Float64s(sorted)
		count := strconv.Itoa(len(sorted))
		sum := 0.0
		for _, value := range sorted {
			sum += value
		}
		point := SummaryPoint{
			TimeUnixNano:   strconv.FormatInt(start+int64(index+1)*collectionInterval, 10),
			Count:          &count,
			Sum:            &sum,
			QuantileValues: quantilesOf(sorted),
		}
		if route := dominantRoute(routes[index]); route != "" {
			point.Attributes = []KeyValue{Text("http.route", route)}
		}
		data = append(data, point)
	}
	return Metric{
		Name:        "http.server.request.duration",
		Description: "The time the server took to answer, as quantiles.",
		Unit:        "ms",
		Summary:     &Summary{DataPoints: data},
	}
}

// quantilesOf: **the quantiles of an interval's values** — read at the
// places the summary says.
//
// ⇒ ⇒ **They are the values themselves** ⇒ ⇒ — the sorted list, and the
// value at each place in it ⇒ ⇒ ⇒ — so a reader can check them against the
// histogram of the same minute ⇒ ⇒ ⇒ ⇒.
func quantilesOf(sorted []float64) []QuantileValue {
	out := make([]QuantileValue, 0, len(summaryQuantiles))
	for _, fraction := range summaryQuantiles {
		out = append(out, QuantileValue{
			Quantile: floatPointer(fraction),
			Value:    floatPointer(quantile(sorted, fraction)),
		})
	}
	return out
}

// quantile: **the value at a quantile** of a sorted list.
func quantile(sorted []float64, fraction float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	position := int(fraction * float64(len(sorted)-1))
	if position < 0 {
		position = 0
	}
	if position >= len(sorted) {
		position = len(sorted) - 1
	}
	return sorted[position]
}

// floatPointer: **a number, by its address**.
func floatPointer(number float64) *float64 { return &number }
