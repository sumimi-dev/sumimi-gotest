package otel

// The HTTP facts of a request — **the things a real service puts on the wire
// and records** ⇒ ⇒.
//
// ⇒ ⇒ **The route is the template and the path is the truth** ⇒ ⇒ — the
// route says what the request was for, and the path says what the customer
// actually asked for ⇒ ⇒ ⇒ — because a dashboard groups by the route and a
// log line has to name the thing that was asked for ⇒ ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **The customer is the client at the edge only** ⇒ ⇒ — the storefront
// is talked to by a browser, and everything below it is talked to by the
// service above ⇒ ⇒ ⇒ — so the address and the agent change as the request
// goes down ⇒ ⇒ ⇒ ⇒.
import (
	"fmt"
	"strconv"
)

// The browsers the customers come with.
//
// ⇒ ⇒ **They are the ones a shop sees** ⇒ ⇒ — a desktop, a laptop, a phone
// and the monitoring client ⇒ ⇒ ⇒ — and a customer's browser does not change
// from one request to the next ⇒ ⇒ ⇒ ⇒.
var userAgents = []string{
	"Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Mozilla/5.0 (X11; Linux x86_64; rv:133.0) Gecko/20100101 Firefox/133.0",
	"Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1",
	"Mozilla/5.0 (Linux; Android 15; Pixel 9) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36",
}

// The words the customers search for.
//
// ⇒ ⇒ **They are short and ordinary** ⇒ ⇒ — the things a shop sells ⇒ ⇒ ⇒.
var searchWords = []string{
	"shoes", "jacket", "lamp", "mug", "keyboard", "teddy", "bike", "book", "sofa", "kettle",
}

// concretePath: **the path the customer asked for** — the route's template
// with its placeholders filled in.
//
// ⇒ ⇒ **The placeholders are the customer's own** ⇒ ⇒ — the product is the
// one this customer is looking at, and the stock is the one this order is
// about ⇒ ⇒ ⇒ — so the same request always has the same path ⇒ ⇒ ⇒ ⇒.
func concretePath(route route, out *request) string {
	path := route.path
	if path == "" {
		path = "/"
	}
	path = replaceAll(path, "{id}", strconv.Itoa(100+int(hashOf(out.user, "path")%9000)))
	path = replaceAll(path, "{sku}", fmt.Sprintf("SKU-%04d", int(hashOf(out.user, out.order, "sku")%9999)))
	return path
}

// The paths that take a query — **the ones that ask for something** ⇒ ⇒ —
// a listing, a search, a basket ⇒ ⇒ ⇒.
var pathsWithQuery = []string{
	"/",
	"/products",
	"/cart",
	"/api/v1/products",
	"/api/v1/search",
	"/api/v1/search/facets",
}

// queryOf: **the query string of a request**, when there is one.
//
// ⇒ ⇒ **Only a read that asks for something carries one** ⇒ ⇒ — a search, a
// listing, a page of results ⇒ ⇒ ⇒ — and the words are the customer's ⇒
// ⇒ ⇒ — so the same customer searches for the same thing all day ⇒ ⇒ ⇒ ⇒.
func queryOf(route route, out *request) string {
	if route.method != "GET" {
		return ""
	}
	asked := false
	for _, path := range pathsWithQuery {
		if path == route.path {
			asked = true
			break
		}
	}
	if !asked {
		return ""
	}
	word := searchWords[int(hashOf(out.user, "word")%uint64(len(searchWords)))]
	page := 1 + int(hashOf(out.user, route.path, "page")%4)
	return "q=" + word + "&page=" + strconv.Itoa(page)
}

// requestTargetOf: **the target of the request** — the path, and the query
// after it when there is one.
//
// ⇒ ⇒ **The question mark is there** ⇒ ⇒ — because the target is the one
// line of the request, and the query is part of it ⇒ ⇒ ⇒.
func requestTargetOf(path, query string) string {
	if query == "" {
		return path
	}
	return path + "?" + query
}

// clientAddressOf: **the address the request came from**.
//
// ⇒ ⇒ **The customer is a person on the internet** ⇒ ⇒ — the address is
// out of the documentation range, because this dataset holds nobody's real
// address ⇒ ⇒ ⇒ — and it does not change from one request to the next ⇒
// ⇒ ⇒ ⇒.
//
// ⇒ ⇒ **A service below the edge is another address** ⇒ ⇒ — one inside the
// network of the shop ⇒ ⇒ ⇒ — so the reader can tell the edge from the
// inside ⇒ ⇒ ⇒ ⇒.
func clientAddressOf(hop *hop, out *request, services []serviceTemplate) string {
	if hop.parent < 0 {
		return "203.0.113." + strconv.Itoa(1+int(hashOf(out.user, "address")%254))
	}
	caller := serviceByName(services, out.hops[hop.parent].service)
	return fmt.Sprintf("10.0.%d.%d", int(hashOf(caller.name, "net")%16), 1+int(hashOf(caller.name, "address")%254))
}

// userAgentOf: **the agent that made the request**.
//
// ⇒ ⇒ **The customer has a browser** ⇒ ⇒ — and the browser is the same one
// all day ⇒ ⇒ ⇒ — and everything below the edge is another service, which
// sends its own name and no browser at all ⇒ ⇒ ⇒ ⇒.
func userAgentOf(hop *hop, out *request, services []serviceTemplate) string {
	if hop.parent < 0 {
		return userAgents[int(hashOf(out.user, "agent")%uint64(len(userAgents)))]
	}
	caller := serviceByName(services, out.hops[hop.parent].service)
	return caller.process.runtime + "-http-client/1.1"
}

// protocolVersionOf: **the version of the protocol the request came in on**.
//
// ⇒ ⇒ **The edge speaks HTTP/2** ⇒ ⇒ — the browser and the gateway do ⇒
// ⇒ ⇒ — and the inside speaks HTTP/1.1, because that is what the service
// clients speak ⇒ ⇒ ⇒ ⇒.
func protocolVersionOf(hop *hop, services []serviceTemplate) string {
	service := serviceByName(services, hop.service)
	switch service.name {
	case "web-frontend", "edge-gateway":
		return "2"
	default:
		return "1.1"
	}
}
