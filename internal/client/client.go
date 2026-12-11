// Package client speaks the Sumimi API.
//
// **The standard library only.** The tool has to run on a machine that has
// nothing on it but the server and this binary: no toolchain, no modules to
// download, no runtime to install. That is the whole point — the machine
// being measured is usually a plain VPS.
//
// The client is also a **second implementation**: it speaks HTTP, not the
// server's types. A probe that shares code with the server cannot disagree
// with it, and a probe that cannot disagree cannot find anything.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// A client for one Sumimi server.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// New: a client for the server at the base URL.
//
// **Thirty seconds** — long enough for an ordinary request, short enough that
// a hung server does not hang the tool.
func New(base string) *Client {
	return NewWithTimeout(base, 30*time.Second)
}

// NewWithTimeout: a client with its own timeout.
//
// **A measurement needs a longer one.** A report over three years on a small
// box takes minutes — the SQLite backend answers a three-year summary in
// 24 seconds on a fast machine and in *over two minutes* on a CI runner. A
// timeout that cuts it off turns a slow answer into **no answer**, and the
// measurement would record a failure instead of a number.
func NewWithTimeout(base string, timeout time.Duration) *Client {
	return &Client{
		base: strings.TrimSuffix(base, "/"),
		http: &http.Client{
			Timeout: timeout,
			Transport: &http.Transport{
				MaxIdleConnsPerHost: 256,
				IdleConnTimeout:     90 * time.Second,
				// The payloads are small and the server does not need to
				// spend time compressing an answer we throw away.
				DisableCompression: true,
			},
		},
	}
}

// The URL of an endpoint on the server.
func (c *Client) URL(path string) string {
	return c.base + path
}

// The token, once there is one.
func (c *Client) Token() string { return c.token }

// RefusedError: the server answered, and the answer was no.
//
// **A refusal is a measurement, not a failure.** The engine ran out of its
// budget — the report did not fit — and that is one of the things the
// measurement is about: what the limit costs. The caller decides whether to
// record it or to stop.
type RefusedError struct {
	// The status the server answered with.
	Status int
	// The body it answered with — the reason, in the server's words.
	Body string
}

func (e *RefusedError) Error() string {
	return fmt.Sprintf("the report was refused: %d %s", e.Status, e.Body)
}

// Login: `POST /api/login` — the answer carries the token.
func (c *Client) Login(ctx context.Context, user, password string) error {
	body, err := json.Marshal(map[string]string{
		"username": user,
		"password": password,
	})
	if err != nil {
		return err
	}
	answer, status, err := c.do(ctx, http.MethodPost, "/api/login", body, "")
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("the login was refused: %d %s", status, answer)
	}
	var parsed struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return fmt.Errorf("the login answer is not JSON: %w", err)
	}
	if parsed.Token == "" {
		return fmt.Errorf("the login answer has no token: %s", answer)
	}
	c.token = parsed.Token
	return nil
}

// CreateWebsite: `POST /api/websites` — the answer carries the id.
//
// The load goes to a website of its own, so it does not pollute somebody
// else's numbers.
func (c *Client) CreateWebsite(ctx context.Context, name string) (string, error) {
	if c.token == "" {
		return "", fmt.Errorf("not logged in")
	}
	body, err := json.Marshal(map[string]string{"name": name})
	if err != nil {
		return "", err
	}
	answer, status, err := c.do(ctx, http.MethodPost, "/api/websites", body, c.token)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return "", fmt.Errorf("the website was not created: %d %s", status, answer)
	}
	var parsed struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return "", fmt.Errorf("the answer is not JSON: %w", err)
	}
	if parsed.ID == "" {
		return "", fmt.Errorf("the answer has no id: %s", answer)
	}
	return parsed.ID, nil
}

