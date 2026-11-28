package load

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The offered rate is **the thing being measured**: if the tool cannot offer
// the rate it says it offers, every number it produces is a lie.
func TestTheOfferedRateIsTheRate(t *testing.T) {
	var served atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	result := Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{"website":"x","payload":{"url":"/load"}}`)},
		Rate:        1000,
		Duration:    2 * time.Second,
		Connections: 8,
	})

	// Two seconds at a thousand a second: two thousand requests, give or take
	// the one that was in flight when the clock ran out.
	if result.Offered < 1500 || result.Offered > 2500 {
		t.Fatalf("offered %d requests in 2 s at 1000/s", result.Offered)
	}
	if result.Accepted+result.Other != result.Offered {
		t.Fatalf(
			"the counts do not add up: %d accepted, %d other, %d offered",
			result.Accepted, result.Other, result.Offered,
		)
	}
	if result.Accepted < 1500 {
		t.Fatalf("the server only took %d of %d", result.Accepted, result.Offered)
	}
	// The last request or two is still in flight when the clock runs out, so
	// the server may have seen a few fewer than the tool sent. A big
	// difference would mean the tool is counting what it never sent.
	if seen := served.Load(); seen < result.Offered-20 || seen > result.Offered {
		t.Fatalf("the server saw %d requests, the tool sent %d", seen, result.Offered)
	}
}

// A refusal is a refusal: the server says no (503) and the tool counts it as
// a refusal, not as an error.
func TestARefusalIsCountedAsARefusal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	result := Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{}`)},
		Rate:        500,
		Duration:    time.Second,
		Connections: 4,
	})

	if result.Refused == 0 {
		t.Fatalf("the server refused everything and the tool counted none: %+v", result)
	}
	if result.Accepted != 0 {
		t.Fatalf("the server refused everything and the tool counted %d accepted", result.Accepted)
	}
	// The request that was in flight when the clock ran out is not a
	// refusal: it is an error, and there may be a couple of them.
	if result.Other > 4 {
		t.Fatalf("a refusal is not an error: %+v", result)
	}
}

// The run ends when it is told to, and not a second later.
func TestTheRunStopsWhenItIsTold(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	started := time.Now()
	Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{}`)},
		Rate:        100,
		Duration:    500 * time.Millisecond,
		Connections: 2,
	})
	elapsed := time.Since(started)
	if elapsed > 3*time.Second {
		t.Fatalf("the run took %s, not half a second", elapsed)
	}
}

// The traffic has a shape: **one visitor per worker**, and the token comes
// back.
//
// This is the production path: the tracker keeps the token the server hands
// it and sends it back with the next hit — and that is what makes the rows
// of a visit share one start. Without it the traffic is a stream of hits
// with no visits in it at all.
func TestTheTrafficHasVisitorsAndCarriesTheToken(t *testing.T) {
	var lock sync.Mutex
	addresses := map[string]int{}
	withToken := map[string]int{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		address := r.Header.Get("X-Forwarded-For")
		lock.Lock()
		addresses[address]++
		if r.Header.Get("x-sumimi-cache") != "" {
			withToken[address]++
		}
		lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"cache":"the-token","sessionId":"the-visitor","visitId":"the-visit-%s"}`, address)
	}))
	defer server.Close()

	result := Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{}`)},
		Rate:        200,
		Duration:    time.Second,
		Connections: 4,
		Token:       true,
	})

	// Four workers ⇒ four visitors ⇒ four addresses.
	if len(addresses) != 4 {
		t.Fatalf("the traffic had %d visitors, not 4: %v", len(addresses), addresses)
	}
	if result.Visitors != 4 {
		t.Fatalf("the tool counted %d visitors, not 4", result.Visitors)
	}
	// The visits the server named: one per visitor.
	if result.Visits != 4 {
		t.Fatalf("the tool saw %d visits, not 4", result.Visits)
	}
	// **The token comes back.** Every hit but the first of a visitor carries
	// it — so a visitor that sent more than one hit must have sent the token
	// with the second one.
	total, carried := 0, 0
	for address, seen := range addresses {
		total += seen
		carried += withToken[address]
		if seen > 1 && withToken[address] == 0 {
			t.Fatalf("the visitor %s sent %d hits and never carried the token", address, seen)
		}
	}
	if carried < total-4 {
		t.Fatalf("only %d of %d hits carried the token", carried, total)
	}
}

// Without the token the client sends none.
//
// **A token it was never given would be a token the server cannot read** —
// and the server would then treat the hit as a hit with no session, which is
// the thing this flag is about.
func TestWithoutTheTokenNoneIsSent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-sumimi-cache") != "" {
			t.Errorf("the client sent a token it was never given")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"cache":"the-token","sessionId":"the-visitor","visitId":"the-visit"}`))
	}))
	defer server.Close()

	result := Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{}`)},
		Rate:        200,
		Duration:    time.Second,
		Connections: 2,
		Token:       false,
	})
	if result.Accepted == 0 {
		t.Fatalf("the server took nothing: %+v", result)
	}
}

// A site has more visitors than it has visitors at once.
//
// The pool is bigger than the connections, and the visitors take turns on
// them — so the traffic has the shape of a site and not the shape of a
// benchmark.
func TestTheVisitorsTakeTurnsOnTheConnections(t *testing.T) {
	var lock sync.Mutex
	addresses := map[string]int{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lock.Lock()
		addresses[r.Header.Get("X-Forwarded-For")]++
		lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"cache":"the-token","sessionId":"the-visitor","visitId":"the-visit"}`))
	}))
	defer server.Close()

	result := Run(context.Background(), server.Client(), Options{
		URL:         server.URL,
		Payloads:    [][]byte{[]byte(`{}`)},
		Rate:        200,
		Duration:    time.Second,
		Connections: 2,
		Visitors:    8,
		Token:       true,
	})

	if len(addresses) != 8 {
		t.Fatalf("the traffic had %d visitors, not 8: %v", len(addresses), addresses)
	}
	if result.Visitors != 8 {
		t.Fatalf("the tool counted %d visitors, not 8", result.Visitors)
	}
}

// The traffic visits more than one page — **a site with one page is not a
// site**.
func TestTheTrafficVisitsMoreThanOnePage(t *testing.T) {
	var lock sync.Mutex
	bodies := map[string]int{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, r.ContentLength)
		r.Body.Read(body)
		lock.Lock()
		bodies[string(body)]++
		lock.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"cache":"the-token","sessionId":"the-visitor","visitId":"the-visit"}`))
	}))
	defer server.Close()

	Run(context.Background(), server.Client(), Options{
		URL:      server.URL,
		Payloads: [][]byte{[]byte(`{"a":1}`), []byte(`{"b":2}`)},
		Rate:     200,
		Duration: time.Second,
		Connections: 1,
	})

	if len(bodies) != 2 {
		t.Fatalf("the traffic sent %d different bodies, not 2: %v", len(bodies), bodies)
	}
}
