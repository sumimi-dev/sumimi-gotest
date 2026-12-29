# otel — the OpenTelemetry dataset

**What this is** — a synthetic set of OTLP logs, metrics and traces, made on
demand, sent to a Sumimi instance, and read back. It is the test data for the
telemetry path: `POST /v1/logs`, `POST /v1/metrics`, `POST /v1/traces` — and
the same three over gRPC, at the OTLP services' own addresses — and the reads
`GET /api/otel/logs`, `GET /api/otel/metrics`,
`GET /api/otel/resources`.

**It is synthetic** — the corpus (`internal/corpus`) is encrypted and
published because it holds a real umami snapshot, which is somebody's data.
This dataset holds nothing but what we made up, so there is **no key and no
release asset** — it is generated on demand, and the seed is on the command
line.

## The commands

```
# make the dataset
go run ./cmd/sumimi-gotest otel gen --out dataset \
    --seed 20260101 --services 6 --requests 4000 --minutes 60 \
    --end 1794000000000000000 --batch 5000 --max-bytes 1500000

# make it in both encodings
go run ./cmd/sumimi-gotest otel gen --out dataset --format both \
    --seed 20260101 --services 6 --requests 4000 --minutes 60 \
    --end 1794000000000000000 --batch 5000 --max-bytes 1500000

# send it
go run ./cmd/sumimi-gotest otel send --dir dataset \
    --url http://127.0.0.1:3000 --token TOKEN --concurrency 4

# send it and measure the reading of it
go run ./cmd/sumimi-gotest otel bench --dir dataset \
    --url http://127.0.0.1:3000 --token TOKEN

# send the spans too
go run ./cmd/sumimi-gotest otel send --dir dataset --signal all \
    --url http://127.0.0.1:3000 --token TOKEN

# send the protobuf files, with the protobuf content type
go run ./cmd/sumimi-gotest otel send --dir dataset --encoding protobuf \
    --url http://127.0.0.1:3000 --token TOKEN

# send the protobuf files over gRPC
go run ./cmd/sumimi-gotest otel send --dir dataset --encoding grpc \
    --url http://127.0.0.1:3100 --token TOKEN
```

`--signal` says what goes to the server: `logs`, `metrics`, `spans`, or
`all` ⇒ ⇒ — the default is the logs and the metrics, the way it was before
the traces were there ⇒ ⇒ ⇒ — and the spans go to `POST /v1/traces` ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **`--format` says which encoding the files are written in** ⇒ ⇒ —
`json`, `protobuf` or `both` ⇒ ⇒ ⇒ — and the default is `json`, the way it
always was ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **`--encoding` says which encoding is sent** ⇒ ⇒ — `json`, `protobuf`
or `grpc` ⇒ ⇒ ⇒ — and it decides the content type with it: `application/json`
or `application/x-protobuf` ⇒ ⇒ ⇒ ⇒.

`--token` is a bearer token — a session token or an API key; the server takes
both. When it is not given, the tool logs in with `--user` and `--password`
(the password comes from `SUMIMI_ADMIN_PASSWORD` when the flag is not given).

`--end` is the end of the range, in nanoseconds since the epoch. It is
optional — without it the range ends now — but **a test that wants the same
bytes twice has to say it**, because the clock is the one thing the seed
does not fix.

**`--requests` is the unit** ⇒ ⇒ — the number of customer requests, not the
number of records ⇒ ⇒ ⇒ — because the records follow from the requests, one
per hop of each one ⇒ ⇒ ⇒ ⇒.

## The shape of the dataset

### The shop and its calls

The catalogue is a shop: a storefront, a gateway behind it, a checkout that
charges, a payment that talks to the bank, a worker that writes the ledger,
a search that reads the index, a stockroom and a notice board. **Every
service says which services it calls and how often** ⇒ ⇒ — the probabilities
are per thousand of the requests that arrive there ⇒ ⇒ ⇒.

```
web-frontend  →  edge-gateway
edge-gateway  →  search-service          (a browse)
edge-gateway  →  checkout-api            (a checkout)
checkout-api  →  inventory-service
checkout-api  →  payment-gateway
checkout-api  →  order-worker
checkout-api  →  notification-service
```