// Website: one site the server knows.
type Website struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Websites: `GET /api/websites` — the list, with their ids.
//
// The answer is a bare list on a current server and an object with a
// "websites" key on an older one; both are read, because the tool has to
// work against whatever version it is pointed at.
func (c *Client) Websites(ctx context.Context) ([]Website, error) {
	answer, status, err := c.do(ctx, http.MethodGet, "/api/websites", nil, c.token)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the websites were refused: %d %s", status, answer)
	}
	var list []Website
	if err := json.Unmarshal(answer, &list); err == nil {
		return list, nil
	}
	var wrapped struct {
		Websites []Website `json:"websites"`
	}
	if err := json.Unmarshal(answer, &wrapped); err != nil {
		return nil, fmt.Errorf("the answer is not JSON: %w", err)
	}
	return wrapped.Websites, nil
}

// Stats: `GET /api/websites/{id}/stats` — one report, and how long it took.
//
// The **first** call for a range is the slow one: the report cache is cold
// until the answer is written to it. So the caller wants the duration of the
// first call, not of a later one — and every range is asked for once.
//
// **The answer is read, not thrown away**: the numbers in it are the
// server's own account of the traffic, and the tool checks them against the
// traffic it sent.
func (c *Client) Stats(ctx context.Context, website string, startAt, endAt int64) (time.Duration, *Metrics, error) {
	path := fmt.Sprintf("/api/websites/%s/stats?startAt=%d&endAt=%d", website, startAt, endAt)
	started := time.Now()
	answer, status, err := c.do(ctx, http.MethodGet, path, nil, c.token)
	elapsed := time.Since(started)
	if err != nil {
		return elapsed, nil, err
	}
	if status != http.StatusOK {
		return elapsed, nil, &RefusedError{Status: status, Body: string(answer)}
	}
	var metrics Metrics
	if err := json.Unmarshal(answer, &metrics); err != nil {
		return elapsed, nil, fmt.Errorf("the report is not JSON: %w", err)
	}
	return elapsed, &metrics, nil
}

// A metric of the summary: the number, and the change against the period
// before it.
type Metric struct {
	Value  int64   `json:"value"`
	Change float64 `json:"change"`
}

// The summary's metrics.
//
// **The names are the server's**: `pageviews` is the number of events,
// `visitors` the number of visitors, and `views` the number of visits (the
// stretches of a visitor's activity).
type Metrics struct {
	Pageviews Metric `json:"pageviews"`
	Visitors  Metric `json:"visitors"`
	Views     Metric `json:"views"`
	Bounces   Metric `json:"bounces"`
}

