package otel

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// DefaultMaxBytes: how big a file may be when nothing is said.
//
// **1.5 MB** ⇒ ⇒ — under the server's own default of 2 MB ⇒ ⇒ (measured:
// the server refused a 4.5 MB batch with 413) ⇒ ⇒ ⇒ — so a file the
// generator writes is a file the server takes ⇒ ⇒ ⇒ ⇒.
const DefaultMaxBytes = 1_500_000

// Config: what to make.
type Config struct {
	// The seed of the generator. The same seed gives the same bytes.
	Seed uint64
	// How many services the dataset has.
	Services int
	// How many log records the dataset has in all.
	Logs int
	// How many minutes the dataset spans.
	Minutes int
	// The end of the range, in nanoseconds since the epoch.
	// Zero means now — and then the dataset is not reproducible, so a test
	// passes it explicitly.
	End int64
	// How many records go into one file.
	Batch int
	// How many bytes one file may take.
	//
	// **The server's own limit is the reason** ⇒ ⇒ — a receiver refuses a
	// body that is too large ⇒ ⇒ and the instance's limit is 2 MB by
	// default ⇒ ⇒ ⇒ — so a file that is bigger is a file the server will
	// not take ⇒ ⇒ ⇒ ⇒.
	MaxBytes int
}

// DefaultConfig: the dataset a run makes when nothing is said.
//
// **Five services and an hour of them** ⇒ ⇒ — enough to fill a page and to
// have something to filter by, small enough to write in a second ⇒ ⇒ ⇒.
func DefaultConfig() Config {
	return Config{
		Seed:     20260101,
		Services: 5,
		Logs:     20000,
		Minutes:  60,
		End:      0,
		Batch:    5000,
		MaxBytes: DefaultMaxBytes,
	}
}

// withDefaults: the knobs that were not given.
//
// **The end is the only one that changes the bytes on its own** ⇒ ⇒ — it is
// the clock ⇒ ⇒ ⇒ — so it is the one a test has to say out loud ⇒ ⇒ ⇒ ⇒.
func (c Config) withDefaults() Config {
	defaults := DefaultConfig()
	if c.Services <= 0 {
		c.Services = defaults.Services
	}
	if c.Logs <= 0 {
		c.Logs = defaults.Logs
	}
	if c.Minutes <= 0 {
		c.Minutes = defaults.Minutes
	}
	if c.Batch <= 0 {
		c.Batch = defaults.Batch
	}
	if c.MaxBytes <= 0 {
		c.MaxBytes = defaults.MaxBytes
	}
	if c.End == 0 {
		c.End = time.Now().UnixNano()
	}
	return c
}

// Dataset: the files of a dataset, and what they say about themselves.
type Dataset struct {
	// The log batches, in order.
	Logs []ExportLogsRequest
	// The metric batches, in order.
	Metrics []ExportMetricsRequest
	// The manifest.
	Manifest Manifest
}

// Generate: the dataset.
//
// **The generator is seeded and local** ⇒ ⇒ — `rand.New` with our own
// source, never the package's own functions, which are seeded by the clock
// ⇒ ⇒ ⇒ — so the same seed gives byte-identical files ⇒ ⇒ ⇒ ⇒.
func Generate(config Config) (*Dataset, error) {
	config = config.withDefaults()
	if config.Services > len(catalog) {
		return nil, fmt.Errorf("the catalog has %d services, %d were asked for", len(catalog), config.Services)
	}

	// **The generator is the only source of randomness** ⇒ ⇒ — every draw
	// comes from here, in a fixed order ⇒ ⇒ ⇒ — so the bytes are the same
	// on every machine ⇒ ⇒ ⇒ ⇒.
	rng := rand.New(rand.NewSource(int64(config.Seed)))

	span := int64(config.Minutes) * 60 * int64(time.Second)
	start := config.End - span

	services := catalog[:config.Services]
	burst := burstWindow(config, services)

	records := make([][]LogRecord, len(services))
	for index, service := range services {
		records[index] = makeRecords(rng, service, config, start, span, burst, index, len(services))
	}

	metrics := make([][]Metric, len(services))
	for index, service := range services {
		metrics[index] = makeMetrics(rng, service, start, span, burst)
	}

	dataset := &Dataset{
		Logs:    batchLogs(services, records, config.Batch, config.MaxBytes),
		Metrics: batchMetrics(services, metrics, config.Batch, config.MaxBytes),
	}
	dataset.Manifest = manifestOf(dataset, config, burst)
	return dataset, nil
}

