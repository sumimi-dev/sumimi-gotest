// Command sumimi-gotest measures a Sumimi server.
//
// Six commands:
//
//	load   — send traffic at a rate and count what came back
//	probe — what the server says about itself
//	sweep  — the matrix: a rate curve, written as a report
//	axes   — the trade between the engines, on the same history
//	corpus — the real data, fetched and opened
//	otel   — the telemetry: a dataset, sent and read back
//
// The tool is written in Go and uses nothing but the standard library, so it
// is one static file that runs anywhere — on the machine being measured, or
// on another one, over the network.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sumimi-dev/sumimi-gotest/internal/axes"
	"github.com/sumimi-dev/sumimi-gotest/internal/client"
	"github.com/sumimi-dev/sumimi-gotest/internal/corpus"
	"github.com/sumimi-dev/sumimi-gotest/internal/load"
	"github.com/sumimi-dev/sumimi-gotest/internal/otel"
	"github.com/sumimi-dev/sumimi-gotest/internal/report"
	"github.com/sumimi-dev/sumimi-gotest/internal/sweep"
)

// The version. The release workflow sets it with `-ldflags`.
var version = "0.1.0"

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	command := os.Args[1]
	arguments := os.Args[2:]
	switch command {
	case "load":
		loadCommand(arguments)
	case "probe":
		probeCommand(arguments)
	case "sweep":
		sweepCommand(arguments)
	case "axes":
		axesCommand(arguments)
	case "corpus":
		corpusCommand(arguments)
	case "otel":
		otelCommand(arguments)
	case "version", "--version":
		fmt.Println(version)
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", command)
		usage()
		os.Exit(2)
	}
}

// usage: what the tool does.
func usage() {
	fmt.Fprint(os.Stderr, `sumimi-gotest — measure a Sumimi server.

  load   --host 127.0.0.1 --port 3000 --rate 20000 --seconds 20
  probe  --host 127.0.0.1 --port 3000
  sweep  --host 127.0.0.1 --port 3000 --rates 5000,10000,20000 --out report.md
  axes   --binary ./sumimi --backends duckdb,sqlite --days 1095 --out axes.md
  corpus --version v1 --out corpus
  otel   gen --out dataset --seed 1 --services 6 --requests 4000 --minutes 60
  otel   send --dir dataset --url http://127.0.0.1:3000 --token TOKEN
  otel   bench --dir dataset --url http://127.0.0.1:3000 --token TOKEN

The password comes from SUMIMI_ADMIN_PASSWORD when the flag is not given.
The corpus key comes from SUMIMI_CORPUS_KEY when the flag is not given.
`)
}

// serverFlags: the flags every command needs.
type serverFlags struct {
	host     *string
	port     *int
	user     *string
	password *string
}

// add: the flags every command needs.
func (s *serverFlags) add(flags *flag.FlagSet) {
	s.host = flags.String("host", "127.0.0.1", "the server's address")
	s.port = flags.Int("port", 3000, "the server's port")
	s.user = flags.String("user", "admin", "the user to log in with")
	s.password = flags.String("password", os.Getenv("SUMIMI_ADMIN_PASSWORD"), "the password")
}

// baseURL: where the server is.
func (s *serverFlags) baseURL() string {
	return fmt.Sprintf("http://%s:%d", *s.host, *s.port)
}

