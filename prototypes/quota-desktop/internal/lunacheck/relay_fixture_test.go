package lunacheck

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"sync/atomic"
)

const relayFixtureLimit = 1 << 20

// probeRelayFixture keeps the upstream fixture grant and probe outside the
// child. Only the random loopback token is passed to the child process.
func probeRelayFixture(upstream, grant string, transport http.RoundTripper) (string, http.Handler, error) {
	if !loopbackProvider(upstream) || !validPlanToken(grant) {
		return "", nil, ErrUnverified
	}
	token := rand.Text()
	body, err := json.Marshal(struct {
		Model  string   `json:"model"`
		Input  string   `json:"input"`
		Stream bool     `json:"stream"`
		Store  bool     `json:"store"`
		Tools  []string `json:"tools"`
	}{Model: model, Input: probe, Stream: true, Tools: []string{}})
	if err != nil {
		return "", nil, ErrUnverified
	}
	client := noRedirectClient(transport)
	var used atomic.Bool
	relay := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Values("Authorization")
		if r.Method != http.MethodPost || r.RequestURI != "/v1/responses" || len(auth) != 1 ||
			subtle.ConstantTimeCompare([]byte(auth[0]), []byte("Bearer "+token)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if !used.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if _, err := io.Copy(io.Discard, http.MaxBytesReader(w, r.Body, relayFixtureLimit)); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, upstream+"/responses", bytes.NewReader(body))
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		req.Header.Set("Authorization", "Bearer "+grant)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		media, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		if resp.StatusCode != http.StatusOK || media != "text/event-stream" {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		payload, err := io.ReadAll(io.LimitReader(resp.Body, relayFixtureLimit+1))
		if err != nil || len(payload) > relayFixtureLimit {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write(payload)
	})
	return token, relay, nil
}