// burstWindow: where the error burst is, and which service it happens in.
//
// **The burst is the middle eighth of the range** ⇒ ⇒ — the window before
// it and the window after it are the same width, so the burst can be
// compared with them on equal terms ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The burst is the second service of the dataset** ⇒ ⇒ — not always
// the same one, because the number of services is a knob ⇒ ⇒ ⇒ — and the
// second is the one with the most traffic after the first ⇒ ⇒ ⇒ ⇒.
func burstWindow(config Config, services []serviceTemplate) Burst {
	span := int64(config.Minutes) * 60 * int64(time.Second)
	service := services[min(1, len(services)-1)]
	return Burst{
		Service:       service.name,
		StartUnixNano: config.End - span/4,
		EndUnixNano:   config.End - span/8,
	}
}

// Write: the files of the dataset, and the manifest.
//
// **The names are the kind and a counter** ⇒ ⇒ — `logs-000.json`,
// `metrics-001.json` ⇒ ⇒ ⇒ — so the sender knows what to do with a file
// without opening it ⇒ ⇒ ⇒ ⇒.
func (d *Dataset) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for index, batch := range d.Logs {
		name := fmt.Sprintf("logs-%03d.json", index)
		if err := writeJSON(filepath.Join(dir, name), batch); err != nil {
			return err
		}
	}
	for index, batch := range d.Metrics {
		name := fmt.Sprintf("metrics-%03d.json", index)
		if err := writeJSON(filepath.Join(dir, name), batch); err != nil {
			return err
		}
	}
	encoded, err := json.MarshalIndent(d.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), append(encoded, '\n'), 0o644)
}

// writeJSON: one file, compacted.
//
// **Compact, not pretty** ⇒ ⇒ — these are payloads to be posted, not files
// to be read ⇒ ⇒ ⇒ — and a smaller file is a faster one ⇒ ⇒ ⇒ ⇒.
func writeJSON(path string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return os.WriteFile(path, encoded, 0o644)
}

// manifestOf: what the dataset says about itself.
func manifestOf(dataset *Dataset, config Config, burst Burst) Manifest {
	manifest := Manifest{
		Version: 1,
		Params: Params{
			Seed:        config.Seed,
			Services:    config.Services,
			Logs:        config.Logs,
			Minutes:     config.Minutes,
			EndUnixNano: config.End,
			Batch:       config.Batch,
			MaxBytes:    config.MaxBytes,
		},
		Burst: burst,
	}
	for index, batch := range dataset.Logs {
		count := 0
		for _, group := range batch.ResourceLogs {
			for _, scope := range group.ScopeLogs {
				count += len(scope.LogRecords)
			}
		}
		manifest.Files = append(manifest.Files, File{
			Name:    fmt.Sprintf("logs-%03d.json", index),
			Kind:    "logs",
			Records: count,
		})
		manifest.Totals.LogRecords += count
	}
	for index, batch := range dataset.Metrics {
		count := 0
		for _, group := range batch.ResourceMetrics {
			for _, scope := range group.ScopeMetrics {
				for _, metric := range scope.Metrics {
					count += metricPointCount(metric)
				}
			}
		}
		manifest.Files = append(manifest.Files, File{
			Name:   fmt.Sprintf("metrics-%03d.json", index),
			Kind:   "metrics",
			Points: count,
		})
		manifest.Totals.MetricPoints += count
	}
	manifest.Totals.Files = len(manifest.Files)
	return manifest
}

// metricPointCount: how many points a metric carries.
func metricPointCount(metric Metric) int {
	count := 0
	if metric.Gauge != nil {
		count += len(metric.Gauge.DataPoints)
	}
	if metric.Sum != nil {
		count += len(metric.Sum.DataPoints)
	}
	if metric.Histogram != nil {
		count += len(metric.Histogram.DataPoints)
	}
	if metric.Exponential != nil {
		count += len(metric.Exponential.DataPoints)
	}
	if metric.Summary != nil {
		count += len(metric.Summary.DataPoints)
	}
	return count
}

// LoadManifest: the manifest of a dataset on the disk.
func LoadManifest(dir string) (*Manifest, error) {
	encoded, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil, err
	}
	var manifest Manifest
	if err := json.Unmarshal(encoded, &manifest); err != nil {
		return nil, fmt.Errorf("the manifest is not JSON: %w", err)
	}
	return &manifest, nil
}