// loadCommand: send the traffic and count what came back.
func loadCommand(arguments []string) {
	flags := flag.NewFlagSet("load", flag.ExitOnError)
	var server serverFlags
	server.add(flags)
	rate := flags.Int("rate", 20000, "the rate to offer, in requests a second (0 = as fast as it can)")
	seconds := flags.Int("seconds", 20, "how long to run")
	connections := flags.Int("connections", 64, "how many connections to spread it over")
	payloadBytes := flags.Int("payload-bytes", 0, "the size of every payload, in bytes")
	pages := flags.Int("pages", 10, "how many pages the traffic visits")
	visitors := flags.Int("visitors", 0, "how many visitors the traffic has (0: one per connection)")
	token := flags.Bool("token", true, "whether the client sends the session token back")
	out := flags.String("out", "", "write the JSON result to this file")
	_ = flags.Parse(arguments)

	ctx := context.Background()
	api := client.New(server.baseURL())
	if err := api.Login(ctx, *server.user, *server.password); err != nil {
		fail("could not log in: %v", err)
	}
	website, err := api.CreateWebsite(ctx, "Load")
	if err != nil {
		fail("could not create the website: %v", err)
	}

	bodies := client.Payloads(website, client.Pages(*pages), *payloadBytes)
	before, _ := api.Heartbeat(ctx)

	started := time.Now()
	result := load.Run(ctx, sweep.HTTPClient(), load.Options{
		URL:         server.baseURL() + "/api/send",
		Payloads:    bodies,
		Rate:        *rate,
		Duration:    time.Duration(*seconds) * time.Second,
		Connections: *connections,
		Visitors:    *visitors,
		Token:       *token,
	})
	ended := time.Now()

	after, err := api.Heartbeat(ctx)
	if err != nil {
		fail("could not read the heartbeat: %v", err)
	}

	fmt.Printf("the rate:      %s/s offered, %s/s achieved\n", group(int64(*rate)), group(int64(result.Achieved+0.5)))
	fmt.Printf("the requests:  %s sent, %s taken, %s refused, %s other\n",
		group(result.Offered), group(result.Accepted), group(result.Refused), group(result.Other))
	fmt.Printf("the traffic:   %s visitors, %s visits\n", group(result.Visitors), group(result.Visits))
	fmt.Printf("the server:    admits %s/s, refused %s by its own counters\n",
		group(int64(after.AdmitRPS)), group(int64(after.RefusedRate+after.RefusedInflight+after.RefusedBody)))
	if after.PeakRSSBytes > 0 {
		fmt.Printf("the memory:    %s peak, %s now\n", size(after.PeakRSSBytes), size(after.RSSBytes))
	}
	if len(result.Errors) > 0 {
		fmt.Printf("the errors:    %s\n", strings.Join(result.Errors, "; "))
	}

	// **The check**: the server's own account of the traffic against the
	// tool's. The queue has to be empty first — the events are still on
	// their way to the disk when the traffic stops.
	agreement := client.Agreement{}
	if err := api.WaitForDrain(ctx, 5*time.Minute); err != nil {
		fail("the server did not write everything it was given: %v", err)
	}
	_, metrics, err := api.Stats(ctx, website,
		started.Add(-time.Minute).UnixMilli(), ended.Add(time.Minute).UnixMilli())
	if err != nil {
		fail("could not read the report: %v", err)
	}
	agreement = client.Agree(result.Accepted, result.Other, result.Visitors, result.Visits, metrics)
	if agreement.OK {
		fmt.Printf("the check:      the server and the tool agree — %s page views, %s visitors, %s visits\n",
			group(agreement.Pageviews), group(agreement.Visitors), group(agreement.Views))
	} else {
		fmt.Printf("the check:      THEY DO NOT AGREE — %s\n", agreement.Problem)
	}

	answer := map[string]any{
		"when":           time.Now().UTC().Format(time.RFC3339),
		"offeredRate":    *rate,
		"achievedRate":   result.Achieved,
		"seconds":        result.Seconds,
		"connections":    *connections,
		"payloadBytes":   len(bodies[0]),
		"website":        website,
		"token":          *token,
		"sent":           result.Offered,
		"accepted":       result.Accepted,
		"refused":        result.Refused,
		"other":          result.Other,
		"visitors":       result.Visitors,
		"visits":         result.Visits,
		"agreement":      agreement,
		"errors":         result.Errors,
		"serverVersion":  after.Version,
		"serverAdmitRps": after.AdmitRPS,
		"serverPeakRss":  after.PeakRSSBytes,
		"serverRss":      after.RSSBytes,
		"serverRefused":  after.RefusedRate + after.RefusedInflight + after.RefusedBody,
		"serverQueued":   after.Queued,
		"serverDropped":  after.Dropped,
		"beforeQueued":   before.Queued,
		"serverMachine":  after.Machine,
	}
	encoded, err := json.MarshalIndent(answer, "", "  ")
	if err != nil {
		fail("could not write the result: %v", err)
	}
	if *out == "" {
		fmt.Println(string(encoded))
		return
	}
	if err := os.WriteFile(*out, encoded, 0o644); err != nil {
		fail("could not write %s: %v", *out, err)
	}
	fmt.Printf("the result:     %s\n", *out)
}

