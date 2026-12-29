package otel

import (
	"fmt"
	"sort"
	"testing"
	"time"
)

// TestSmoke: **the numbers of the dataset**, printed — the shape a reader
// should see before the dataset is sent anywhere.
func TestSmoke(t *testing.T) {
	d, err := Generate(Config{Seed: 42, Services: 6, Requests: 4000, Minutes: 60, End: 1794000000000000000})
	if err != nil {
		t.Fatal(err)
	}
	fmt.Println("requests:", d.Manifest.Totals.Requests, "records:", d.Manifest.Totals.LogRecords, "points:", d.Manifest.Totals.MetricPoints)
	fmt.Println("traces:", d.Manifest.Traces)
	fmt.Println("traced:", d.Manifest.Totals.TracedRecords, "untraced:", d.Manifest.Totals.UntracedRecords)
	fmt.Println("graph:", d.Manifest.Graph)

	records := flatten(d)
	traces := byTrace(records)
	hops := map[int]int{}
	for _, chain := range traces {
		hops[len(chain)]++
	}
	keys := []int{}
	for k := range hops {
		keys = append(keys, k)
	}
	sort.Ints(keys)
	fmt.Print("hops per trace:")
	for _, k := range keys {
		fmt.Printf(" %d=%d", k, hops[k])
	}
	fmt.Println()
	traced := 0
	for _, r := range records {
		if r.record.TraceID != "" {
			traced++
		}
	}
	fmt.Printf("records with a trace id: %d of %d (%.1f%%)\n", traced, len(records), 100*float64(traced)/float64(len(records)))

	// the busiest and the quietest minute
	perMinute := map[int64]int{}
	start := int64(1794000000000000000) - 60*60*int64(time.Second)
	for _, r := range records {
		perMinute[(r.at-start)/int64(time.Minute)]++
	}
	busiest, quietest, busiestAt, quietestAt := 0, 1<<30, int64(0), int64(0)
	for m, c := range perMinute {
		if c > busiest {
			busiest, busiestAt = c, m
		}
		if c < quietest {
			quietest, quietestAt = c, m
		}
	}
	fmt.Printf("the busiest minute has %d records, the quietest %d\n", busiest, quietest)
	fmt.Println("busiest at", time.Unix(0, start+busiestAt*60*int64(time.Second)).UTC().Format("15:04"),
		"quietest at", time.Unix(0, start+quietestAt*60*int64(time.Second)).UTC().Format("15:04"))

	n := 0
	for _, b := range d.Logs {
		for _, g := range b.ResourceLogs {
			for _, s := range g.ScopeLogs {
				for _, r := range s.LogRecords {
					if n < 12 {
						body := ""
						if r.Body != nil && r.Body.StringValue != nil {
							body = *r.Body.StringValue
						}
						trace := r.TraceID
						if len(trace) > 8 {
							trace = trace[:8]
						}
						fmt.Printf("%s %s %s body=%q attrs=%d\n", r.TimeUnixNano, r.SeverityText, trace, body, len(r.Attributes))
					}
					n++
				}
			}
		}
	}

	// the churn: the pods and the instances of every service
	pods := map[string]map[string]bool{}
	instances := map[string]map[string]bool{}
	for _, r := range records {
		if _, ok := pods[r.service]; !ok {
			pods[r.service] = map[string]bool{}
			instances[r.service] = map[string]bool{}
		}
		pods[r.service][r.pod] = true
		instances[r.service][r.instance] = true
	}
	for _, service := range []string{"web-frontend", "edge-gateway", "checkout-api"} {
		fmt.Printf("%s: %d pods, %d instances\n", service, len(pods[service]), len(instances[service]))
	}

	// a whole day
	day, err := Generate(Config{Seed: 42, Services: 6, Requests: 8000, Minutes: 24 * 60, End: 1794000000000000000})
	if err != nil {
		t.Fatal(err)
	}
	perHour := map[int]int{}
	for _, r := range flatten(day) {
		if r.record.TraceID == "" {
			continue
		}
		perHour[time.Unix(0, r.at).UTC().Hour()]++
	}
	busiest, quietest, busiestHour, quietestHour := 0, 1<<30, 0, 0
	for h := 0; h < 24; h++ {
		if perHour[h] > busiest {
			busiest, busiestHour = perHour[h], h
		}
		if perHour[h] < quietest {
			quietest, quietestHour = perHour[h], h
		}
	}
	fmt.Printf("a day: the busiest hour is %02d:00 with %d records, the quietest %02d:00 with %d\n",
		busiestHour, busiest, quietestHour, quietest)
}