The graph is in the manifest, so a test can read it instead of counting the
records.

### A request is a trace

**One request is one trace** ⇒ ⇒ — the customer's action, the route it came
in on, the customer it is for, the order it belongs to, and what happened to
it ⇒ ⇒ ⇒.

⇒ ⇒ **The call graph makes the chain** ⇒ ⇒ — the request walks the calls,
and every hop is a log record: the same trace id, its own span id, and the
parent's span id in the `span.parent_span_id` attribute ⇒ ⇒ ⇒ — and that
parent is the caller's own span, the one the call was made under ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The records are in the order the work happened** ⇒ ⇒ — the entry is
the oldest, the deepest is the newest, and the gaps between them are the
durations ⇒ ⇒ ⇒.

⇒ ⇒ **Some traces are one hop long** ⇒ ⇒ — a request served from the edge
cache, one the customer abandoned, one the gateway rejected ⇒ ⇒ ⇒.

⇒ ⇒ **The outcome decides the whole chain** ⇒ ⇒ — a success is `INFO` with
a 200 all the way down; a timeout is `WARN` with a 504 at the slow hop; a
failure is `ERROR` (or `FATAL`) with a 500 where it broke ⇒ ⇒ ⇒.

⇒ ⇒ **A failure is inherited** ⇒ ⇒ — the hops above it say 503 and `ERROR`
too, because a dependency that is down shows up in every service above it ⇒
⇒ ⇒ ⇒.

⇒ ⇒ **The status code and the severity agree** ⇒ ⇒ — an error is five
hundred or more, a warning is four hundred or more, and an ordinary answer
is below four hundred ⇒ ⇒ ⇒ — so a reader can trust the number without
reading the word beside it ⇒ ⇒ ⇒ ⇒.

### The spans of a trace

**A span is not a log record** ⇒ ⇒ — the span is the operation, and a record
is an event that happened during it ⇒ ⇒ ⇒ — so the chain is built as spans
first and the records are attached to them afterwards ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A call is two spans** ⇒ ⇒ — the caller has a **client** span of the
call it made, and the callee has a **server** span of the request it
answered ⇒ ⇒ ⇒ — and the client span is the parent of the server span, so
the tree is the call graph itself ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The queue is a pair of its own** ⇒ ⇒ — the checkout puts the order on
the queue and the worker takes it off, so the caller's span is a
**producer** and the worker's is a **consumer** ⇒ ⇒ ⇒ — and they are of the
same trace too ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The work inside a service is internal** ⇒ ⇒ — the query against the
service's own store, the look in the cache, the render — each one is an
**internal** span under the server span ⇒ ⇒ ⇒.

⇒ ⇒ **The spans are named after the operation** ⇒ ⇒ — `POST /api/v1/orders`
for a server span, the same name for the client span that made it,
`SELECT orders` for the query ⇒ ⇒ ⇒ — and the kind says what it is: 1
internal, 2 server, 3 client, 4 producer, 5 consumer ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The moments are strings** ⇒ ⇒ — a nanosecond since the epoch does not
fit in a float ⇒ ⇒ ⇒ — so `startTimeUnixNano` and `endTimeUnixNano` are
decimal text on the wire ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **Most spans carry no record at all** ⇒ ⇒ — the caller's side of a call
is not written about, and the work inside a service is not either ⇒ ⇒ ⇒ —
so the spans without a log record are the larger half, while the records
without a span are the background ones: a health check, a scheduled job ⇒ ⇒
⇒ ⇒.