// probeCommand: what the server says about itself.
func probeCommand(arguments []string) {
	flags := flag.NewFlagSet("probe", flag.ExitOnError)
	var server serverFlags
	server.add(flags)
	_ = flags.Parse(arguments)

	ctx := context.Background()
	api := client.New(server.baseURL())
	heartbeat, err := api.Heartbeat(ctx)
	if err != nil {
		fail("could not read the heartbeat: %v", err)
	}
	encoded, err := json.MarshalIndent(heartbeat, "", "  ")
	if err != nil {
		fail("could not write the answer: %v", err)
	}
	fmt.Println(string(encoded))
}

// sweepCommand: the matrix.
func sweepCommand(arguments []string) {
	flags := flag.NewFlagSet("sweep", flag.ExitOnError)
	var server serverFlags
	server.add(flags)
	binary := flags.String("binary", "", "the server binary to measure (a fresh one per point)")
	rates := flags.String("rates", "5000,10000,20000,40000", "the rates to offer, in requests a second")
	seconds := flags.Int("seconds", 20, "how long each rate runs")
	connections := flags.Int("connections", 64, "how many connections")
	payloadBytes := flags.Int("payload-bytes", 0, "the size of every payload, in bytes")
	memoryLimit := flags.String("memory-limit", "", "the engine's memory limit for the servers this starts")
	admitRPS := flags.Int("admit-rps", 0, "the rate the gate admits for the servers this starts")
	settle := flags.Int("settle", 5, "how long to let the machine settle between two points (seconds)")
	environments := flags.String("env", "", "an environment variable for the server, KEY=VALUE (repeatable, comma separated)")
	out := flags.String("out", "", "write the Markdown report to this file")
	jsonOut := flags.String("json", "", "write the JSON report to this file")
	_ = flags.Parse(arguments)

	parsed, err := parseRates(*rates)
	if err != nil {
		fail("%v", err)
	}

	document := report.New("sumimi-gotest", version)
	err = sweep.Run(context.Background(), sweep.Options{
		Environment:  splitEnvironment(*environments),
		Binary:       *binary,
		BaseURL:      server.baseURL(),
		User:         *server.user,
		Password:     *server.password,
		MemoryLimit:  *memoryLimit,
		AdmitRPS:     *admitRPS,
		Rates:        parsed,
		Seconds:      *seconds,
		Connections:  *connections,
		PayloadBytes: *payloadBytes,
		Settle:       time.Duration(*settle) * time.Second,
		Report:       &document,
	})
	if err != nil {
		fail("the sweep failed: %v", err)
	}

	markdown := document.Markdown()
	if *out == "" {
		fmt.Print(markdown)
	} else if err := os.WriteFile(*out, []byte(markdown), 0o644); err != nil {
		fail("could not write %s: %v", *out, err)
	} else {
		fmt.Printf("the report:     %s\n", *out)
	}
	if *jsonOut != "" {
		encoded, err := document.JSON()
		if err != nil {
			fail("could not write the report: %v", err)
		}
		if err := os.WriteFile(*jsonOut, encoded, 0o644); err != nil {
			fail("could not write %s: %v", *jsonOut, err)
		}
		fmt.Printf("the machine:    %s\n", *jsonOut)
	}
}

