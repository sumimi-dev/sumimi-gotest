// Package sweep runs the matrix: a rate curve.
//
// The point of the matrix is **comparability**: the same tool, the same
// numbers, the same machine — so a change can be checked against a baseline.
//
// When a binary is given, every point of the curve gets a **fresh** server:
// the peak resident set is a high-water mark, so it only goes up, and a
// server that has already served a hundred thousand requests cannot answer
// "what did this rate cost". When there is no binary, the running server is
// measured as it is — and the report says that the peak is cumulative.
package sweep

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/sumimi-dev/sumimi-gotest/internal/client"
	"github.com/sumimi-dev/sumimi-gotest/internal/draw"
	"github.com/sumimi-dev/sumimi-gotest/internal/load"
	"github.com/sumimi-dev/sumimi-gotest/internal/machine"
	"github.com/sumimi-dev/sumimi-gotest/internal/report"
	"github.com/sumimi-dev/sumimi-gotest/internal/server"
)

// measurementTimeout: how long a request may take.
//
// **The sweep asks for reports over a long range**, and on a small box a
// report over three years takes minutes. A timeout that cuts it off turns a
// slow answer into **no answer**, and the measurement would record a failure
// instead of a number.
const measurementTimeout = 15 * time.Minute

// Options for the curve.
type Options struct {
	// The binary of the server to measure. Empty means "an already-running
	// server".
	Binary string
	// The server to measure when there is no binary.
	BaseURL string
	// The user to log in with.
	User string
	// The password.
	Password string
	// The engine's memory limit for the servers this starts.
	MemoryLimit string
	// The rate the gate admits for the servers this starts. Zero means "the
	// recommended one".
	AdmitRPS int
	// The rates to offer, in requests a second.
	Rates []int
	// How long each rate runs.
	Seconds int
	// How many connections.
	Connections int
	// The size of every payload, in bytes.
	PayloadBytes int
	// How many pages the traffic visits.
	Pages int
	// How many visitors the traffic has. Zero means "one per connection".
	Visitors int
	// How long to let the machine settle between two points.
	//
	// **This matters.** The server before this one has just written tens of
	// thousands of events to the disk, and the kernel is still writing them
	// back. The next server then competes with that writeback, its writer
	// falls behind, its queue grows — and the peak it reports is the
	// measurement of the *previous* point, not of this one. On a small box
	// with a slow disk it is the difference between 139 MB and 419 MB.
	Settle time.Duration
	// The environment for the servers this starts.
	Environment [][2]string
	// The report to fill in.
	Report *report.Report
}

// Run the curve.
func Run(ctx context.Context, options Options) error {
	if options.Binary == "" {
		options.Report.Notes = "The server was **not** restarted between the points, so the " +
			"peak is a high-water mark over the whole run — not the cost of one point."
	}
	for _, rate := range options.Rates {
		point, err := measure(ctx, options, rate)
		if err != nil {
			return err
		}
		options.Report.Points = append(options.Report.Points, point)
		options.Report.Charts = charts(options.Report.Points)
		// Let the machine settle before the next point: the last server has
		// just written tens of thousands of events, and the kernel is still
		// writing them back.
		if options.Settle > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(options.Settle):
			}
		}
	}
	return nil
}

