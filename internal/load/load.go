// Package load generates traffic against a running server.
//
// A **pacer** decides when each request is due; **workers** send them. The
// schedule is computed from the start — request *i* is due at
// `start + i/rate` — so the offered rate does not drift and does not depend
// on how fast the workers happen to be.
//
// **The traffic has a shape.** Every worker is one browser: one address, one
// visitor, one visit. The client keeps the token the server hands it and
// sends it back with the next hit — that is the production path, and it is
// what makes the rows of a visit share one start.
//
// **The garbage collector is turned off** for the run. A collection pause
// would disturb the pacing, and the offered rate is the thing being measured.
// The client is a separate process: its own memory does not matter.
package load

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// The heap the tool is allowed before the collector steps in.
const memoryLimit = 64 << 20

// The user agent the traffic claims.
//
// **A browser's**, not Go's: a crawler is dropped at the door (the way Umami
// drops it), and then the server's count and the tool's count would not
// agree — and not because the server is wrong.
const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"

// The address of one visitor.
//
// **The server takes the first value of `x-forwarded-for`** ⇒ ⇒ so this is
// the address the server sees ⇒ ⇒ and the visitor is derived from it ⇒ ⇒
// two addresses are two visitors.
//
// The range is private (`10/8`): the traffic is invented, and a real address
// would be a real address.
func addressOf(number int64) string {
	return "10." + strconv.FormatInt((number>>16)&0xff, 10) + "." +
		strconv.FormatInt((number>>8)&0xff, 10) + "." +
		strconv.FormatInt(number&0xff, 10)
}

// What to do.
type Options struct {
	// The URL every request goes to.
	URL string
	// The bodies of the requests — one per page.
	//
	// **They are all the same size**: the write path's capacity is in bytes
	// a second, so a body that is seven bytes bigger is a different
	// measurement.
	Payloads [][]byte
	// The rate to offer, in requests a second. Zero means "as fast as it can".
	Rate int
	// How long to run.
	Duration time.Duration
	// How many connections to spread the requests over.
	//
	// **One visitor per connection.** A browser sends one request at a time,
	// so the number of visitors in flight is the number of connections — and
	// a run with fewer visitors than connections would put several browsers
	// on one address, which is not what a site has.
	Connections int
	// Whether the client sends the session token back.
	//
	// **This is the production path.** The tracker keeps the token the server
	// hands it and sends it back with the next hit; that is how the server
	// knows the hit belongs to the visit that is already open — and how the
	// rows of a visit end up sharing one start. Without it every hit starts
	// a visit of its own, and the traffic has no shape.
	Token bool
	// How many visitors the traffic has. Zero means "one per connection".
	//
	// **A site has more visitors than it has concurrent visitors.** A
	// connection is a browser: it is busy with one visitor at a time, and
	// the visitors take turns on it. So the pool is bigger than the
	// connections, and each connection walks its share of it.
	Visitors int
}

// What happened.
type Result struct {
	// How many requests were sent.
	Offered int64 `json:"offered"`
	// How many the server took (200).
	Accepted int64 `json:"accepted"`
	// How many the server refused (503 — the admission gate said no).
	Refused int64 `json:"refused"`
	// How many went wrong in any other way.
	Other int64 `json:"other"`
	// How long it took.
	Seconds float64 `json:"seconds"`
	// The rate that was actually achieved, in requests a second.
	Achieved float64 `json:"achieved"`
	// How many visitors the traffic had.
	Visitors int64 `json:"visitors"`
	// How many visits the server told the tool about.
	//
	// **The server's own ids**, counted as they came back: the tool does not
	// work them out, it only remembers how many different ones it saw.
	Visits int64 `json:"visits"`
	// A few of the errors, so a broken run is not a silent one.
	Errors []string `json:"errors,omitempty"`
}