⇒ ⇒ **The record hangs on its span** ⇒ ⇒ — the record's span id is the id of
the span it happened in, and the `span.parent_span_id` attribute names that
span's own parent ⇒ ⇒ ⇒ — so a reader can walk from a record to the call
that made it ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A span may carry no record, one, or a few** ⇒ ⇒ — today the hop's own
span carries the one record the service wrote, and the caller's side and the
work inside the service carry none ⇒ ⇒ ⇒ — the model is the same one the
data model uses, where an event happens during an operation ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A span that broke carries the exception** ⇒ ⇒ — an **event**, with its
own moment, named `exception`, and carrying `exception.type`,
`exception.message` and `exception.stacktrace` ⇒ ⇒ ⇒ — and only a span that
broke carries one ⇒ ⇒ ⇒ — because a span that did what it was asked to has
nothing to report ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The status says what went wrong** ⇒ ⇒ — the message of a span in
error is the same sentence as the exception's message ⇒ ⇒ ⇒ — because the
two are about the same failure, and a reader who has only the status should
still know what happened ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The caller says it in its own words** ⇒ ⇒ — the caller did not break,
the call it made did not come back well ⇒ ⇒ ⇒ — so the caller's span says
"the call to the payment gateway did not go through" where the callee's
span says why it broke ⇒ ⇒ ⇒ ⇒.

### The facts of the wire

⇒ ⇒ **Every resource says which SDK wrote it** ⇒ ⇒ — `telemetry.sdk.name`,
`telemetry.sdk.language` and `telemetry.sdk.version` ⇒ ⇒ ⇒ — and the
language is the service's own, because a Go service's telemetry was made by
the Go SDK ⇒ ⇒ ⇒ — and it is the same on every resource of the same
service, because one service runs one SDK ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A record is seen a moment after it is written** ⇒ ⇒ — the
`observedTimeUnixNano` is a few milliseconds later than the
`timeUnixUnixNano` ⇒ ⇒ ⇒ — and the lag is never the same twice, because the
collector's own work is not the same twice ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A pod's resource carries the whole Kubernetes set** ⇒ ⇒ — the
namespace, the pod, the pod's uid, the node, the container and the
deployment ⇒ ⇒ ⇒ — and the uid and the node belong to that pod alone, and
do not change while it lives ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The records carry the facts of the request** ⇒ ⇒ — `http.method`,
`http.route`, `http.status_code`, `url.path`, `url.query` (when there is
one), `client.address`, `user_agent.original` and
`network.protocol.version` ⇒ ⇒ ⇒.

⇒ ⇒ **The route is the template and the path is the truth** ⇒ ⇒ — the route
says what the request was for, and the path says what was asked for, with
the placeholders filled in ⇒ ⇒ ⇒ — and the two go together with the method
the service answers that route on ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The customer is the client at the edge only** ⇒ ⇒ — the storefront is
talked to by a browser, and everything below it is talked to by the service
above ⇒ ⇒ ⇒ — so the address and the agent change as the request goes down
⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The flags are the trace's own** ⇒ ⇒ — the W3C trace flags, and bit 0
says the trace was sampled ⇒ ⇒ ⇒ — and every span of a trace carries the
same flags, and so does every record of it ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **A few traces are not sampled** ⇒ ⇒ — the head sampler drops the ones
it does not want, and the ones it drops are still written, with the sampled
bit clear ⇒ ⇒ ⇒ — so a reader that checks the flags finds both kinds ⇒ ⇒ ⇒
⇒.

### The bones and the skin

`state`, `state_from`, `state_to` and `comment` are a lifecycle read across
the chain: `received` at the storefront, `routed` at the gateway, `placed`
at the checkout, `reserved`, `paid`, `fulfilled`, `notified`. **A record's
`state_from` is the state of the record before it in the chain**, and its
`state_to` is the state of the record after it.

### The metrics follow the requests

The metrics are not drawn beside the logs — they are computed from them.
**One point per collection interval (a minute) per service** ⇒ ⇒ — and the
distribution of the points is the distribution of the requests that service
handled in that minute ⇒ ⇒ ⇒.

| metric | kind | what it is |
| --- | --- | --- |
| `http.server.duration` | histogram | the durations the service took, with the buckets |
| `rpc.server.duration` | exponential histogram | the calls the service served, on the time it spent on them |
| `queue.depth` | gauge | the waiting — it follows the latency |
| `process.cpu.time` | sum | the CPU time, monotonic and cumulative, its rate following the load |
| `process.memory.usage` | gauge | a load-following baseline and the slow saw-tooth of the collector's cycle |
| `http.server.request.duration` | summary | the quantiles a dashboard asks for |