// axesCommand: the trade between the engines, on the same data.
//
// The history is **seeded** first — the binary that serves also seeds —
// because a report over a long range is the only thing that shows the
// difference between the engines: on a few seconds of data, both answer in
// single-digit milliseconds.
func axesCommand(arguments []string) {
	flags := flag.NewFlagSet("axes", flag.ExitOnError)
	var server serverFlags
	server.add(flags)
	binary := flags.String("binary", "", "the server binary to measure (it seeds the history too)")
	backends := flags.String("backends", "duckdb,sqlite", "the engines to measure")
	days := flags.Int("days", 1095, "how many days of history to seed")
	visitors := flags.Int("visitors", 1000, "roughly how many visitors a day the history has")
	seedValue := flags.Uint64("seed", 11935966404845305857, "the seed of the generator")
	ranges := flags.String("ranges", "0.17,0.5,1", "the ranges to measure, as fractions of the history")
	limits := flags.String("limits", "", "the engine limits to measure, e.g. 512MB,256MB,128MB,64MB (empty: not this time)")
	memoryLimit := flags.String("memory-limit", "", "the engine's memory limit for the servers this starts")
	environments := flags.String("env", "", "an environment variable for the server, KEY=VALUE (repeatable, comma separated)")
	out := flags.String("out", "", "write the Markdown report to this file")
	jsonOut := flags.String("json", "", "write the JSON report to this file")
	_ = flags.Parse(arguments)

	fractions, err := parseFractions(*ranges)
	if err != nil {
		fail("%v", err)
	}

	document := report.NewAxes("sumimi-gotest", version, *days, *visitors)
	err = axes.Run(context.Background(), axes.Options{
		Environment: splitEnvironment(*environments),
		Binary:      *binary,
		BaseURL:     server.baseURL(),
		User:        *server.user,
		Password:    *server.password,
		Backends:    splitList(*backends),
		Days:        *days,
		Visitors:    *visitors,
		Seed:        *seedValue,
		Fractions:   fractions,
		Limits:      splitList(*limits),
		MemoryLimit: *memoryLimit,
		Report:      &document,
	})
	if err != nil {
		fail("the measurement failed: %v", err)
	}

	markdown := document.Markdown()
	if *out == "" {
		fmt.Print(markdown)
	} else if err := os.WriteFile(*out, []byte(markdown), 0o644); err != nil {
		fail("could not write %s: %v", *out, err)
	} else {
		fmt.Printf("the report:     %s\n", *out)
	}
	if *jsonOut != "" {
		encoded, err := document.JSON()
		if err != nil {
			fail("could not write the report: %v", err)
		}
		if err := os.WriteFile(*jsonOut, encoded, 0o644); err != nil {
			fail("could not write %s: %v", *jsonOut, err)
		}
		fmt.Printf("the machine:    %s\n", *jsonOut)
	}
}

// corpusCommand: fetch the real data the measurements run on.
//
// **The key comes from the environment** — it is a secret, and a secret on
// the command line is a secret in the shell history. The flag is there for
// the times the environment is not the way.
func corpusCommand(arguments []string) {
	flags := flag.NewFlagSet("corpus", flag.ExitOnError)
	version := flags.String("version", "v1", "the version of the corpus")
	out := flags.String("out", "corpus", "the directory the corpus goes into")
	repo := flags.String("repo", corpus.DefaultRepo, "the repo the release is on")
	base := flags.String("base", "", "where the assets are, when they are not on the release (a mirror, a local server)")
	keyEnv := flags.String("key-env", corpus.DefaultKeyEnv, "the environment variable the master key comes in")
	key := flags.String("key", "", "the master key (base64) — the environment is the better way")
	_ = flags.Parse(arguments)

	result, err := corpus.Fetch(context.Background(), corpus.Options{
		Version: *version,
		Out:     *out,
		Repo:    *repo,
		Base:    *base,
		KeyEnv:  *keyEnv,
		Key:     *key,
	})
	if err != nil {
		fail("the corpus failed: %v", err)
	}

	fmt.Printf("the corpus:     %s\n", result.Directory)
	fmt.Printf("the sites:      %d\n", result.Manifest.Totals.Sites)
	fmt.Printf("the rows:       %s\n", group(result.Manifest.Totals.Rows))
	fmt.Printf("the span:       %s → %s\n", result.Manifest.Totals.From, result.Manifest.Totals.To)
	fmt.Printf("the bytes:      %s\n", size(uint64(result.Manifest.Totals.Bytes)))
	fmt.Println("the check:      every file matches the manifest — the bytes and the hash")
}

// otelCommand: the telemetry — a dataset, sent and read back.
//
// **Three steps** ⇒ ⇒ — make the dataset, send it, measure the reading of
// it ⇒ ⇒ ⇒ — and each one can be run on its own, because the dataset is on
// the disk and the tool does not have to be running for it to be there
// ⇒ ⇒ ⇒ ⇒.
func otelCommand(arguments []string) {
	if len(arguments) == 0 {
		fmt.Fprintln(os.Stderr, "sumimi-gotest otel: gen, send or bench")
		os.Exit(2)
	}
	switch arguments[0] {
	case "gen":
		otelGenCommand(arguments[1:])
	case "send":
		otelSendCommand(arguments[1:])
	case "bench":
		otelBenchCommand(arguments[1:])
	default:
		fmt.Fprintf(os.Stderr, "unknown otel command: %s\n", arguments[0])
		os.Exit(2)
	}
}

