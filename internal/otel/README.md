# otel — the OpenTelemetry dataset

**What this is** — a synthetic set of OTLP logs and metrics, made on demand,
sent to a Sumimi instance, and read back. It is the test data for the
telemetry path: `POST /v1/logs`, `POST /v1/metrics`, and the three reads
`GET /api/otel/logs`, `GET /api/otel/metrics`, `GET /api/otel/resources`.

**It is synthetic** — the corpus (`internal/corpus`) is encrypted and
published because it holds a real umami snapshot, which is somebody's data.
This dataset holds nothing but what we made up, so there is **no key and no
release asset** — it is generated on demand, and the seed is on the command
line.

## The commands

```
# make the dataset
go run ./cmd/sumimi-gotest otel gen --out dataset \
    --seed 20260101 --services 5 --logs 20000 --minutes 60 \
    --end 1794000000000000000 --batch 5000 --max-bytes 1500000

# send it
go run ./cmd/sumimi-gotest otel send --dir dataset \
    --url http://127.0.0.1:3000 --token TOKEN --concurrency 4

# send it and measure the reading of it
go run ./cmd/sumimi-gotest otel bench --dir dataset \
    --url http://127.0.0.1:3000 --token TOKEN
```

`--token` is a bearer token — a session token or an API key; the server takes
both. When it is not given, the tool logs in with `--user` and `--password`
(the password comes from `SUMIMI_ADMIN_PASSWORD` when the flag is not given).

`--end` is the end of the range, in nanoseconds since the epoch. It is
optional — without it the range ends now — but **a test that wants the same
bytes twice has to say it**, because the clock is the one thing the seed
does not fix.

## The files

| file | what it holds |
| --- | --- |
| `logs-NNN.json` | an OTLP logs request — `resourceLogs` → `scopeLogs` → `logRecords` |
| `metrics-NNN.json` | an OTLP metrics request — `resourceMetrics` → `scopeMetrics` → `metrics` |
| `manifest.json` | the counts per file and in total, the parameters, and the error burst's window |

The manifest is what makes the dataset assertable: a test reads the counts
from it instead of counting the records itself.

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

## What it exercises on the server side

- **The resource projection** — every service instance carries `service.*`,
  `host.*`, `container.*`, `cloud.*` and `process.*`, the well-known
  attributes the server types into `otel_service`, `otel_host`,
  `otel_container`, `otel_cloud` and `otel_process`.
- **The three attribute maps** — the text map, the number map
  (`http.status_code`, `process.pid`) and the dates that are not there yet.
- **The state machine's bones and its skin** — a fifth of the records carry
  `state`, `state_from`, `state_to` and `comment`, which the server lifts
  into their own columns.
- **All five metric kinds** — `gauge` (`queue.depth`, `process.memory.usage`),
  `sum` (`process.cpu.time`, monotonic and cumulative), `histogram`
  (`http.server.duration`), `exponentialHistogram` (`rpc.server.duration`) and
  `summary` (`http.server.request.duration`). The points carry their own
  attributes, so the metric→attribute path has something to project.
- **Time and severity filtering** — the records span the whole range, and one
  service fails hard inside the burst window the manifest names.
- **The trace columns** — a third of the records carry a 16-byte trace id and
  an 8-byte span id, base64 on the wire as OTLP wants them.

## The determinism

The generator is `rand.New(rand.NewSource(seed))` — a local generator, never
the package's own functions, which are seeded by the clock. The same seed
and the same parameters give byte-identical files; another seed gives other
bytes. The tests in `otel_test.go` check exactly that.