// batchLogs: the records of every service, cut into files.
//
// **A service's records may be split** ⇒ ⇒ — a file that is too big is a
// file the server refuses ⇒ ⇒ (measured: one service's 5 266 records are
// 4.5 MB, and the server's limit is 2 MB) ⇒ ⇒ ⇒ — and a split is what a
// collector does too: the same resource, in another batch ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The two limits are the count and the bytes** ⇒ ⇒ — the count is
// what a person says ⇒ ⇒ and the bytes are what the server says ⇒ ⇒ ⇒ ⇒.
func batchLogs(services []serviceTemplate, records [][]LogRecord, batch, maxBytes int) []ExportLogsRequest {
	var out []ExportLogsRequest
	current := ExportLogsRequest{}
	size := sizeOfEmptyLogs
	for index, service := range services {
		for _, chunk := range chunksOfRecords(records[index], batch, maxBytes) {
			group := ResourceLogs{
				Resource: resourceOf(service),
				ScopeLogs: []ScopeLogs{{
					Scope:      scopeOf(service),
					LogRecords: chunk,
				}},
			}
			cost := sizeOfLogsGroup(group)
			if len(current.ResourceLogs) > 0 {
				cost++ // the comma between the entries
			}
			if len(current.ResourceLogs) > 0 && size+cost > maxBytes {
				out = append(out, current)
				current = ExportLogsRequest{}
				size = sizeOfEmptyLogs
				cost = sizeOfLogsGroup(group)
			}
			current.ResourceLogs = append(current.ResourceLogs, group)
			size += cost
		}
	}
	if len(current.ResourceLogs) > 0 {
		out = append(out, current)
	}
	return out
}

// batchMetrics: the metrics of every service, cut into files.
//
// **A metric is never split** ⇒ ⇒ — a histogram's buckets belong to its
// points ⇒ ⇒ ⇒ — so a file is closed before a metric would cross the
// limit ⇒ ⇒ ⇒ ⇒.
func batchMetrics(services []serviceTemplate, metrics [][]Metric, batch, maxBytes int) []ExportMetricsRequest {
	var out []ExportMetricsRequest
	current := ExportMetricsRequest{}
	size := sizeOfEmptyMetrics
	count := 0
	for index, service := range services {
		for _, metric := range metrics[index] {
			group := ResourceMetrics{
				Resource: resourceOf(service),
				ScopeMetrics: []ScopeMetrics{{
					Scope:   scopeOf(service),
					Metrics: []Metric{metric},
				}},
			}
			cost := sizeOfMetricsGroup(group)
			if len(current.ResourceMetrics) > 0 {
				cost++ // the comma between the entries
			}
			points := metricPointCount(metric)
			if len(current.ResourceMetrics) > 0 && (size+cost > maxBytes || count+points > batch) {
				out = append(out, current)
				current = ExportMetricsRequest{}
				size = sizeOfEmptyMetrics
				count = 0
				cost = sizeOfMetricsGroup(group)
			}
			current.ResourceMetrics = append(current.ResourceMetrics, group)
			size += cost
			count += points
		}
	}
	if len(current.ResourceMetrics) > 0 {
		out = append(out, current)
	}
	return out
}

// chunksOfRecords: a service's records, cut into pieces.
//
// **The two limits again** ⇒ ⇒ — the count and the bytes ⇒ ⇒ ⇒ — and a
// record that is on its own bigger than the limit is a piece of its own ⇒ ⇒
// (the server will refuse it, and that is the server's answer) ⇒ ⇒ ⇒ ⇒.
func chunksOfRecords(records []LogRecord, batch, maxBytes int) [][]LogRecord {
	var out [][]LogRecord
	var current []LogRecord
	size := 0
	for _, record := range records {
		encoded, err := json.Marshal(record)
		if err != nil {
			continue
		}
		cost := len(encoded)
		if len(current) > 0 {
			cost++ // the comma between the records
		}
		if len(current) > 0 && (len(current) >= batch || size+cost > maxBytes) {
			out = append(out, current)
			current = nil
			size = 0
			cost = len(encoded)
		}
		current = append(current, record)
		size += cost
	}
	if len(current) > 0 {
		out = append(out, current)
	}
	return out
}

// The bytes of an empty file — the wrapper around the list.
//
// **The size is exact** ⇒ ⇒ — the wrapper is fixed and the entries are
// joined by a comma ⇒ ⇒ ⇒ — so the number the generator keeps is the
// number the file will have ⇒ ⇒ ⇒ ⇒.
const (
	sizeOfEmptyLogs    = len(`{"resourceLogs":[]}`)
	sizeOfEmptyMetrics = len(`{"resourceMetrics":[]}`)
)

// sizeOfLogsGroup: how many bytes one resource's logs take.
func sizeOfLogsGroup(group ResourceLogs) int {
	encoded, err := json.Marshal(group)
	if err != nil {
		return 0
	}
	return len(encoded)
}