// otelGenCommand: make the dataset.
func otelGenCommand(arguments []string) {
	flags := flag.NewFlagSet("otel gen", flag.ExitOnError)
	out := flags.String("out", "otel-dataset", "the directory the dataset goes into")
	seed := flags.Uint64("seed", otel.DefaultConfig().Seed, "the seed of the generator")
	services := flags.Int("services", otel.DefaultConfig().Services, "how many services the dataset has")
	requests := flags.Int("requests", otel.DefaultConfig().Requests, "how many customer requests the dataset has")
	minutes := flags.Int("minutes", otel.DefaultConfig().Minutes, "how many minutes the dataset spans")
	end := flags.Int64("end", 0, "the end of the range, in nanoseconds since the epoch (0: now)")
	batch := flags.Int("batch", otel.DefaultConfig().Batch, "how many records go into one file")
	maxBytes := flags.Int("max-bytes", otel.DefaultConfig().MaxBytes, "how many bytes one file may take")
	format := flags.String("format", otel.FormatJSON, "the encoding: json, protobuf or both")
	_ = flags.Parse(arguments)

	dataset, err := otel.Generate(otel.Config{
		Seed:     *seed,
		Services: *services,
		Requests: *requests,
		Minutes:  *minutes,
		End:      *end,
		Batch:    *batch,
		MaxBytes: *maxBytes,
		Format:   *format,
	})
	if err != nil {
		fail("the dataset could not be made: %v", err)
	}
	if err := dataset.Write(*out); err != nil {
		fail("the dataset could not be written: %v", err)
	}

	fmt.Printf("the dataset:    %s\n", *out)
	fmt.Printf("the services:   %d\n", dataset.Manifest.Params.Services)
	fmt.Printf("the requests:   %s\n", group(int64(dataset.Manifest.Totals.Requests)))
	fmt.Printf("the records:    %s log records, %s metric points\n",
		group(int64(dataset.Manifest.Totals.LogRecords)), group(int64(dataset.Manifest.Totals.MetricPoints)))
	fmt.Printf("the spans:      %s, %s of them without a log\n",
		group(int64(dataset.Manifest.Totals.Spans)), group(int64(dataset.Manifest.Totals.SpansWithoutLog)))
	// ⇒ ⇒ **The facts of a real collector are said out loud too** ⇒ ⇒ — the
	// spans that broke and carry the exception, and the traces the sampler
	// dropped ⇒ ⇒ ⇒ — so a reader of the run knows what the dataset holds
	// without opening the manifest ⇒ ⇒ ⇒ ⇒.
	fmt.Printf("the failures:   %s spans carry the exception, %s traces were not sampled\n",
		group(int64(dataset.Manifest.Totals.SpansWithEvent)), group(int64(dataset.Manifest.Totals.UnsampledTraces)))
	fmt.Printf("the traces:     %s, the median one is %d hops and %d spans\n",
		group(int64(dataset.Manifest.Traces.Count)), int(dataset.Manifest.Traces.MedianHops),
		int(dataset.Manifest.Traces.MedianSpans))
	fmt.Printf("the files:      %d\n", dataset.Manifest.Totals.Files)
	fmt.Printf("the range:      %s → %s\n",
		time.Unix(0, dataset.Manifest.Params.EndUnixNano-int64(dataset.Manifest.Params.Minutes)*60*int64(time.Second)).UTC().Format(time.RFC3339),
		time.Unix(0, dataset.Manifest.Params.EndUnixNano).UTC().Format(time.RFC3339))
	fmt.Printf("the burst:      %s, %s → %s\n", dataset.Manifest.Burst.Service,
		time.Unix(0, dataset.Manifest.Burst.StartUnixNano).UTC().Format(time.RFC3339),
		time.Unix(0, dataset.Manifest.Burst.EndUnixNano).UTC().Format(time.RFC3339))
	// ⇒ ⇒ **The bytes of both encodings are said out loud** ⇒ ⇒ — the
	// comparison is the point of the protobuf files ⇒ ⇒ ⇒ — and the manifest
	// carries the same numbers for a test to read ⇒ ⇒ ⇒ ⇒.
	fmt.Printf("the json:       %s bytes\n", group(dataset.Manifest.Bytes.JSON.Total))
	fmt.Printf("the protobuf:   %s bytes\n", group(dataset.Manifest.Bytes.Protobuf.Total))
	if dataset.Manifest.Bytes.JSON.Total > 0 {
		fmt.Printf("the ratio:      %.3f\n",
			float64(dataset.Manifest.Bytes.Protobuf.Total)/float64(dataset.Manifest.Bytes.JSON.Total))
	}
}