// One measurement: the load, and the server's own numbers afterwards.
func measure(ctx context.Context, options Options, rate int) (report.Point, error) {
	baseURL := options.BaseURL
	var started *server.Server

	if options.Binary != "" {
		var err error
		started, err = server.Start(ctx, server.Options{
			Binary:      options.Binary,
			Password:    options.Password,
			MemoryLimit: options.MemoryLimit,
			AdmitRPS:    options.AdmitRPS,
			Environment: options.Environment,
		})
		if err != nil {
			return report.Point{}, err
		}
		defer started.Stop()
		baseURL = started.BaseURL
	}

	api := client.NewWithTimeout(baseURL, measurementTimeout)
	if err := api.Login(ctx, options.User, options.Password); err != nil {
		return report.Point{}, err
	}
	website, err := api.CreateWebsite(ctx, "Sweep")
	if err != nil {
		return report.Point{}, err
	}

	bodies := client.Payloads(website, client.Pages(options.Pages), options.PayloadBytes)
	from := time.Now()
	result := load.Run(ctx, HTTPClient(), load.Options{
		URL:         baseURL + "/api/send",
		Payloads:    bodies,
		Rate:        rate,
		Duration:    time.Duration(options.Seconds) * time.Second,
		Connections: options.Connections,
		Visitors:    options.Visitors,
		// **The production path**: the client keeps the token the server
		// hands it and sends it back, so the rows of a visit share one
		// start — the way they do on a real site.
		Token: true,
	})
	to := time.Now()

	after, err := api.Heartbeat(ctx)
	if err != nil {
		return report.Point{}, err
	}

	point := report.Point{
		Rate:         int64(rate),
		Offered:      result.Offered,
		Accepted:     result.Accepted,
		Refused:      result.Refused,
		Other:        result.Other,
		Seconds:      result.Seconds,
		Achieved:     result.Achieved,
		PayloadBytes: len(bodies[0]),
		Visitors:     result.Visitors,
		Visits:       result.Visits,
	}

	// **The check**: the server's own account of the traffic against the
	// tool's. The queue has to be empty first — the events are still on
	// their way to the disk when the traffic stops.
	if err := api.WaitForDrain(ctx, 5*time.Minute); err != nil {
		return report.Point{}, err
	}
	_, metrics, err := api.Stats(ctx, website,
		from.Add(-time.Minute).UnixMilli(), to.Add(time.Minute).UnixMilli())
	if err != nil {
		return report.Point{}, err
	}
	agreement := client.Agree(result.Accepted, result.Other, result.Visitors, result.Visits, metrics)
	point.Agreement = &agreement

	// The peak: **the server's own account** first.
	//
	// On Linux the server reads `/proc/self/status` (`VmHWM`) — the exact
	// high-water mark. The kernel's `ru_maxrss` is **not** the same thing
	// there: Linux does not reset it on `exec`, so a child's `ru_maxrss`
	// still carries the parent's resident set from the moment of the fork.
	// The load generator is a big process by then, and its memory would be
	// reported as the server's peak — the second point of a sweep would
	// report more than the third, for the same rate.
	//
	// So: the server's own number wins, and the kernel's is only a fallback
	// for the platforms that have no `/proc` (macOS resets `ru_maxrss` on
	// `exec`, so there it is the server's own).
	point.PeakRSSBytes = after.PeakRSSBytes
	point.RSSBytes = after.RSSBytes
	point.AdmitRPS = after.AdmitRPS
	point.RefusedByTheServer = after.RefusedRate + after.RefusedInflight + after.RefusedBody
	// The server's own account of the write path: where the memory went.
	point.Queued = after.Queued
	point.Dropped = after.Dropped
	point.EngineBytes = after.Memory
	point.FlushP99MS = after.FlushP99
	point.FlushMaxMS = after.FlushMax

	if started != nil {
		started.Stop()
		if point.PeakRSSBytes == 0 {
			if peak := started.PeakBytes(); peak > 0 {
				point.PeakRSSBytes = peak
				options.Report.Notes = "The peak is the kernel's `ru_maxrss` — the server cannot " +
					"report its own high-water mark on this platform."
			}
		}
	}

	// The server's own account of itself: the machine that was measured.
	if after.Machine != nil && options.Report.Server == nil {
		options.Report.Server = &machine.Facts{
			CPU:      after.Machine.CPU,
			Cores:    int(after.Machine.Cores),
			RAMBytes: int64(after.Machine.RAMBytes),
			OS:       after.Machine.OS,
			Arch:     after.Machine.Arch,
		}
	}
	if options.Report.ServerVersion == "" {
		options.Report.ServerVersion = after.Version
	}
	return point, nil
}

// charts: the same numbers, drawn.
//
// Two pictures: the peak against the rate (the curve the deployment table is
// made of) and the rate achieved against the rate offered (where the machine
// stops keeping up).
func charts(points []report.Point) []report.Chart {
	if len(points) == 0 {
		return nil
	}
	labels := make([]string, 0, len(points))
	peaks := make([]float64, 0, len(points))
	achieved := make([]float64, 0, len(points))
	for _, point := range points {
		labels = append(labels, group(point.Rate)+"/s")
		peaks = append(peaks, math.Round(float64(point.PeakRSSBytes)/(1024*1024)*10)/10)
		achieved = append(achieved, math.Round(point.Achieved))
	}

	picture, explorer := draw.Line("The peak against the rate", "MB", labels, []draw.Series{
		{Name: "the peak", Values: peaks},
	})
	first := report.Chart{
		Title:    "The peak against the rate",
		Picture:  picture,
		Explorer: explorer,
	}

	picture, explorer = draw.Line("The rate achieved", "requests/s", labels, []draw.Series{
		{Name: "achieved", Values: achieved},
	})
	second := report.Chart{
		Title:    "The rate achieved",
		Picture:  picture,
		Explorer: explorer,
	}
	return []report.Chart{first, second}
}

// group: a number with spaces between the thousands.
func group(number int64) string {
	text := fmt.Sprintf("%d", number)
	var parts []string
	for len(text) > 3 {
		parts = append([]string{text[len(text)-3:]}, parts...)
		text = text[:len(text)-3]
	}
	parts = append([]string{text}, parts...)
	return strings.Join(parts, " ")
}

// HTTPClient: a client tuned for many connections.
func HTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			MaxIdleConns:        1024,
			MaxIdleConnsPerHost: 1024,
			IdleConnTimeout:     90 * time.Second,
			// The payloads are small and the answers are thrown away.
			DisableCompression: true,
			WriteBufferSize:    16 << 10,
			ReadBufferSize:     16 << 10,
		},
	}
}
