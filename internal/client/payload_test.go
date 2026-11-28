package client

import (
	"encoding/json"
	"testing"
)

// The body must be JSON — **the server refuses a body it cannot read**, and
// the tool would then measure a server that answers "400" to everything.
func TestTheBodyIsJSON(t *testing.T) {
	for _, size := range []int{0, 200, 1000} {
		for _, page := range Pages(3) {
			body := Payloads("the-website", []string{page}, size)[0]
			var parsed map[string]any
			if err := json.Unmarshal(body, &parsed); err != nil {
				t.Fatalf("the body is not JSON (%d bytes): %s", len(body), body)
			}
			payload, ok := parsed["payload"].(map[string]any)
			if !ok {
				t.Fatalf("the body has no payload: %s", body)
			}
			if payload["url"] != page {
				t.Fatalf("the body says the wrong page: %s", body)
			}
		}
	}
}