// Run the load.
func Run(ctx context.Context, httpClient *http.Client, options Options) Result {
	// The collector stays out of the way of the schedule — **but not
	// entirely**. Turning it off altogether lets the garbage pile up: a
	// hundred thousand requests make hundreds of megabytes of it, and the
	// tool then steals the memory and the CPU from the very server it is
	// measuring. On a 512 MB box it was killed by the OOM reaper (and the
	// numbers it produced belonged to a machine that was half busy).
	//
	// So: a soft memory limit instead of a stopped collector. The heap
	// stays bounded, the pauses stay rare, and the schedule stays honest.
	previousLimit := debug.SetMemoryLimit(memoryLimit)
	defer debug.SetMemoryLimit(previousLimit)
	previousPercent := debug.SetGCPercent(400)
	defer debug.SetGCPercent(previousPercent)

	if options.Connections < 1 {
		options.Connections = 1
	}
	if options.Duration <= 0 {
		options.Duration = time.Second
	}

	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, options.Duration)
	defer cancel()

	// The tickets: the due time of every request, in order.
	tickets := make(chan time.Time, options.Connections*8+1024)

	// The visitors: **the pool the traffic is drawn from**.
	visitors := options.Visitors
	if visitors < 1 {
		visitors = options.Connections
	}
	// The bodies: one is a site with one page, which is not a site.
	payloads := options.Payloads
	if len(payloads) == 0 {
		payloads = [][]byte{[]byte(`{}`)}
	}

	var offered, accepted, refused, other atomic.Int64
	var failures []string
	var failuresLock sync.Mutex

	// The visits the server named, and the visitors the traffic had.
	//
	// **They are counted per worker** ⇒ ⇒ no lock on the hot path ⇒ ⇒ and
	// merged at the end. The pools do not overlap: every visitor belongs to
	// exactly one worker.
	visits := make([]map[string]struct{}, options.Connections)
	seen := make([]map[string]struct{}, options.Connections)

	var workers sync.WaitGroup
	for worker := 0; worker < options.Connections; worker++ {
		workers.Add(1)
		go func(worker int) {
			defer workers.Done()
			visits[worker] = map[string]struct{}{}
			seen[worker] = map[string]struct{}{}
			// This worker's visitors: **a stride through the pool**, so every
			// visitor belongs to exactly one worker ⇒ ⇒ and the token of a
			// visitor needs no lock.
			var mine []visitor
			for number := int64(worker); number < int64(visitors); number += int64(options.Connections) {
				mine = append(mine, visitor{address: addressOf(number)})
			}
			if len(mine) == 0 {
				mine = append(mine, visitor{address: addressOf(int64(worker))})
			}
			current := 0
			page := 0
			var answer bytes.Buffer
			sent := false
			for due := range tickets {
				if !due.IsZero() {
					if delay := time.Until(due); delay > 0 {
						time.Sleep(delay)
					}
				}
				offered.Add(1)
				if !sent {
					sent = true
				}
				// The visitor: **the next one in this worker's share** — the
				// visitors take turns on the connection.
				v := &mine[current]
				current = (current + 1) % len(mine)
				seen[worker][v.address] = struct{}{}
				// The page: the traffic visits more than one.
				payload := payloads[page]
				page = (page + 1) % len(payloads)
				status, err := send(ctx, httpClient, options.URL, payload, v, options.Token, &answer)
				switch {
				case err != nil:
					other.Add(1)
					failuresLock.Lock()
					if len(failures) < 10 {
						failures = append(failures, err.Error())
					}
					failuresLock.Unlock()
				case status == http.StatusOK:
					accepted.Add(1)
					// The token the server hands back is the session: the
					// next hit of this visitor sends it, and the server
					// then knows the hit belongs to the visit that is
					// already open.
					if options.Token {
						if token := cacheOf(answer.Bytes()); token != "" {
							v.token = token
						}
					}
					if id := visitOf(answer.Bytes()); id != "" {
						visits[worker][id] = struct{}{}
					}
				case status == http.StatusServiceUnavailable:
					refused.Add(1)
				default:
					other.Add(1)
					failuresLock.Lock()
					if len(failures) < 10 {
						failures = append(failures, fmt.Sprintf(
							"the server said %d: %s", status, string(answer.Bytes())))
					}
					failuresLock.Unlock()
				}
			}
		}(worker)
	}

	// The pacer closes the tickets when it is done: no more tickets, so the
	// workers finish.
	pace(ctx, options, tickets)
	workers.Wait()

	seconds := time.Since(started).Seconds()
	sent := offered.Load()
	result := Result{
		Offered:  sent,
		Accepted: accepted.Load(),
		Refused:  refused.Load(),
		Other:    other.Load(),
		Seconds:  seconds,
	}
	for _, named := range visits {
		result.Visits += int64(len(named))
	}
	for _, used := range seen {
		result.Visitors += int64(len(used))
	}
	if seconds > 0 {
		result.Achieved = float64(sent) / seconds
	}
	result.Errors = failures
	return result
}

// The pacer: hand out the tickets, one per request, at the right moment.
//
// One timer, reused: a timer per ticket would allocate a hundred thousand
// times a second.
func pace(ctx context.Context, options Options, tickets chan<- time.Time) {
	defer close(tickets)

	started := time.Now()
	if options.Rate <= 0 {
		// As fast as it can: every ticket is due immediately.
		for {
			select {
			case <-ctx.Done():
				return
			case tickets <- time.Time{}:
			}
		}
	}

	interval := time.Duration(float64(time.Second) / float64(options.Rate))
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()

	for index := 0; ; index++ {
		due := started.Add(time.Duration(index) * interval)
		if delay := time.Until(due); delay > 0 {
			timer.Reset(delay)
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
		}
		select {
		case <-ctx.Done():
			return
		case tickets <- due:
		}
	}
}

// A visitor: the address the server sees, and the token it handed back.
type visitor struct {
	// The address the server sees.
	address string
	// The token the server handed back, carried with the next hit.
	token string
}

// One request.
func send(
	ctx context.Context,
	httpClient *http.Client,
	url string,
	payload []byte,
	v *visitor,
	token bool,
	answer *bytes.Buffer,
) (int, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("User-Agent", userAgent)
	request.Header.Set("X-Forwarded-For", v.address)
	if token && v.token != "" {
		request.Header.Set("x-sumimi-cache", v.token)
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return 0, err
	}
	// **The answer is read**, not thrown away: the token in it is the
	// session. The buffer is the worker's own, so the run does not make a
	// hundred thousand little allocations.
	answer.Reset()
	if _, err := io.Copy(answer, io.LimitReader(response.Body, 64<<10)); err != nil {
		response.Body.Close()
		return 0, err
	}
	response.Body.Close()
	return response.StatusCode, nil
}

// The token out of the server's answer.
//
// **The answer is small and known**: `{"cache":"…","sessionId":"…","visitId":"…"}`.
// So the token is found by looking for its name — no JSON parser, and
// nothing is allocated for the rest of the answer.
func cacheOf(answer []byte) string {
	return fieldOf(answer, `"cache":"`)
}

// The visit id out of the server's answer.
func visitOf(answer []byte) string {
	return fieldOf(answer, `"visitId":"`)
}

// fieldOf: the value of a string field, by its name.
func fieldOf(answer []byte, name string) string {
	index := bytes.Index(answer, []byte(name))
	if index < 0 {
		return ""
	}
	rest := answer[index+len(name):]
	end := bytes.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return string(rest[:end])
}
