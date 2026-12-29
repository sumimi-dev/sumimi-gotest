# sumimi-gotest

The measuring instrument for [Sumimi](https://github.com/sumimi-dev/sumimi) — a
**load generator**, a **probe**, and the hand that fetches the **real data**
the measurements run on, written in Go.

* **One static file, no dependencies.** It runs on the machine being measured,
  or on another one over the network, with nothing installed but the server and
  this binary. The standard library only: no modules to download, no runtime to
  install, no toolchain on the target.
* **It reports the machine.** Every report says which machine was measured —
  not which machine measured. A number without its machine is not a
  measurement.

## The six commands

```bash
# What does the server say about itself?
sumimi-gotest probe --host 127.0.0.1 --port 3000

# Send traffic at a rate, and count what came back.
sumimi-gotest load --host 127.0.0.1 --port 3000 --rate 20000 --seconds 20

# The matrix: a rate curve, written as a report.
sumimi-gotest sweep --host 127.0.0.1 --port 3000 \
    --rates 5000,10000,20000,40000 --seconds 20 --out report.md

# The trade between the engines, on the same history.
sumimi-gotest axes --binary ./sumimi --backends duckdb,sqlite --days 1095

# The real data, fetched and opened.
sumimi-gotest corpus --version v1 --out corpus

# The telemetry: a dataset, sent and read back.
sumimi-gotest otel gen --out dataset --seed 20260101 --services 6 --requests 4000
sumimi-gotest otel bench --dir dataset --url http://127.0.0.1:3000 --token TOKEN
```

The password comes from `SUMIMI_ADMIN_PASSWORD` when `--password` is not
given. The corpus key comes from `SUMIMI_CORPUS_KEY` when `--key` is not
given.

## The corpus

**The measurements want a real history.** A synthetic one does not have the
shape of the data a real site produces, and the numbers it gives are not the
numbers a real one gives.

**The corpus is a real one** — a umami (v2.20.2) PostgreSQL snapshot,
converted to the sumimi shape and published on the release of this repo:
[corpus-v1](https://github.com/sumimi-dev/sumimi-gotest/releases/tag/corpus-v1).

| | |
| --- | --- |
| the sites | 8 |
| the rows | 7,344,377 |
| the span | 2023-03-09 → 2026-11-27 |
| the bytes | 162,896,126 |
| the shape | the sumimi schema v20 — 59 columns |

**The ciphertext is public; the key is not.** The container is AES-256-GCM
with the key derived through HKDF-SHA256, and the master key lives in the
`sumimi-dev/corpus` repo and in the Actions secret of the repo that runs
the measurement. The manifest travels in the clear, so the shape of the data
is readable by anybody.

**The tool does the fetching** — download, open, unpack, and check every
file against the manifest (the bytes and the hash):

```bash
export SUMIMI_CORPUS_KEY="<the secret>"
sumimi-gotest corpus --version v1 --out corpus
```

**Two ways to fetch** — the browser's download URL first, the API's asset
endpoint second; they are different machines, and a network that cannot
reach one can still reach the other. `--base` points the tool somewhere else
entirely (a mirror, a local server).

## The telemetry

**The OpenTelemetry path needs data too** — the receivers (`POST /v1/logs`,
`POST /v1/metrics`, `POST /v1/traces`) and the reads. The dataset is
**synthetic and made on demand**: it holds no real traffic, so it needs no
key and no release asset, and the seed on the command line makes it
reproducible byte for byte.

It is shaped like a real fleet — a gateway, an api, a worker, a search
service, a frontend — and every service instance carries the well-known
attributes (`host.*`, `container.*`, `cloud.*`, `process.*`, `service.*`) the
server types into columns of their own. The metrics cover all five kinds the
server knows, and one service fails hard inside a named window, so a filter
on the time and the severity has something to find. The traces are the real
thing too: a request is a tree of spans, a call is a client span and a server
span, and the log records hang on the spans they happened in.

See [`internal/otel/README.md`](internal/otel/README.md).

## The traffic has a shape

**Every worker is one browser**: one address, one visitor, one visit. The
client keeps the token the server hands it and sends it back with the next
hit — which is what the real tracker does, and what makes the rows of a visit
share one start. Without the token (`--token=false`) every hit starts a visit
of its own, and the traffic has no shape at all.

## The check

The tool counts the requests it sent; the server counts the events it wrote.
**The two have to say the same thing** — the page views are the requests the
server took, the visitors are the ones the tool used, and the visits are the
ids the server handed back while it was writing.

This is what the second implementation is for. When the two do not agree, the
report says so, and the measurement is not a measurement until somebody finds
out which of the two is wrong.

```markdown
| the rate offered | page views: the server / the tool | visitors | visits | the check |
| ---: | ---: | ---: | ---: | --- |
| 2 000 | 6 000 / 6 000 | 16 / 16 | 16 / 16 | they agree |
```

## Why Go, and not Rust

The probe is deliberately a **second implementation**: it speaks HTTP, not the
server's types. A client that shares code with the server cannot disagree with
it — and a client that cannot disagree cannot find anything. When the server
renames a field or changes a format, a Rust client built on the server's own
models would follow it silently; this one does not.

It is also the language that can be **sent anywhere**: `go build` produces a
static binary for every target in seconds, with no cross-compiler and no
Docker. The machine being measured is usually a plain VPS with no toolchain
on it.

The one thing Go gives up — the garbage collector — is turned off during a
run, because a collection pause would disturb the offered rate, and the
offered rate is the thing being measured.

## What the numbers mean

| the number | what it is |
| --- | --- |
| the rate offered | what the tool asked for, in requests a second |
| the rate achieved | what it actually managed — if the two differ, the machine was too busy |
| accepted | the server took it (`200`) |
| refused | the server said no (`503`) — the admission gate |
| the server's peak | the **high-water mark** of the server's resident set |

The peak is the number that matters for a memory budget: it is the exact
high-water mark from `/proc`, the same number the memory budgets are asserted
against. The server reports it itself (`/api/heartbeat`), so the tool does not
need to run on the same machine as the server.

**The peak only goes up.** So the `sweep` starts a **fresh** server for every
point of the curve when it is given a `--binary`; without one it measures a
running server and says so in the report.

## The report

```markdown
# The measurement — 2026-11-08 14:03 UTC

**The machine that was measured**: Intel Xeon 6975P-C · 2 cores · 7.3 GB · linux
**The machine that measured it**: Apple M5 · 8 cores · 16 GB · darwin
**The server**: Sumimi 0.4.0

| the rate offered | sent | accepted | refused | the rate achieved | the server's peak |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 5 000 | 100 000 | 100 000 | 0 | 5 000 | 84 MB |
| 20 000 | 400 000 | 390 000 | 10 000 | 19 998 | 253 MB |
```

`--json` writes the same thing for a machine to read.

## Building it

```bash
go build ./cmd/sumimi-gotest
go test ./...
```

The release workflow builds the six platforms — macOS, Linux and Windows, each
in arm64 and x64 — and attaches them to the release.

**Go 1.27** — the tool is built with the latest release of the 1.27 line
(1.27.5), because the standard library is where the corpus container comes
from (`crypto/hkdf` arrived in 1.24) and because a version that has left
support is a version with no security fixes.

## Licence

Apache-2.0, the same as Sumimi.