// sizeOfMetricsGroup: how many bytes one resource's metrics take.
func sizeOfMetricsGroup(group ResourceMetrics) int {
	encoded, err := json.Marshal(group)
	if err != nil {
		return 0
	}
	return len(encoded)
}

// metricPoints: how many points a list of metrics carries.
func metricPoints(metrics []Metric) int {
	count := 0
	for _, metric := range metrics {
		count += metricPointCount(metric)
	}
	return count
}

// resourceOf: the resource of a service — **all five kinds of attributes**.
//
// **The names are the semantic conventions' own** ⇒ ⇒ — `host.name`,
// `cloud.provider`, `process.pid` ⇒ ⇒ ⇒ — because that is what the server
// types into its own columns ⇒ ⇒ ⇒ ⇒ — so the dataset exercises the
// projection and not only the maps ⇒ ⇒ ⇒ ⇒ ⇒.
func resourceOf(service serviceTemplate) *Resource {
	attributes := []KeyValue{
		Text("service.name", service.name),
		Text("service.namespace", service.namespace),
		Text("service.version", service.version),
		Text("service.instance.id", service.instance),

		Text("host.id", service.host.id),
		Text("host.name", service.host.name),
		Text("host.type", service.host.kind),
		Text("host.arch", service.host.arch),
		Text("host.os.name", service.host.osName),
		Text("host.os.type", service.host.osType),
		Text("host.os.version", service.host.osVersion),

		Text("container.id", service.container.id),
		Text("container.name", service.container.name),
		Text("container.image.name", service.container.image),
		Text("container.image.tags", service.container.tags),
		Text("container.runtime", service.container.runtime),

		Text("cloud.provider", service.cloud.provider),
		Text("cloud.account.id", service.cloud.account),
		Text("cloud.region", service.cloud.region),
		Text("cloud.availability_zone", service.cloud.zone),

		Number("process.pid", int64(service.process.pid)),
		Text("process.executable.name", service.process.executable),
		Text("process.command_line", service.process.commandLine),
		Text("process.runtime.name", service.process.runtime),
		Text("process.runtime.version", service.process.runtimeVersion),
	}
	return &Resource{Attributes: attributes, SchemaURL: "https://opentelemetry.io/schemas/1.26.0"}
}

// scopeOf: the scope of a service — the instrumentation that made the
// records.
func scopeOf(service serviceTemplate) *Scope {
	return &Scope{
		Name:    "sumimi-gotest/" + service.name,
		Version: service.version,
	}
}

// recordAttributes: the attributes of a record.
//
// **The status is a number and the rest is text** ⇒ ⇒ — because that is
// what the server's two maps are for ⇒ ⇒ ⇒ — and `user.id` is one of many
// users, so the map grows ⇒ ⇒ ⇒ ⇒.
func recordAttributes(service serviceTemplate, picked route, status int, milliseconds int, userID string, pod string) []KeyValue {
	attributes := []KeyValue{
		Text("http.method", picked.method),
		Text("http.route", picked.path),
		Number("http.status_code", int64(status)),
		Text("http.target", picked.path+"?t="+strconv.Itoa(milliseconds)),
		Text("user.id", userID),
		Text("deployment.environment", service.environment),
		Text("k8s.pod.name", pod),
		Text("k8s.namespace.name", service.namespace),
		Text("thread.name", service.thread),
	}
	if service.database != "" {
		attributes = append(attributes, Text("db.system", service.database))
	}
	return attributes
}

// stateAttributes: the state machine's bones and its skin.
//
// **A record that has one carries the whole set** ⇒ ⇒ — the state it is
// about, the one it came from, the one it went to, and what a person says
// about it ⇒ ⇒ ⇒ — because the server lifts all four into their own
// columns ⇒ ⇒ ⇒ ⇒.
func stateAttributes(rng *rand.Rand, service serviceTemplate) []KeyValue {
	if len(service.states) < 2 {
		return nil
	}
	index := rng.Intn(len(service.states) - 1)
	from := service.states[index]
	to := service.states[index+1]
	return []KeyValue{
		Text("state", to),
		Text("state_from", from),
		Text("state_to", to),
		Text("comment", service.comments[index%len(service.comments)]),
	}
}

// traceAndSpan: the ids of a trace and a span — **base64 on the wire**, the
// protobuf's own encoding of bytes ⇒ ⇒.
func traceAndSpan(rng *rand.Rand) (string, string) {
	trace := make([]byte, 16)
	span := make([]byte, 8)
	for index := range trace {
		trace[index] = byte(rng.Intn(256))
	}
	for index := range span {
		span[index] = byte(rng.Intn(256))
	}
	return base64.StdEncoding.EncodeToString(trace), base64.StdEncoding.EncodeToString(span)
}
