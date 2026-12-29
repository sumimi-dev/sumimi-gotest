package otel

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	collectorlogsv1 "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	collectormetricsv1 "go.opentelemetry.io/proto/otlp/collector/metrics/v1"
	collectortracev1 "go.opentelemetry.io/proto/otlp/collector/trace/v1"
	"google.golang.org/protobuf/proto"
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
	// How many customer requests the dataset has.
	//
	// **The requests are the unit** ⇒ ⇒ — the records follow from them, one
	// per hop of each request ⇒ ⇒ ⇒ — so this number says how much traffic
	// the shop had ⇒ ⇒ ⇒ ⇒.
	Requests int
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
	// The encoding the files are written in.
	//
	// **The JSON one is the default** ⇒ ⇒ — it is the encoding the server's
	// parser reads today ⇒ ⇒ ⇒ — and the protobuf one is there to be
	// measured against it, and to be a second opinion on the decoding ⇒ ⇒
	// ⇒ ⇒.
	Format string
}

// DefaultConfig: the dataset a run makes when nothing is said.
//
// **Six services and an hour of them** ⇒ ⇒ — enough to fill a page and to
// have something to filter by, small enough to write in a second ⇒ ⇒ ⇒.
func DefaultConfig() Config {
	return Config{
		Seed:     20260101,
		Services: 6,
		Requests: 4000,
		Minutes:  60,
		End:      0,
		Batch:    5000,
		MaxBytes: DefaultMaxBytes,
		Format:   FormatJSON,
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
	if c.Requests <= 0 {
		c.Requests = defaults.Requests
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
	if c.Format == "" {
		c.Format = defaults.Format
	}
	return c
}

// Dataset: the files of a dataset, and what they say about themselves.
type Dataset struct {
	// The log batches, in order.
	Logs []ExportLogsRequest
	// The metric batches, in order.
	Metrics []ExportMetricsRequest
	// The span batches, in order.
	Spans []ExportSpansRequest
	// **The same batches in the official protobuf shapes** ⇒ ⇒ — made from
	// the memory above, not from the files it wrote ⇒ ⇒ ⇒ — so the two
	// encodings say the same thing ⇒ ⇒ ⇒ ⇒.
	ProtoLogs []*collectorlogsv1.ExportLogsServiceRequest
	// The metric batches, in the protobuf's shapes.
	ProtoMetrics []*collectormetricsv1.ExportMetricsServiceRequest
	// The span batches, in the protobuf's shapes.
	ProtoSpans []*collectortracev1.ExportTraceServiceRequest
	// The encoding the files are written in.
	Format string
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

	services := catalog[:config.Services]
	span := int64(config.Minutes) * 60 * int64(time.Second)
	start := config.End - span
	burst := burstWindow(config, services)

	// ⇒ ⇒ **The requests come first** ⇒ ⇒ — the spans, the records and the
	// metrics are made from them, so the draws happen in one order ⇒ ⇒ ⇒ ⇒.
	requests := buildRequests(rng, config, services, start, config.End, burst)
	fleet := buildFleet(services, start, span)
	groups := buildRecords(rng, requests, services, fleet, start, config.End)
	spanGroups := buildSpans(requests, services, fleet)
	metrics := makeMetrics(requests, services, start, config.End)

	dataset := &Dataset{
		Logs:    batchLogs(groups, services, config.Batch, config.MaxBytes),
		Metrics: batchMetrics(services, metrics, config.Batch, config.MaxBytes),
		Spans:   batchSpans(spanGroups, services, config.Batch, config.MaxBytes),
		Format:  config.Format,
	}
	// ⇒ ⇒ **The protobuf shapes are made from the same memory** ⇒ ⇒ — the
	// records are held once, and each encoding is a shape of them ⇒ ⇒ ⇒ —
	// so the two encodings cannot say different things ⇒ ⇒ ⇒ ⇒.
	for _, batch := range dataset.Logs {
		dataset.ProtoLogs = append(dataset.ProtoLogs, protoLogs(batch))
	}
	for _, batch := range dataset.Metrics {
		dataset.ProtoMetrics = append(dataset.ProtoMetrics, protoMetrics(batch))
	}
	for _, batch := range dataset.Spans {
		dataset.ProtoSpans = append(dataset.ProtoSpans, protoSpans(batch))
	}
	dataset.Manifest = manifestOf(dataset, config, services, requests, groups, burst)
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
// second is the one every request passes through ⇒ ⇒ ⇒ ⇒.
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
//
// ⇒ ⇒ **The protobuf files have their own suffix** ⇒ ⇒ — `logs-000.pb` ⇒ ⇒
// ⇒ — so both encodings can sit in one directory, and the sender knows which
// is which without asking ⇒ ⇒ ⇒ ⇒.
func (d *Dataset) Write(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if d.writesJSON() {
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
		for index, batch := range d.Spans {
			name := fmt.Sprintf("spans-%03d.json", index)
			if err := writeJSON(filepath.Join(dir, name), batch); err != nil {
				return err
			}
		}
	}
	if d.writesProtobuf() {
		for index, batch := range d.ProtoLogs {
			if err := writeProto(filepath.Join(dir, protoFileName(SignalLogs, index)), batch); err != nil {
				return err
			}
		}
		for index, batch := range d.ProtoMetrics {
			if err := writeProto(filepath.Join(dir, protoFileName(SignalMetrics, index)), batch); err != nil {
				return err
			}
		}
		for index, batch := range d.ProtoSpans {
			if err := writeProto(filepath.Join(dir, protoFileName(SignalSpans, index)), batch); err != nil {
				return err
			}
		}
	}
	encoded, err := json.MarshalIndent(d.Manifest, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), append(encoded, '\n'), 0o644)
}

// writesJSON: **whether the JSON files are written**.
//
// ⇒ ⇒ **The format is one of three words** ⇒ ⇒ — `json`, `protobuf` or
// `both` ⇒ ⇒ ⇒ — and the default is the JSON one, the way it always was ⇒
// ⇒ ⇒ ⇒.
func (d *Dataset) writesJSON() bool {
	return d.Format == FormatJSON || d.Format == FormatBoth
}

// writesProtobuf: **whether the protobuf files are written**.
func (d *Dataset) writesProtobuf() bool {
	return d.Format == FormatProtobuf || d.Format == FormatBoth
}

// writeProto: **one protobuf file**.
//
// ⇒ ⇒ **The bytes are the official encoder's** ⇒ ⇒ — `proto.Marshal` on the
// generated structs ⇒ ⇒ ⇒ — so the file is what a collector would post ⇒ ⇒
// ⇒ ⇒.
func writeProto(path string, message proto.Message) error {
	encoded, err := proto.Marshal(message)
	if err != nil {
		return err
	}
	return os.WriteFile(path, encoded, 0o644)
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

// padIndex: **the counter of a file's name** — three digits, so the names
// sort in the order they were made ⇒ ⇒ ⇒.
func padIndex(index int) string {
	return fmt.Sprintf("%03d", index)
}

// batchLogs: the records of every pod, cut into files.
//
// ⇒ ⇒ **A pod's records may be split** ⇒ ⇒ — a file that is too big is a
// file the server refuses ⇒ ⇒ (measured: one service's 5 266 records are
// 4.5 MB, and the server's limit is 2 MB) ⇒ ⇒ ⇒ — and a split is what a
// collector does too: the same resource, in another batch ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The two limits are the count and the bytes** ⇒ ⇒ — the count is
// what a person says ⇒ ⇒ and the bytes are what the server says ⇒ ⇒ ⇒ ⇒.
func batchLogs(groups []logGroup, services []serviceTemplate, batch, maxBytes int) []ExportLogsRequest {
	var out []ExportLogsRequest
	current := ExportLogsRequest{}
	size := sizeOfEmptyLogs
	for _, group := range groups {
		resource := resourceOf(serviceByName(services, group.service), group.pod)
		scope := scopeOf(group.service)
		for _, chunk := range chunksOfRecords(group.records, batch, maxBytes) {
			entry := ResourceLogs{
				Resource:  resource,
				SchemaURL: schemaURLOf(resource),
				ScopeLogs: []ScopeLogs{{
					Scope:      scope,
					LogRecords: chunk,
				}},
			}
			cost := sizeOfLogsGroup(entry)
			if len(current.ResourceLogs) > 0 {
				cost++ // the comma between the entries
			}
			if len(current.ResourceLogs) > 0 && size+cost > maxBytes {
				out = append(out, current)
				current = ExportLogsRequest{}
				size = sizeOfEmptyLogs
				cost = sizeOfLogsGroup(entry)
			}
			current.ResourceLogs = append(current.ResourceLogs, entry)
			size += cost
		}
	}
	if len(current.ResourceLogs) > 0 {
		out = append(out, current)
	}
	return out
}

// batchSpans: the spans of every pod, cut into files.
//
// ⇒ ⇒ **The rules are the logs' rules** ⇒ ⇒ — the count and the bytes, and a
// pod's spans may be split across files ⇒ ⇒ ⇒ — because the receiver takes
// one body at a time and refuses the ones that are too big ⇒ ⇒ ⇒ ⇒.
func batchSpans(groups []spanGroup, services []serviceTemplate, batch, maxBytes int) []ExportSpansRequest {
	var out []ExportSpansRequest
	current := ExportSpansRequest{}
	size := sizeOfEmptySpans
	for _, group := range groups {
		resource := resourceOf(serviceByName(services, group.service), group.pod)
		scope := scopeOf(group.service)
		for _, chunk := range chunksOfSpans(group.spans, batch, maxBytes) {
			entry := ResourceSpans{
				Resource:  resource,
				SchemaURL: schemaURLOf(resource),
				ScopeSpans: []ScopeSpans{{
					Scope: scope,
					Spans: chunk,
				}},
			}
			cost := sizeOfSpansGroup(entry)
			if len(current.ResourceSpans) > 0 {
				cost++ // the comma between the entries
			}
			if len(current.ResourceSpans) > 0 && size+cost > maxBytes {
				out = append(out, current)
				current = ExportSpansRequest{}
				size = sizeOfEmptySpans
				cost = sizeOfSpansGroup(entry)
			}
			current.ResourceSpans = append(current.ResourceSpans, entry)
			size += cost
		}
	}
	if len(current.ResourceSpans) > 0 {
		out = append(out, current)
	}
	return out
}

// batchMetrics: the metrics of every service, cut into files.
//
// ⇒ ⇒ **A metric is never split** ⇒ ⇒ — a histogram's buckets belong to its
// points ⇒ ⇒ ⇒ — so a file is closed before a metric would cross the
// limit ⇒ ⇒ ⇒ ⇒.
func batchMetrics(services []serviceTemplate, metrics [][]Metric, batch, maxBytes int) []ExportMetricsRequest {
	var out []ExportMetricsRequest
	current := ExportMetricsRequest{}
	size := sizeOfEmptyMetrics
	count := 0
	for index, service := range services {
		// ⇒ ⇒ **The metrics are the service's own** ⇒ ⇒ — a histogram of
		// the whole service, not of one pod ⇒ ⇒ ⇒.
		resource := resourceOf(service, pod{})
		for _, metric := range metrics[index] {
			entry := ResourceMetrics{
				Resource:  resource,
				SchemaURL: schemaURLOf(resource),
				ScopeMetrics: []ScopeMetrics{{
					Scope:   scopeOf(service.name),
					Metrics: []Metric{metric},
				}},
			}
			cost := sizeOfMetricsGroup(entry)
			if len(current.ResourceMetrics) > 0 {
				cost++ // the comma between the entries
			}
			points := metricPointCount(metric)
			if len(current.ResourceMetrics) > 0 && (size+cost > maxBytes || count+points > batch) {
				out = append(out, current)
				current = ExportMetricsRequest{}
				size = sizeOfEmptyMetrics
				count = 0
				cost = sizeOfMetricsGroup(entry)
			}
			current.ResourceMetrics = append(current.ResourceMetrics, entry)
			size += cost
			count += points
		}
	}
	if len(current.ResourceMetrics) > 0 {
		out = append(out, current)
	}
	return out
}

// chunksOfRecords: a pod's records, cut into pieces.
//
// ⇒ ⇒ **The two limits again** ⇒ ⇒ — the count and the bytes ⇒ ⇒ ⇒ — and a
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

// chunksOfSpans: a pod's spans, cut into pieces.
//
// ⇒ ⇒ **The two limits again** ⇒ ⇒ — the count and the bytes ⇒ ⇒ ⇒ — and a
// span that is on its own bigger than the limit is a piece of its own ⇒ ⇒ ⇒.
func chunksOfSpans(spans []Span, batch, maxBytes int) [][]Span {
	var out [][]Span
	var current []Span
	size := 0
	for _, span := range spans {
		encoded, err := json.Marshal(span)
		if err != nil {
			continue
		}
		cost := len(encoded)
		if len(current) > 0 {
			cost++ // the comma between the spans
		}
		if len(current) > 0 && (len(current) >= batch || size+cost > maxBytes) {
			out = append(out, current)
			current = nil
			size = 0
			cost = len(encoded)
		}
		current = append(current, span)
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
	sizeOfEmptySpans   = len(`{"resourceSpans":[]}`)
)

// sizeOfSpansGroup: how many bytes one resource's spans take.
func sizeOfSpansGroup(group ResourceSpans) int {
	encoded, err := json.Marshal(group)
	if err != nil {
		return 0
	}
	return len(encoded)
}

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

// resourceOf: the resource of a pod.
//
// **The names are the semantic conventions'** ⇒ ⇒ — `service.name`,
// `host.name`, `container.id`, `cloud.provider`, `process.pid` ⇒ ⇒ ⇒ — and
// the values are the pod's own ⇒ ⇒ ⇒ — because a resource is the thing
// the telemetry is about, and a pod is a thing ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **Every resource says which SDK wrote it** ⇒ ⇒ — the name, the
// language and the version ⇒ ⇒ ⇒ — because that is what an OpenTelemetry
// SDK puts on every resource it writes, and a resource without it is not
// what a collector sent ⇒ ⇒ ⇒ ⇒.
func resourceOf(service serviceTemplate, pod pod) *Resource {
	instance := service.instance
	host := service.hosts[0]
	container := service.container
	pid := int64(service.process.pid)
	if pod.name != "" {
		instance = pod.instance
		host = pod.host
		container.id = pod.container
		pid = int64(pod.pid)
	}
	language, version := sdkOf(service)
	attributes := []KeyValue{
		// ⇒ ⇒ **The SDK's own attributes** ⇒ ⇒ — the same on every resource
		// of the same service, because one service runs one SDK ⇒ ⇒ ⇒.
		Text("telemetry.sdk.name", sdkName),
		Text("telemetry.sdk.language", language),
		Text("telemetry.sdk.version", version),

		Text("service.name", service.name),
		Text("service.namespace", service.namespace),
		Text("service.version", service.version),
		Text("service.instance.id", instance),

		Text("host.id", host.id),
		Text("host.name", host.name),
		Text("host.type", host.kind),
		Text("host.arch", host.arch),
		Text("host.os.name", host.osName),
		Text("host.os.type", host.osType),
		Text("host.os.version", host.osVersion),

		Text("container.id", container.id),
		Text("container.name", container.name),
		Text("container.image.name", container.image),
		Text("container.image.tags", container.tags),
		Text("container.runtime", container.runtime),

		Text("cloud.provider", service.cloud.provider),
		Text("cloud.account.id", service.cloud.account),
		Text("cloud.region", service.cloud.region),
		Text("cloud.availability_zone", service.cloud.zone),

		Number("process.pid", pid),
		Text("process.executable.name", service.process.executable),
		Text("process.command_line", service.process.commandLine),
		Text("process.runtime.name", service.process.runtime),
		Text("process.runtime.version", service.process.runtimeVersion),

		// ⇒ ⇒ **The Kubernetes names** ⇒ ⇒ — the namespace, the deployment
		// and the container are the same for every pod of the service ⇒ ⇒ ⇒.
		Text("k8s.namespace.name", service.namespace),
		Text("k8s.deployment.name", service.name),
		Text("k8s.container.name", container.name),
	}
	if pod.name != "" {
		// ⇒ ⇒ **The pod's own names** ⇒ ⇒ — the name changes when the
		// deployment rolls, the uid belongs to this pod alone, and the node
		// is the one it landed on ⇒ ⇒ ⇒ — so a reader can see the fleet
		// churn ⇒ ⇒ ⇒ ⇒.
		attributes = append(attributes,
			Text("k8s.pod.name", pod.name),
			Text("k8s.pod.uid", pod.uid),
			Text("k8s.node.name", pod.host.name),
		)
	}
	return &Resource{Attributes: attributes, SchemaURL: "https://opentelemetry.io/schemas/1.26.0"}
}

// scopeOf: the scope of a service — the instrumentation that made the
// records.
func scopeOf(service string) *Scope {
	return &Scope{
		Name:    "sumimi-gotest/" + service,
		Version: "1.0.0",
	}
}

// manifestOf: what the dataset says about itself.
func manifestOf(dataset *Dataset, config Config, services []serviceTemplate, requests []request, groups []logGroup, burst Burst) Manifest {
	manifest := Manifest{
		Version: 5,
		Params: Params{
			Seed:        config.Seed,
			Services:    config.Services,
			Requests:    config.Requests,
			Minutes:     config.Minutes,
			EndUnixNano: config.End,
			Batch:       config.Batch,
			MaxBytes:    config.MaxBytes,
			Format:      config.Format,

			SDKName:             sdkName,
			SDKLanguages:        map[string]string{},
			SDKVersions:         map[string]string{},
			ObservedLagMinNanos: observedLagMin,
			ObservedLagMaxNanos: observedLagMax,
			UnsampledPerMille:   unsampledPerMille,
			SummaryQuantiles:    summaryQuantiles,
			ExponentialScale:    exponentialScale,
		},
		Burst: burst,
		Graph: graphOf(services),
	}
	for _, service := range services {
		language, version := sdkOf(service)
		manifest.Params.SDKLanguages[service.name] = language
		manifest.Params.SDKVersions[service.name] = version
	}

	traced := 0
	untraced := 0
	for _, group := range groups {
		for _, record := range group.records {
			if record.TraceID == "" {
				untraced++
				continue
			}
			traced++
		}
	}
	manifest.Totals.TracedRecords = traced
	manifest.Totals.UntracedRecords = untraced
	manifest.Totals.Requests = len(requests)

	// ⇒ ⇒ **The traces say how deep they go** ⇒ ⇒ — the hops of a trace, the
	// median of them and the longest ⇒ ⇒ ⇒ ⇒.
	hops := map[string]int{}
	depths := make([]int, 0, len(requests))
	for _, request := range requests {
		depth := len(request.hops)
		depths = append(depths, depth)
		hops[strconv.Itoa(depth)]++
	}
	sort.Ints(depths)
	manifest.Traces = Traces{
		Count:      len(requests),
		Hops:       hops,
		MedianHops: medianOf(depths),
		MaxHops:    maxOf(depths),
	}

	// ⇒ ⇒ **The traces say how many spans they have** ⇒ ⇒ — the tree of each
	// one, the median of them and the longest ⇒ ⇒ ⇒ ⇒.
	spans := map[string]int{}
	depths = depths[:0]
	kinds := map[string]int{}
	total := 0
	for _, request := range requests {
		count := len(request.spans)
		depths = append(depths, count)
		spans[strconv.Itoa(count)]++
		total += count
		for _, span := range request.spans {
			kinds[kindName(span.kind)]++
		}
	}
	sort.Ints(depths)
	manifest.Traces.Spans = spans
	manifest.Traces.MedianSpans = medianOf(depths)
	manifest.Traces.MaxSpans = maxOf(depths)
	manifest.Traces.Kinds = kinds

	// ⇒ ⇒ **The spans and the records are told apart** ⇒ ⇒ — a span that
	// carries a record, and a record that carries a span ⇒ ⇒ ⇒.
	manifest.Totals.SpansWithLog = traced
	manifest.Totals.SpansWithoutLog = total - traced
	manifest.Totals.LogsWithSpan = traced
	manifest.Totals.LogsWithoutSpan = untraced

	// ⇒ ⇒ **The new facts are counted from the files themselves** ⇒ ⇒ — the
	// spans that carry an event, the records that carry an observed moment,
	// and the traces the sampler kept and the traces it dropped ⇒ ⇒ ⇒ — so
	// the manifest says what is in the dataset and not what was meant to be
	// in it ⇒ ⇒ ⇒ ⇒.
	for _, batch := range dataset.Spans {
		for _, group := range batch.ResourceSpans {
			for _, scope := range group.ScopeSpans {
				for _, span := range scope.Spans {
					if len(span.Events) > 0 {
						manifest.Totals.SpansWithEvent++
					}
				}
			}
		}
	}
	for _, batch := range dataset.Logs {
		for _, group := range batch.ResourceLogs {
			for _, scope := range group.ScopeLogs {
				for _, record := range scope.LogRecords {
					if record.ObservedTimeUnixNano != "" {
						manifest.Totals.RecordsWithObservedTime++
					}
				}
			}
		}
	}
	for _, request := range requests {
		if request.flags&sampledFlag != 0 {
			manifest.Totals.SampledTraces++
			continue
		}
		manifest.Totals.UnsampledTraces++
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
			Bytes:   jsonBytesOf(batch),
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
			Bytes:  jsonBytesOf(batch),
		})
		manifest.Totals.MetricPoints += count
	}
	for index, batch := range dataset.Spans {
		count := 0
		for _, group := range batch.ResourceSpans {
			for _, scope := range group.ScopeSpans {
				count += len(scope.Spans)
			}
		}
		manifest.Files = append(manifest.Files, File{
			Name:  fmt.Sprintf("spans-%03d.json", index),
			Kind:  "spans",
			Spans: count,
			Bytes: jsonBytesOf(batch),
		})
		manifest.Totals.Spans += count
	}
	manifest.Totals.Files = len(manifest.Files)

	// ⇒ ⇒ **The protobuf files are listed when they are written** ⇒ ⇒ — the
	// sender reads the list and knows what to send ⇒ ⇒ ⇒ — and their counts
	// are the counts of the same records ⇒ ⇒ ⇒ ⇒.
	if dataset.writesProtobuf() {
		for index, batch := range dataset.ProtoLogs {
			manifest.ProtoFiles = append(manifest.ProtoFiles, File{
				Name:    protoFileName(SignalLogs, index),
				Kind:    "logs",
				Records: protoLogCount(batch),
				Bytes:   protoBytesOf(batch),
			})
		}
		for index, batch := range dataset.ProtoMetrics {
			manifest.ProtoFiles = append(manifest.ProtoFiles, File{
				Name:   protoFileName(SignalMetrics, index),
				Kind:   "metrics",
				Points: protoMetricPointCount(batch),
				Bytes:  protoBytesOf(batch),
			})
		}
		for index, batch := range dataset.ProtoSpans {
			manifest.ProtoFiles = append(manifest.ProtoFiles, File{
				Name:  protoFileName(SignalSpans, index),
				Kind:  "spans",
				Spans: protoSpanCount(batch),
				Bytes: protoBytesOf(batch),
			})
		}
	}

	// ⇒ ⇒ **The bytes of both encodings are in the manifest** ⇒ ⇒ — the
	// comparison is the whole reason the protobuf files exist, so it has to
	// be in the dataset's own account of itself ⇒ ⇒ ⇒ ⇒.
	manifest.Bytes = bytesOf(dataset)
	return manifest
}

// bytesOf: **how big the dataset is, in each encoding**.
//
// ⇒ ⇒ **Both encodings are measured, always** ⇒ ⇒ — the JSON files are the
// ones the server reads and the protobuf ones are the ones to compare them
// with ⇒ ⇒ ⇒ — so the manifest carries the comparison even when only one of
// the two was written out ⇒ ⇒ ⇒ ⇒.
func bytesOf(dataset *Dataset) Bytes {
	out := Bytes{}
	for _, batch := range dataset.Logs {
		out.JSON.Logs += jsonBytesOf(batch)
	}
	for _, batch := range dataset.Metrics {
		out.JSON.Metrics += jsonBytesOf(batch)
	}
	for _, batch := range dataset.Spans {
		out.JSON.Spans += jsonBytesOf(batch)
	}
	out.JSON.Total = out.JSON.Logs + out.JSON.Metrics + out.JSON.Spans
	for _, batch := range dataset.ProtoLogs {
		out.Protobuf.Logs += protoBytesOf(batch)
	}
	for _, batch := range dataset.ProtoMetrics {
		out.Protobuf.Metrics += protoBytesOf(batch)
	}
	for _, batch := range dataset.ProtoSpans {
		out.Protobuf.Spans += protoBytesOf(batch)
	}
	out.Protobuf.Total = out.Protobuf.Logs + out.Protobuf.Metrics + out.Protobuf.Spans
	return out
}

// jsonBytesOf: **how many bytes the JSON encoding of a batch takes** — the
// same number the file will have ⇒ ⇒ ⇒.
func jsonBytesOf(value any) int64 {
	encoded, err := json.Marshal(value)
	if err != nil {
		return 0
	}
	return int64(len(encoded))
}

// graphOf: the call graph of the dataset — who calls whom, and how often.
func graphOf(services []serviceTemplate) []Edge {
	var out []Edge
	for _, service := range services {
		seen := map[string]int{}
		for _, call := range service.calls {
			// ⇒ ⇒ **A call to a service that is not in the dataset** ⇒ ⇒ —
			// it is not made, so it is not in the graph either ⇒ ⇒ ⇒ ⇒.
			if _, there := lookupService(services, call.to); !there {
				continue
			}
			seen[call.to] += call.p
		}
		names := make([]string, 0, len(seen))
		for name := range seen {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			out = append(out, Edge{From: service.name, To: name, Probability: seen[name]})
		}
	}
	return out
}

// medianOf: the middle number of a list.
func medianOf(values []int) float64 {
	if len(values) == 0 {
		return 0
	}
	middle := len(values) / 2
	if len(values)%2 == 1 {
		return float64(values[middle])
	}
	return float64(values[middle-1]+values[middle]) / 2
}

// maxOf: the largest number of a list.
func maxOf(values []int) int {
	largest := 0
	for _, value := range values {
		if value > largest {
			largest = value
		}
	}
	return largest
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