⇒ ⇒ **The summary carries four quantiles** ⇒ ⇒ — p50, p90, p95 and p99 ⇒
⇒ ⇒ — and they are the real quantiles of that minute's values, read at
their own places, and not numbers that look like quantiles ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The exponential histogram adds up** ⇒ ⇒ — the count is the buckets
and the zero count together, and a point with values has buckets ⇒ ⇒ ⇒ —
and the scale is three, which is the fineness of the buckets the generator
implies ⇒ ⇒ ⇒ ⇒.

### The day and the fleet

**The traffic is not even over the day** ⇒ ⇒ — a table of multipliers by the
hour of the day (UTC), so a busy hour has more of it than a quiet one ⇒ ⇒ ⇒.

**The fleet churns** ⇒ ⇒ — a deployment rolls every ten minutes, the pods
are replaced, the replica count goes up and down with the load, and the node
a pod runs on changes with the pod ⇒ ⇒ ⇒ — so `k8s.pod.name` and
`service.instance.id` both change over a long window ⇒ ⇒ ⇒ ⇒.

### The ids

Most records carry a trace id; the ones that do not are the background
records — a health check, a scheduled job, a periodic task — which have no
request to be part of.

⇒ ⇒ **The same bytes have two spellings** ⇒ ⇒ — the logs write the trace id
and the span id in base64, because that is what the server's parser reads
there, and the spans write them in hex, because that is the OTLP JSON
encoding's own spelling ⇒ ⇒ ⇒ — so the two files say the same thing in the
words their own format uses ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **Every span has a trace id** ⇒ ⇒ — a span is always in a trace, even
the internal ones ⇒ ⇒ ⇒ — and the ids are the same bytes in both files ⇒ ⇒
⇒ ⇒.

## The files

| file | what it holds |
| --- | --- |
| `logs-NNN.json` | an OTLP logs request — `resourceLogs` → `scopeLogs` → `logRecords` |
| `metrics-NNN.json` | an OTLP metrics request — `resourceMetrics` → `scopeMetrics` → `metrics` |
| `spans-NNN.json` | an OTLP traces request — `resourceSpans` → `scopeSpans` → `spans` |
| `logs-NNN.pb` | the same logs, in the official protobuf encoding |
| `metrics-NNN.pb` | the same metrics, in the official protobuf encoding |
| `spans-NNN.pb` | the same spans, in the official protobuf encoding |
| `manifest.json` | the counts per file and in total, the parameters, the traces, the spans, the call graph and the error burst's window |

The manifest is what makes the dataset assertable: a test reads the counts
from it instead of counting the records itself.

⇒ ⇒ **The manifest says how the spans sit** ⇒ ⇒ — how many there are, how
many carry a record and how many do not, and how the traces are shaped: the
hops of a trace, the spans of a trace, and the kinds of the spans ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The manifest says what is new** ⇒ ⇒ — how many spans carry the
exception, how many records carry an observed moment, how many traces were
sampled and how many were dropped, and the parameters behind them: the SDK
and its language and its version, the range of the lag, the rate of the
sampler, the quantiles and the scale ⇒ ⇒ ⇒ ⇒.

## The size of a file

**A receiver refuses a body that is too large** ⇒ ⇒ — measured: a 4.5 MB
batch came back as `413 Failed to buffer the request body: length limit
exceeded` ⇒ ⇒ — and the instance's own limit is 2 MB by default
(`SUMIMI_MAX_BODY_BYTES`) ⇒ ⇒ ⇒.

