package otel

import (
	"math/rand"
	"strconv"
)

// The bounds of the histograms.
//
// **The bounds are the ones a latency dashboard wants** ⇒ ⇒ — 5, 10, 25,
// 50, 100, 250, 500, 1000, 2500, 5000 milliseconds ⇒ ⇒ ⇒ — so the buckets
// say where the time went, and not only how much of it there was ⇒ ⇒ ⇒ ⇒.
var histogramBounds = []float64{5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

// makeMetrics: the metrics of one service.
//
// **All five kinds the server knows are here** ⇒ ⇒ — a gauge, a sum, a
// histogram, an exponential histogram and a summary ⇒ ⇒ ⇒ — because a
// server that only ever sees one kind of metric is a server whose other
// four kinds were never tested ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The points carry their own attributes** ⇒ ⇒ — the route, the
// method, the status ⇒ ⇒ ⇒ — so the metric→attribute path has something to
// project ⇒ ⇒ ⇒ ⇒.
func makeMetrics(rng *rand.Rand, service serviceTemplate, start, span int64, burst Burst) []Metric {
	// **The points are spread over the range** ⇒ ⇒ — one every half a
	// minute, with the last one before the end ⇒ ⇒ ⇒.
	step := int64(30) * 1_000_000_000
	if step > span {
		step = span
	}
	points := int(span / step)
	if points < 2 {
		points = 2
	}

	metrics := []Metric{
		gaugeOf(rng, service, start, step, points, burst),
		memoryOf(rng, service, start, step, points),
		sumOf(rng, service, start, step, points),
		histogramOf(rng, service, start, step, points),
		exponentialOf(rng, service, start, step, points),
		summaryOf(rng, service, start, step, points),
	}
	return metrics
}

// memoryOf: a gauge — **the memory the process uses**.
//
// **The unit is bytes** ⇒ ⇒ — `By`, the unit OTel says for bytes ⇒ ⇒ ⇒ — so
// the unit column has a value that is neither a time nor a count ⇒ ⇒ ⇒ ⇒.
func memoryOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int) Metric {
	data := make([]NumberPoint, 0, points)
	for index := 0; index < points; index++ {
		value := float64(180*1024*1024 + rng.Intn(220*1024*1024))
		data = append(data, NumberPoint{
			Attributes:        []KeyValue{Text("memory.type", "rss")},
			TimeUnixNano:      strconv.FormatInt(start+int64(index)*step, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			AsDouble:          &value,
		})
	}
	return Metric{
		Name:        "process.memory.usage",
		Description: "The memory the process is using.",
		Unit:        "By",
		Gauge:       &Gauge{DataPoints: data},
	}
}

// gaugeOf: a gauge — **a number that goes up and down**.
//
// **The queue follows the burst** ⇒ ⇒ — it grows while the service is
// broken and drains after ⇒ ⇒ ⇒ — so the gauge and the logs tell the same
// story from two sides ⇒ ⇒ ⇒ ⇒.
func gaugeOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int, burst Burst) Metric {
	data := make([]NumberPoint, 0, points)
	for index := 0; index < points; index++ {
		moment := start + int64(index)*step
		value := float64(5 + rng.Intn(30))
		if service.name == burst.Service && moment >= burst.StartUnixNano && moment < burst.EndUnixNano {
			value = float64(60 + rng.Intn(180))
		}
		data = append(data, NumberPoint{
			Attributes:        []KeyValue{Text("queue.name", "orders")},
			TimeUnixNano:      strconv.FormatInt(start+int64(index)*step, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			AsDouble:          &value,
		})
	}
	return Metric{
		Name:        "queue.depth",
		Description: "The number of jobs waiting in the queue.",
		Unit:        "1",
		Gauge:       &Gauge{DataPoints: data},
	}
}

// sumOf: a sum — **a counter that only goes up**.
//
// **The temporality is cumulative** ⇒ ⇒ — the number is the total since
// the start, not the total of the last interval ⇒ ⇒ ⇒ — which is what a
// counter means ⇒ ⇒ ⇒ ⇒.
func sumOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int) Metric {
	data := make([]NumberPoint, 0, points)
	total := int64(0)
	for index := 0; index < points; index++ {
		total += int64(1 + rng.Intn(20))
		moment := strconv.FormatInt(start+int64(index)*step, 10)
		value := strconv.FormatInt(total, 10)
		data = append(data, NumberPoint{
			TimeUnixNano:      moment,
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			AsInt:             &value,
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

// histogramOf: a histogram — **the distribution of a latency**.
//
// **The buckets are filled and the count, sum, min and max agree with
// them** ⇒ ⇒ — a reader who checks the numbers finds them consistent ⇒ ⇒
// ⇒ — because a histogram whose totals do not match its buckets is a
// dataset that teaches nothing ⇒ ⇒ ⇒ ⇒.
func histogramOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int) Metric {
	data := make([]HistogramPoint, 0, points)
	for index := 0; index < points; index++ {
		count := uint64(1 + rng.Intn(60))
		buckets := make([]uint64, 0, len(histogramBounds)+1)
		remaining := count
		for range histogramBounds {
			taken := uint64(0)
			if remaining > 0 {
				taken = remaining / uint64(len(histogramBounds)+1)
				if taken == 0 {
					taken = 1
				}
				if taken > remaining {
					taken = remaining
				}
				remaining -= taken
			}
			buckets = append(buckets, taken)
		}
		buckets = append(buckets, remaining)

		sum := float64(count) * float64(20+rng.Intn(180))
		minimum := float64(1 + rng.Intn(20))
		maximum := minimum + float64(rng.Intn(900))
		countCopy := count
		sumCopy := sum
		minimumCopy := minimum
		maximumCopy := maximum
		data = append(data, HistogramPoint{
			Attributes: []KeyValue{
				Text("http.route", service.routes[rng.Intn(len(service.routes))].path),
				Text("http.method", service.routes[rng.Intn(len(service.routes))].method),
				Text("http.status_code", "200"),
			},
			TimeUnixNano:      strconv.FormatInt(start+int64(index)*step, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			Count:             &countCopy,
			Sum:               &sumCopy,
			Min:               &minimumCopy,
			Max:               &maximumCopy,
			BucketCounts:      buckets,
			ExplicitBounds:    histogramBounds,
		})
	}
	return Metric{
		Name:        "http.server.duration",
		Description: "The time the server took to answer, by route.",
		Unit:        "ms",
		Histogram: &Histogram{
			DataPoints:             data,
			AggregationTemporality: 2,
		},
	}
}

// exponentialOf: an exponential histogram — **the same distribution, in
// buckets that grow with the value**.
//
// **The scale says how fine the buckets are** ⇒ ⇒ — three is the usual
// choice ⇒ ⇒ ⇒ — and the positive buckets hold the counts ⇒ ⇒ ⇒ ⇒.
func exponentialOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int) Metric {
	data := make([]ExponentialPoint, 0, points)
	scale := int32(3)
	for index := 0; index < points; index++ {
		count := uint64(10 + rng.Intn(200))
		buckets := make([]uint64, 12)
		remaining := count
		for position := range buckets {
			taken := remaining / uint64(len(buckets))
			if position == 0 && taken == 0 && remaining > 0 {
				taken = 1
			}
			if taken > remaining {
				taken = remaining
			}
			buckets[position] = taken
			remaining -= taken
		}
		offset := int32(rng.Intn(4))
		zero := uint64(rng.Intn(3))
		countCopy := count
		sum := float64(count) * float64(30+rng.Intn(120))
		sumCopy := sum
		minimum := float64(1 + rng.Intn(10))
		maximum := minimum + float64(rng.Intn(400))
		minimumCopy := minimum
		maximumCopy := maximum
		zeroCopy := zero
		data = append(data, ExponentialPoint{
			Attributes: []KeyValue{
				Text("rpc.system", "grpc"),
				Text("rpc.service", service.name),
			},
			TimeUnixNano:      strconv.FormatInt(start+int64(index)*step, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			Count:             &countCopy,
			Sum:               &sumCopy,
			Min:               &minimumCopy,
			Max:               &maximumCopy,
			Scale:             &scale,
			ZeroCount:         &zeroCopy,
			Positive:          &Buckets{Offset: &offset, BucketCounts: buckets},
		})
	}
	return Metric{
		Name:        "rpc.server.duration",
		Description: "The time the server took to answer a call, in exponential buckets.",
		Unit:        "ms",
		Exponential: &ExponentialHistogram{
			DataPoints:             data,
			AggregationTemporality: 2,
		},
	}
}

// summaryOf: a summary — **the distribution as quantiles**.
//
// **The quantiles are the usual three** ⇒ ⇒ — the median, the ninety-fifth
// and the ninety-ninth ⇒ ⇒ ⇒ — and the value rises from one to the next
// ⇒ ⇒ ⇒ ⇒.
func summaryOf(rng *rand.Rand, service serviceTemplate, start, step int64, points int) Metric {
	data := make([]SummaryPoint, 0, points)
	for index := 0; index < points; index++ {
		count := uint64(50 + rng.Intn(400))
		median := float64(10 + rng.Intn(40))
		p95 := median + float64(20+rng.Intn(120))
		p99 := p95 + float64(10+rng.Intn(200))
		sum := float64(count) * (median + p95 + p99) / 3
		countCopy := count
		sumCopy := sum
		quantiles := []QuantileValue{
			{Quantile: floatPointer(0.5), Value: &median},
			{Quantile: floatPointer(0.95), Value: &p95},
			{Quantile: floatPointer(0.99), Value: &p99},
		}
		data = append(data, SummaryPoint{
			Attributes: []KeyValue{
				Text("http.route", service.routes[rng.Intn(len(service.routes))].path),
			},
			TimeUnixNano:      strconv.FormatInt(start+int64(index)*step, 10),
			StartTimeUnixNano: strconv.FormatInt(start, 10),
			Count:             &countCopy,
			Sum:               &sumCopy,
			QuantileValues:    quantiles,
		})
	}
	return Metric{
		Name:        "http.server.request.duration",
		Description: "The time the server took to answer, as quantiles.",
		Unit:        "ms",
		Summary:     &Summary{DataPoints: data},
	}
}

// floatPointer: a number, by its address.
func floatPointer(number float64) *float64 { return &number }