// WaitForDrain: until the server has written everything it was given.
//
// **The write path is a queue.** The server takes a hit and hands it to its
// writer, and the writer puts it on the disk — so the moment the traffic
// stops, the events are still on their way. A report asked for at that
// moment counts what has been written, and the tool's own count would not
// match it — for no reason but the queue.
//
// So: the queue is watched until it is empty.
func (c *Client) WaitForDrain(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		heartbeat, err := c.Heartbeat(ctx)
		if err != nil {
			return err
		}
		if heartbeat.Queued == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the server still had %d events in its queue", heartbeat.Queued)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// The agreement between the server's numbers and the tool's.
//
// **This is what the second implementation is for.** The tool counts the
// requests it sent and the visits the server named; the server counts the
// events it wrote. The two have to say the same thing — and when they do
// not, one of them is wrong, and every number the tool reports is worth
// nothing until somebody finds out which.
type Agreement struct {
	// The page views the server counted.
	Pageviews int64 `json:"pageviews"`
	// The visitors the server counted.
	Visitors int64 `json:"visitors"`
	// The visits the server counted.
	Views int64 `json:"views"`
	// The requests the tool sent and the server took.
	Sent int64 `json:"sent"`
	// The requests whose answer never came — the ones that were in flight
	// when the clock ran out. The server may have stored them.
	InFlight int64 `json:"inFlight"`
	// The visitors the tool used.
	SentVisitors int64 `json:"sentVisitors"`
	// The visits the server named, as the tool saw them.
	SentVisits int64 `json:"sentVisits"`
	// Whether the two agree.
	OK bool `json:"ok"`
	// What does not add up, if anything does not.
	Problem string `json:"problem,omitempty"`
}

// Agree: the server's numbers against the tool's.
//
// **Every number has to match.** The page views are the requests the server
// took, the visitors are the ones the tool used, and the visits are the ones
// the server named — and the last one is the sharpest: the server counted
// the visits in the rows it wrote, and the tool counted the ids the server
// handed back while it was writing them.
func Agree(sent, inFlight, visitors, visits int64, metrics *Metrics) Agreement {
	agreement := Agreement{
		Pageviews:    metrics.Pageviews.Value,
		Visitors:     metrics.Visitors.Value,
		Views:        metrics.Views.Value,
		Sent:         sent,
		InFlight:     inFlight,
		SentVisitors: visitors,
		SentVisits:   visits,
	}
	switch {
	// **The requests whose answer never came are the margin.** The server
	// stored the hit and the client did not get to hear about it — the run
	// ended with requests in flight. So the server's count may be a little
	// above the tool's; it may never be below it.
	case metrics.Pageviews.Value < sent || metrics.Pageviews.Value > sent+inFlight:
		agreement.Problem = fmt.Sprintf(
			"the server counted %d page views, the tool sent %d requests",
			metrics.Pageviews.Value, sent)
	case metrics.Visitors.Value != visitors:
		agreement.Problem = fmt.Sprintf(
			"the server counted %d visitors, the tool used %d",
			metrics.Visitors.Value, visitors)
	case metrics.Views.Value != visits:
		agreement.Problem = fmt.Sprintf(
			"the server counted %d visits, the tool saw %d",
			metrics.Views.Value, visits)
	default:
		agreement.OK = true
	}
	return agreement
}

// PurgeCache: `DELETE /api/cache` — empty the report cache.
//
// **The cache is on disk, in the instance directory** ⇒ ⇒ ⇒ so it survives
// the server that filled it ⇒ ⇒ ⇒ ⇒ a second server on the same directory
// would answer from it ⇒ ⇒ ⇒ ⇒ and the answer would be the *first* server's
// ⇒ ⇒ ⇒ ⇒ which is exactly the number a measurement must not use ⇒ ⇒ ⇒ ⇒
func (c *Client) PurgeCache(ctx context.Context) error {
	answer, status, err := c.do(ctx, http.MethodDelete, "/api/cache", nil, c.token)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("the cache would not empty: %d %s", status, answer)
	}
	return nil
}

// Heartbeat: `GET /api/heartbeat` — what the server says about itself.
//
// This is the endpoint the reports are built on: it carries the server's
// counters, the server's own memory and the machine the server runs on.
func (c *Client) Heartbeat(ctx context.Context) (*Heartbeat, error) {
	answer, status, err := c.do(ctx, http.MethodGet, "/api/heartbeat", nil, "")
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("the heartbeat was refused: %d %s", status, answer)
	}
	var parsed Heartbeat
	if err := json.Unmarshal(answer, &parsed); err != nil {
		return nil, fmt.Errorf("the heartbeat is not JSON: %w", err)
	}
	return &parsed, nil
}

// One request. The status code is the answer; the body is only read when
// something went wrong.
func (c *Client) do(
	ctx context.Context,
	method string,
	path string,
	body []byte,
	token string,
) ([]byte, int, error) {
	request, err := http.NewRequestWithContext(ctx, method, c.URL(path), bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Content-Type", "application/json")
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	response, err := c.http.Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer response.Body.Close()
	answer, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, response.StatusCode, err
	}
	return answer, response.StatusCode, nil
}