// otelSendCommand: send the dataset to a server.
func otelSendCommand(arguments []string) {
	flags := flag.NewFlagSet("otel send", flag.ExitOnError)
	dir := flags.String("dir", "otel-dataset", "the directory the dataset is in")
	url := flags.String("url", "http://127.0.0.1:3000", "the server's base URL")
	token := flags.String("token", os.Getenv("SUMIMI_API_TOKEN"), "the bearer token (the environment is the better way)")
	concurrency := flags.Int("concurrency", 4, "how many files are in flight at once")
	signal := flags.String("signal", "logs,metrics", "what to send: logs, metrics, spans, or all")
	encoding := flags.String("encoding", otel.EncodingJSON, "the encoding: json, protobuf or grpc")
	user := flags.String("user", "admin", "the user to log in with, when there is no token")
	password := flags.String("password", os.Getenv("SUMIMI_ADMIN_PASSWORD"), "the password, when there is no token")
	_ = flags.Parse(arguments)

	bearer, err := otelBearer(context.Background(), *url, *token, *user, *password)
	if err != nil {
		fail("could not get a token: %v", err)
	}

	result, err := otel.Send(context.Background(), *dir, otel.SendOptions{
		BaseURL:     *url,
		Token:       bearer,
		Concurrency: *concurrency,
		Signals:     otelSignals(*signal),
		Encoding:    *encoding,
	})
	if err != nil {
		fail("the dataset could not be sent: %v", err)
	}
	printSendResult(result)
}

// otelBenchCommand: send the dataset, then measure the reading of it.
func otelBenchCommand(arguments []string) {
	flags := flag.NewFlagSet("otel bench", flag.ExitOnError)
	dir := flags.String("dir", "otel-dataset", "the directory the dataset is in")
	url := flags.String("url", "http://127.0.0.1:3000", "the server's base URL")
	token := flags.String("token", os.Getenv("SUMIMI_API_TOKEN"), "the bearer token (the environment is the better way)")
	concurrency := flags.Int("concurrency", 4, "how many files are in flight at once")
	signal := flags.String("signal", "logs,metrics", "what to send: logs, metrics, spans, or all")
	encoding := flags.String("encoding", otel.EncodingJSON, "the encoding: json, protobuf or grpc")
	limit := flags.Int("limit", 1000, "how many rows a read asks for")
	user := flags.String("user", "admin", "the user to log in with, when there is no token")
	password := flags.String("password", os.Getenv("SUMIMI_ADMIN_PASSWORD"), "the password, when there is no token")
	_ = flags.Parse(arguments)

	bearer, err := otelBearer(context.Background(), *url, *token, *user, *password)
	if err != nil {
		fail("could not get a token: %v", err)
	}

	signals := otelSignals(*signal)
	result, err := otel.Send(context.Background(), *dir, otel.SendOptions{
		BaseURL:     *url,
		Token:       bearer,
		Concurrency: *concurrency,
		Signals:     signals,
		Encoding:    *encoding,
	})
	if err != nil {
		fail("the dataset could not be sent: %v", err)
	}
	printSendResult(result)

	// **The reads are the measurement** ⇒ ⇒ — the sending is the setup ⇒ ⇒
	// ⇒ — so the numbers that matter are the three answers and how long
	// they took ⇒ ⇒ ⇒ ⇒.
	httpClient := &http.Client{Timeout: 5 * time.Minute}
	reads := []struct {
		path string
		name string
	}{
		{otel.ReadLogsPath + "?limit=" + strconv.Itoa(*limit), "the logs"},
		{otel.ReadMetricsPath + "?limit=" + strconv.Itoa(*limit), "the metrics"},
		{otel.ReadResourcesPath, "the resources"},
	}
	for _, read := range reads {
		answer, err := otel.Read(context.Background(), httpClient, *url, bearer, read.path)
		if err != nil {
			fail("could not read %s: %v", read.name, err)
		}
		fmt.Printf("%-14s %s rows, %d bytes in %s\n", read.name+":", group(int64(answer.Rows)), answer.Bytes, answer.Wall.Round(time.Millisecond))
	}

	// ⇒ ⇒ **The traces are read only when they were sent** ⇒ ⇒ — the read is
	// newer than the server's own history, and a run that did not send the
	// spans has nothing to read back ⇒ ⇒ ⇒ ⇒.
	if !hasSignal(signals, otel.SignalSpans) {
		return
	}
	answer, err := otel.Read(context.Background(), httpClient, *url, bearer, otel.ReadTracesPath+"?limit="+strconv.Itoa(*limit))
	if err != nil {
		fmt.Printf("%-14s not there yet — %v\n", "the traces:", err)
		return
	}
	fmt.Printf("%-14s %s rows, %d bytes in %s\n", "the traces:", group(int64(answer.Rows)), answer.Bytes, answer.Wall.Round(time.Millisecond))
}