⇒ ⇒ So the generator cuts the files by **bytes** as well as by count ⇒ ⇒ —
`--max-bytes` is the limit, and it is 1.5 MB by default ⇒ ⇒ ⇒ ⇒
⇒ ⇒ ⇒ **⇒ ⇒ The default leaves room under the server's 2 MB** ⇒ ⇒ ⇒ ⇒
⇒ ⇒ ⇒ **⇒ ⇒ ⇒ A service's records are split across files when they do not
fit** ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ **⇒ ⇒ ⇒ ⇒ ⇒ (a collector does the same: the same
resource, in another batch) ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒** ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ ⇒ **⇒ ⇒ ⇒ A bigger dataset means a bigger `--max-bytes` and a server
with `SUMIMI_MAX_BODY_BYTES` to match** ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒ ⇒.

## The two encodings

**The same data, in the OTLP JSON encoding and in the OTLP protobuf
encoding** ⇒ ⇒ — the JSON files are the ones the server's parser reads today
⇒ ⇒ ⇒ — and the protobuf files are the official ones, written with the
OpenTelemetry proto module's own generated code ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The two encodings are made from the same memory** ⇒ ⇒ — the dataset
holds its records once, and each encoding is a shape of that one ⇒ ⇒ ⇒ — so
they cannot drift apart ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The ids are the one thing that changes shape** ⇒ ⇒ — the JSON
encoding writes a trace id as text and the protobuf writes it as bytes ⇒ ⇒
⇒ — so the ids are decoded on the way in ⇒ ⇒ ⇒ ⇒:
the logs spell them in base64 (the server's own spelling), the spans in hex,
and the protobuf takes the bytes both of them mean ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The moments change shape too** ⇒ ⇒ — a nanosecond is a decimal string
in the JSON encoding and a `fixed64` in the protobuf ⇒ ⇒ ⇒ — so the text is
read on the way in ⇒ ⇒ ⇒ ⇒.

### How much smaller the protobuf is

**Measured on the demo instance's parameters** ⇒ ⇒ — `--services 8
--requests 30000 --minutes 1440 --end 1794000000000000000 --seed 20260101
--batch 5000 --max-bytes 1500000` ⇒ ⇒ ⇒ — with `--format both` ⇒ ⇒ ⇒:

| signal | JSON | protobuf | the protobuf is |
| --- | --- | --- | --- |
| the logs | 115 244 169 B | 57 177 505 B | 49.6 % of it |
| the metrics | 14 191 949 B | 6 875 645 B | 48.5 % of it |
| the spans | 184 982 449 B | 84 605 192 B | 45.7 % of it |
| **all of it** | **314 418 567 B** | **148 658 342 B** | **47.3 % of it** |

⇒ ⇒ **The logs win the most** ⇒ ⇒ — a record carries the facts of its own
request now, and the JSON writes the same keys out again and again, while
the protobuf writes each key once ⇒ ⇒ ⇒.

⇒ ⇒ **The manifest carries the numbers** ⇒ ⇒ — `bytes.json` and
`bytes.protobuf`, per signal and in total ⇒ ⇒ ⇒ — so a test reads the
comparison instead of measuring the files itself ⇒ ⇒ ⇒ ⇒. The bytes are
measured in both encodings whether the protobuf files were written out or
not ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The files are cut the same way** ⇒ ⇒ — the batching counts the JSON
bytes, so a `.pb` file is much smaller than the limit it was cut for ⇒ ⇒ ⇒
— and a protobuf-native batching would put more in each file ⇒ ⇒ ⇒ ⇒.

## The three transports

**The OTLP specification defines two** ⇒ ⇒ — HTTP and gRPC ⇒ ⇒ ⇒ — and the
HTTP one has two encodings ⇒ ⇒ ⇒ ⇒. So the same dataset travels three ways:
the JSON files over HTTP, the protobuf files over HTTP, and the protobuf
files over gRPC ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The gRPC one is the official client** ⇒ ⇒ — the OTLP proto module's own
generated service clients, `NewLogsServiceClient` and its two siblings ⇒ ⇒
⇒ — and not a hand-written one ⇒ ⇒ ⇒ — so what the server's gRPC receivers
are measured against is what an OpenTelemetry collector would send them ⇒ ⇒
⇒ ⇒.

⇒ ⇒ **The url flag stays the same** ⇒ ⇒ — `http://127.0.0.1:3100` ⇒ ⇒ ⇒ —
and the host and port are taken from it, because a gRPC dial target is
`host:port` with no scheme ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The channel is cleartext** ⇒ ⇒ — gRPC's own "insecure" credentials ⇒
⇒ ⇒ — because the receivers speak HTTP/2 without TLS, the way a collector
reaches a local agent ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The answer is checked like the HTTP one** ⇒ ⇒ — the standard's
`ExportLogsServiceResponse` and its two siblings ⇒ ⇒ ⇒ — and a partial
success with rejections in it is a failure, not a quiet success ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The token travels in the metadata** ⇒ ⇒ — the `authorization` header a
gRPC call carries ⇒ ⇒ ⇒ — so a server that wants a bearer finds it where a
gRPC client puts it ⇒ ⇒ ⇒ ⇒.

### What the server answered

Measured against the demo instance (`127.0.0.1:3100`, three services, three
files — 86 log records, 180 metric points, 104 spans) ⇒ ⇒ — the three
exports were accepted ⇒ ⇒ ⇒ — each one with the standard's empty answer and
no rejections in it ⇒ ⇒ ⇒ ⇒. The records came back through the reads
(`/api/otel/logs`, `/api/otel/metrics`, `/api/otel/spans`), so the gRPC
path lands the same data the HTTP one does ⇒ ⇒ ⇒ ⇒.

⇒ ⇒ **The test proves the path without a server** ⇒ ⇒ — a `grpc.Server` with
the three official services on it, recording what it is given ⇒ ⇒ ⇒ — so
the counts, the ids and the moments are checked, and not only that the call
returned ⇒ ⇒ ⇒ ⇒.

## What it exercises on the server side

- **The resource projection** — every pod carries `service.*`, `host.*`,
  `container.*`, `cloud.*` and `process.*`, the well-known attributes the
  server types into `otel_service`, `otel_host`, `otel_container`,
  `otel_cloud` and `otel_process`.
- **The three attribute maps** — the text map, the number map
  (`http.status_code`, `process.pid`) and the dates that are not there yet.
- **The state machine's bones and its skin** — the records of a request
  carry `state`, `state_from`, `state_to` and `comment`, which the server
  lifts into their own columns.
- **All five metric kinds** — `gauge` (`queue.depth`, `process.memory.usage`),
  `sum` (`process.cpu.time`, monotonic and cumulative), `histogram`
  (`http.server.duration`), `exponentialHistogram` (`rpc.server.duration`) and
  `summary` (`http.server.request.duration`). The points carry their own
  attributes, so the metric→attribute path has something to project.
- **Time and severity filtering** — the records span the whole range, and one
  service fails hard inside the burst window the manifest names.
- **The trace columns** — most records carry a 16-byte trace id and an 8-byte
  span id, base64 on the wire as OTLP wants them, and the parent span id in
  an attribute.
- **The traces receiver** — the spans go to `POST /v1/traces` as an OTLP
  traces request: hex ids, decimal moments, the kinds and the statuses, and a
  parent that is a span of the same trace.
- **The gRPC receivers** — the same three signals, over the OTLP services,
  with the official client — so the server's own gRPC path is exercised by
  the standard's client, and not only by an HTTP post.
- **The facts of a real collector** — the SDK's own attributes on every
  resource, the observed moment on every record, the exception event on
  every span that broke, the status message that says what went wrong, the
  trace flags on every span of a trace, the four quantiles of the summary,
  the Kubernetes set on every pod, and the request's own facts on every
  record.

## The determinism

The generator is `rand.New(rand.NewSource(seed))` — a local generator, never
the package's own functions, which are seeded by the clock. The same seed
and the same parameters give byte-identical files; another seed gives other
bytes. The tests in `otel_test.go`, `dataset_test.go` and `spans_test.go`
check exactly that.

⇒ ⇒ **The draw order is fixed** ⇒ ⇒ — the requests are made first, in a
fixed order, and the spans, the records and the metrics are made from them
afterwards ⇒ ⇒ ⇒ — so the bytes do not depend on how the records were put
together ⇒ ⇒ ⇒ ⇒.
