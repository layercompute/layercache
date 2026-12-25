package portal

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/layercache/layercache/internal/attest"
)

func TestPortalCheckAttestationsAreOptIn(t *testing.T) {
	q := newPortalQA(t)
	send := func(host, path string, want int) {
		t.Helper()
		req := httptest.NewRequest("POST", "https://"+host+path, nil)
		w := httptest.NewRecorder()
		q.p.ServeHTTP(w, req)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
	}
	const host = "cloud.example"
	send(host, attest.ObservePath, 404)
	q.p.RegisterCheckAttestations(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	for _, path := range []string{attest.ObservePath, attest.ResolvePath, attest.LookupPath} {
		send(host, path, 204)
		send("other.example", path, 403)
	}
	send(host, "/v1/attestations/unknown", 404)
}