// otelSignals: **the signals a run asks for** — `all` means every one of
// them.
func otelSignals(text string) []string {
	if strings.TrimSpace(text) == "all" {
		return []string{otel.SignalLogs, otel.SignalMetrics, otel.SignalSpans}
	}
	return splitList(text)
}

// hasSignal: **whether a signal is in the list**.
func hasSignal(signals []string, name string) bool {
	for _, signal := range signals {
		if signal == name {
			return true
		}
	}
	return false
}

// printSendResult: what the sending did.
func printSendResult(result *otel.SendResult) {
	fmt.Printf("the files:      %d sent\n", result.Files)
	fmt.Printf("the records:    %s log records, %s metric points, %s spans\n",
		group(int64(result.Records)), group(int64(result.Points)), group(int64(result.Spans)))
	fmt.Printf("the wall time:  %s\n", result.Wall.Round(time.Millisecond))
	fmt.Printf("the rate:       %.0f records/s, %.0f points/s, %.0f spans/s\n",
		result.RecordsPerSecond, result.PointsPerSecond, result.SpansPerSecond)
	if len(result.Errors) > 0 {
		fmt.Printf("the errors:     %s\n", strings.Join(result.Errors, "; "))
	}
}

// otelBearer: the token the telemetry endpoints take.
//
// **A token is given, it is used** ⇒ ⇒ — a session token or an API key,
// the server takes both ⇒ ⇒ ⇒ — and without one the tool logs in, because
// the receiver is behind the same authentication as the rest of the API
// ⇒ ⇒ ⇒ ⇒.
func otelBearer(ctx context.Context, url, token, user, password string) (string, error) {
	if token != "" {
		return token, nil
	}
	api := client.New(url)
	if err := api.Login(ctx, user, password); err != nil {
		return "", err
	}
	return api.Token(), nil
}

// parseFractions: the ranges, as fractions of the history.
func parseFractions(text string) ([]float64, error) {
	var fractions []float64
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		fraction, err := strconv.ParseFloat(part, 64)
		if err != nil {
			return nil, fmt.Errorf("the range %q is not a number", part)
		}
		if fraction <= 0 || fraction > 1 {
			return nil, fmt.Errorf("the range %f is not a fraction of the history", fraction)
		}
		fractions = append(fractions, fraction)
	}
	if len(fractions) == 0 {
		return nil, fmt.Errorf("no ranges to measure")
	}
	return fractions, nil
}

// splitList: a comma separated list.
func splitList(text string) []string {
	var list []string
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		list = append(list, part)
	}
	return list
}

// parseRates: the rates of the curve.
func parseRates(text string) ([]int, error) {
	var rates []int
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		rate, err := strconv.Atoi(part)
		if err != nil {
			return nil, fmt.Errorf("the rate %q is not a number", part)
		}
		if rate < 0 {
			return nil, fmt.Errorf("the rate %d is not a rate", rate)
		}
		rates = append(rates, rate)
	}
	if len(rates) == 0 {
		return nil, fmt.Errorf("no rates to sweep")
	}
	return rates, nil
}

// fail: say what went wrong and stop.
func fail(format string, arguments ...any) {
	fmt.Fprintf(os.Stderr, "sumimi-gotest: "+format+"\n", arguments...)
	os.Exit(1)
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

// size: a number of bytes, in the biggest unit that fits.
func size(bytes uint64) string {
	const unit = 1024 * 1024
	if bytes < unit {
		return fmt.Sprintf("%d KB", bytes/1024)
	}
	megabytes := bytes / unit
	if megabytes < 1024 {
		return fmt.Sprintf("%d MB", megabytes)
	}
	return fmt.Sprintf("%.1f GB", float64(bytes)/(1024*1024*1024))
}

// splitEnvironment: the `--env` flag's pairs.
func splitEnvironment(text string) [][2]string {
	var pairs [][2]string
	for _, part := range strings.Split(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, value, found := strings.Cut(part, "=")
		if !found {
			continue
		}
		pairs = append(pairs, [2]string{key, value})
	}
	return pairs
}