// What the server says about itself.
//
// The fields are the ones the reports need: the counters, the memory and the
// machine. The ones that are not there are optional — the heartbeat grew over
// time, and an older server simply does not know some of them.
type Heartbeat struct {
	OK        bool   `json:"ok"`
	Version   string `json:"version"`
	Uptime    uint64 `json:"uptimeSeconds"`
	Queued    uint64 `json:"queued"`
	Dropped   uint64 `json:"dropped"`
	Websites  int64  `json:"websites"`
	Memory    int64  `json:"duckdbMemoryBytes"`
	Limit     string `json:"duckdbMemoryLimit"`
	LimitReal string `json:"duckdbMemoryLimitEffective"`
	Threads   int64  `json:"duckdbThreads"`
	Flushes   uint64 `json:"flushes"`
	FlushP50  uint64 `json:"flushP50Ms"`
	FlushP99  uint64 `json:"flushP99Ms"`
	FlushMax  uint64 `json:"flushMaxMs"`
	Database  int64  `json:"databaseSizeBytes"`

	// The gate.
	InflightRequests uint64 `json:"inflightRequests"`
	InflightBytes    uint64 `json:"inflightBytes"`
	RefusedRate      uint64 `json:"refusedRate"`
	RefusedInflight  uint64 `json:"refusedInflight"`
	RefusedBody      uint64 `json:"refusedBody"`
	AdmitRPS         uint64 `json:"admitRps"`

	// The process and the machine.
	RSSBytes     uint64   `json:"rssBytes"`
	PeakRSSBytes uint64   `json:"peakRssBytes"`
	Machine      *Machine `json:"machine"`
}

// The machine the server runs on.
type Machine struct {
	CPU      string `json:"cpu,omitempty"`
	Cores    uint32 `json:"cores,omitempty"`
	RAMBytes uint64 `json:"ramBytes,omitempty"`
	OS       string `json:"os,omitempty"`
	Arch     string `json:"arch,omitempty"`
}

// Payload: the body a collection request carries.
//
// The size matters as much as the rate: the write path's capacity is in
// **bytes a second**, not in rows a second — so a bigger body changes what a
// server can take.
//
// The body is built by hand rather than marshalled from a map, because the
// size has to be **exact**: the filler is exactly as long as it needs to be.
// A body that is 7 bytes bigger than it should be is a different
// measurement.
func Payload(website string, size int) []byte {
	return Payloads(website, []string{"/load"}, size)[0]
}

// Pages: a list of page paths, **all the same length**.
//
// The traffic visits more than one page: a site with one page is not a site,
// and the page is one of the columns the sort key makes cheaper (or not).
func Pages(count int) []string {
	if count < 1 {
		count = 1
	}
	out := make([]string, 0, count)
	for index := 0; index < count; index++ {
		out = append(out, fmt.Sprintf("/p/%d", index))
	}
	return out
}

// Payloads: the bodies for a list of pages — **all the same size**.
//
// The traffic visits more than one page (a site with one page is not a
// site), and the size has to be the same whichever page goes: the pages are
// the same length, so the filler is the same length too.
func Payloads(website string, pages []string, size int) [][]byte {
	if len(pages) == 0 {
		pages = []string{"/load"}
	}
	out := make([][]byte, 0, len(pages))
	for _, page := range pages {
		out = append(out, payload_for(website, page, size))
	}
	return out
}

// payload_for: the body for one page.
func payload_for(website string, page string, size int) []byte {
	const head = `{"website":"`
	const middle = `","payload":{"url":"`
	const tail = `","title":"Load","referrer":"https://news.ycombinator.com/"}`
	const filler = `,"filler":"`

	// The smallest body that still says everything.
	small := head + website + middle + page + tail + "}"
	if size <= len(small) {
		return []byte(small)
	}

	// The filler field's own name costs bytes, so there is a size below which
	// the body cannot be made exactly.
	exact := head + website + middle + page + tail + filler + `"}`
	if size < len(exact) {
		return []byte(small)
	}
	return []byte(head + website + middle + page + tail + filler + strings.Repeat("x", size-len(exact)) + `"}`)
}
