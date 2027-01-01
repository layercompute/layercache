package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/layercache/layercache/internal/attest"
	"github.com/layercache/layercache/internal/remote"
)

func receiptLookupArgs(fixtures ...receiptFixture) []string {
	args := []string{"receipt", "lookup"}
	for _, f := range fixtures {
		args = append(args, "--expect", f.expected, "--trust", f.pin)
	}
	return args
}

func serveReceiptLookups(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.Header.Get("Authorization") != "Bearer fixture" ||
			!strings.HasPrefix(r.URL.Path, "/v8/artifacts/lc-receipt-v1-") {
			t.Error("unexpected request or grant")
			w.WriteHeader(403)
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	t.Setenv("TURBO_API", server.URL)
	t.Setenv("TURBO_TOKEN", "fixture")
	t.Setenv("TURBO_TEAM", "example/team")
}

func TestReceiptLookupBatch(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	var fixtures []receiptFixture
	var keys []string
	for i := range 8 {
		f := signedReceipt(t, receiptTask(fmt.Sprintf("test-%d", i)), now, now.Add(time.Minute))
		fixtures = append(fixtures, f)
		keys = append(keys, f.key)
	}

	// No response can complete until every distinct first GET is in flight.
	// Force the first requested task to need a second slot.
	allStarted := make(chan struct{})
	var requests atomic.Int32
	var hits [8]atomic.Int32
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		for i, f := range fixtures {
			if !strings.HasPrefix(r.URL.Path, "/v8/artifacts/lc-receipt-v1-"+f.key+"-") {
				continue
			}
			n := hits[i].Add(1)
			if n == 1 && requests.Add(1) == 8 {
				close(allStarted)
			}
			select {
			case <-allStarted:
			case <-r.Context().Done():
				return
			}
			if i == 0 && n == 1 {
				w.WriteHeader(404)
				return
			}
			w.Write(f.data)
			return
		}
		t.Error("unknown task")
		w.WriteHeader(403)
	})
	var out bytes.Buffer
	want := `{"verified":true,"keys":["` + strings.Join(keys, `","`) + `"]}` + "\n"
	if err := Run(t.Context(), receiptLookupArgs(fixtures...), &out, io.Discard); err != nil || out.String() != want || hits[0].Load() != 2 {
		t.Fatalf("batch lookup: %v, stdout=%s, first task GETs=%d", err, out.String(), hits[0].Load())
	}
}

func TestReceiptLookupRejectsInvalidBatchBeforeGET(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	makeFixture := func(task attest.Task) receiptFixture {
		return signedReceipt(t, task, now, now.Add(time.Minute))
	}
	a, b := makeFixture(receiptTask("a")), makeFixture(receiptTask("b"))
	otherProject := receiptTask("c")
	otherProject.Project = "another/team"
	otherRepository := receiptTask("c")
	otherRepository.Repository = "example/other"
	duplicate := receiptTask("a")
	duplicate.Command = []string{"different"}
	tooMany := []receiptFixture{a, b}
	for i := range 7 {
		tooMany = append(tooMany, makeFixture(receiptTask(fmt.Sprint(i))))
	}
	badPin := makeFixture(receiptTask("bad"))
	pin, err := os.ReadFile(badPin.pin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(badPin.pin, bytes.Replace(pin, []byte(`"publicKey":"`), []byte(`"publicKey":"!`), 1), 0600); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(404)
	})
	for name, args := range map[string][]string{
		"empty set":           receiptLookupArgs(),
		"missing trust":       append(receiptLookupArgs(a), "--expect", b.expected),
		"extra trust":         append(receiptLookupArgs(a), "--trust", b.pin),
		"empty file":          append(receiptLookupArgs(a), "--expect", "", "--trust", b.pin),
		"wrong pin":           append(receiptLookupArgs(a), "--expect", b.expected, "--trust", a.pin),
		"bad key":             receiptLookupArgs(a, badPin),
		"wrong project":       receiptLookupArgs(a, makeFixture(otherProject)),
		"other repository":    receiptLookupArgs(a, makeFixture(otherRepository)),
		"duplicate key":       receiptLookupArgs(a, a),
		"duplicate task":      receiptLookupArgs(a, makeFixture(duplicate)),
		"too many":            receiptLookupArgs(tooMany...),
		"zero age":            append(receiptLookupArgs(a, b), "--max-age", "0"),
		"excess age":          append(receiptLookupArgs(a, b), "--max-age", "61m"),
		"invalid expectation": append(receiptLookupArgs(a), "--expect", b.pin, "--trust", b.pin),
	} {
		var out bytes.Buffer
		err := Run(t.Context(), args, &out, io.Discard)
		if err == nil || ExitCode(err) != 1 || errors.Is(err, remote.ErrMiss) || out.Len() != 0 || calls.Load() != 0 {
			t.Errorf("%s: %v, stdout=%s, GETs=%d", name, err, out.String(), calls.Load())
		}
	}
}

func TestReceiptLookupFreshnessAfterAllReads(t *testing.T) {
	start := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	expiry := start.Add(time.Second)
	a := signedReceipt(t, receiptTask("a"), start, expiry)
	b := signedReceipt(t, receiptTask("b"), start, start.Add(time.Minute))
	var reads atomic.Int32
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		if strings.Contains(r.URL.Path, a.key) {
			w.Write(a.data)
		} else {
			w.Write(b.data)
		}
	})
	for _, at := range []time.Time{expiry.Add(-time.Nanosecond), expiry} {
		reads.Store(0)
		samples := 0
		now := func() time.Time {
			samples++
			if samples == 1 {
				return start
			}
			if reads.Load() != 2 {
				t.Error("sampled verification time before both GETs")
			}
			return at
		}
		var out bytes.Buffer
		err := lookupReceipts(t.Context(), []string{a.expected, b.expected}, []string{a.pin, b.pin}, time.Minute, false, &out, now)
		if samples != 2 || (err == nil) != at.Before(expiry) || (out.Len() > 0) != (err == nil) || errors.Is(err, remote.ErrMiss) {
			t.Errorf("at %v: %v, samples=%d stdout=%s", at, err, samples, out.String())
		}
	}
	var out bytes.Buffer
	err := lookupReceipts(t.Context(), []string{a.expected, b.expected}, []string{a.pin, b.pin}, time.Minute, true, &out, func() time.Time { return expiry })
	want := fmt.Sprintf(`{"observations":[{"key":%q,"status":"unavailable"},{"key":%q,"status":"verified","ageMs":1000}]}`, a.key, b.key)
	if err != nil || out.String() != want+"\n" {
		t.Fatalf("at expiry: %v, stdout=%s", err, out.String())
	}
}

func TestReceiptLookupMissRequiresValidSiblings(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	a := signedReceipt(t, receiptTask("missing"), now, now.Add(time.Minute))
	b := signedReceipt(t, receiptTask("b"), now, now.Add(time.Minute))
	untrusted := signedReceipt(t, receiptTask("b"), now, now.Add(time.Minute))
	stale := signedReceipt(t, receiptTask("stale"), now.Add(-15*time.Minute), now.Add(time.Minute))
	for _, tc := range []struct {
		name    string
		sibling receiptFixture
		status  int
		data    []byte
		exit    int
	}{
		{"verified", b, 200, b.data, 3},
		{"missing", b, 404, nil, 3},
		{"forbidden", b, 403, nil, 1},
		{"unavailable", b, 503, nil, 1},
		{"malformed", b, 200, []byte(`{"passed":true}`), 1},
		{"empty", b, 200, nil, 1},
		{"oversized", b, 200, append(slices.Clone(b.data), bytes.Repeat([]byte(" "), attest.MaxBytes)...), 1},
		{"untrusted", b, 200, untrusted.data, 1},
		{"stale", stale, 200, stale.data, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var siblingReads atomic.Int32
			serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
				if strings.Contains(r.URL.Path, a.key) {
					w.WriteHeader(404)
					return
				}
				siblingReads.Add(1)
				w.WriteHeader(tc.status)
				w.Write(tc.data)
			})
			var out bytes.Buffer
			err := Run(t.Context(), receiptLookupArgs(a, tc.sibling), &out, io.Discard)
			if err == nil || ExitCode(err) != tc.exit || errors.Is(err, remote.ErrMiss) != (tc.exit == 3) || out.Len() != 0 {
				t.Fatalf("got %v, exit %d, stdout=%s", err, ExitCode(err), out.String())
			}
			if tc.status != 404 && siblingReads.Load() != 1 {
				t.Fatalf("looked past a non-404: %d GETs", siblingReads.Load())
			}
		})
	}
}

func TestReceiptLookupCanceledBatch(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	a := signedReceipt(t, receiptTask("a"), now, now.Add(time.Minute))
	b := signedReceipt(t, receiptTask("b"), now, now.Add(time.Minute))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		cancel()
		<-r.Context().Done()
	})
	var out bytes.Buffer
	err := Run(ctx, receiptLookupArgs(a, b), &out, io.Discard)
	if !errors.Is(err, context.Canceled) || ExitCode(err) != 1 || out.Len() != 0 {
		t.Fatalf("got %v, stdout=%s", err, out.String())
	}
	err = Run(ctx, append(receiptLookupArgs(a, b), "--observe"), &out, io.Discard)
	if !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Fatalf("canceled observation: %v, stdout=%s", err, out.String())
	}
}

func TestReceiptLookupObserve(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	a := signedReceipt(t, receiptTask("a"), now, now.Add(time.Minute))
	b := signedReceipt(t, receiptTask("b"), now, now.Add(time.Minute))
	c := signedReceipt(t, receiptTask("c"), now, now.Add(time.Minute))
	d := signedReceipt(t, receiptTask("d"), now, now.Add(time.Minute))
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, a.key):
			w.Write(a.data)
		case strings.Contains(r.URL.Path, b.key):
			w.WriteHeader(404)
		case strings.Contains(r.URL.Path, c.key):
			w.WriteHeader(503)
		default:
			w.Write(a.data) // valid signature for a different task
		}
	})
	var out bytes.Buffer
	args := append(receiptLookupArgs(b, c, a, d), "--observe")
	if err := Run(t.Context(), args, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Observations []struct {
			Key    string `json:"key"`
			Status string `json:"status"`
			Age    *int64 `json:"ageMs"`
		} `json:"observations"`
	}
	dec := json.NewDecoder(bytes.NewReader(out.Bytes()))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil || len(report.Observations) != 4 {
		t.Fatalf("unexpected report: %v %s", err, out.String())
	}
	for i, want := range []string{"miss", "unavailable", "verified", "unavailable"} {
		row := report.Observations[i]
		if row.Status != want || row.Key != []string{b.key, c.key, a.key, d.key}[i] ||
			(row.Age != nil) != (want == "verified") || (row.Age != nil && (*row.Age < 0 || *row.Age >= 60000)) {
			t.Errorf("unexpected row %d: %s", i, out.String())
		}
	}
	out.Reset()
	if err := Run(t.Context(), append(receiptLookupArgs(b), "--observe"), &out, io.Discard); err != nil ||
		out.String() != fmt.Sprintf("{\"observations\":[{\"key\":%q,\"status\":\"miss\"}]}\n", b.key) {
		t.Fatalf("single miss: %v %s", err, out.String())
	}
	out.Reset()
	if err := Run(t.Context(), append(receiptLookupArgs(a, a), "--observe"), &out, io.Discard); err == nil || out.Len() != 0 {
		t.Fatalf("duplicate task gave a report: %v %s", err, out.String())
	}
}

func TestReceiptLookupObserveDegradedMiss(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	a := signedReceipt(t, receiptTask("degraded"), now, now.Add(time.Minute))
	b := signedReceipt(t, receiptTask("absent"), now, now.Add(time.Minute))
	var reads atomic.Int32
	serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, a.key) && reads.Add(1) == 1 {
			w.Header().Set("X-LayerCache-Degraded", "remote-read-failed")
		}
		w.WriteHeader(http.StatusNotFound)
	})
	var out bytes.Buffer
	args := receiptLookupArgs(a, b)
	err := Run(t.Context(), args, &out, io.Discard)
	if ExitCode(err) != 3 || out.Len() != 0 || reads.Load() != 2 {
		t.Fatalf("strict lookup: %v, stdout=%s, reads=%d", err, out.String(), reads.Load())
	}
	reads.Store(0)
	err = Run(t.Context(), append(args, "--observe"), &out, io.Discard)
	want := fmt.Sprintf(`{"observations":[{"key":%q,"status":"unavailable"},{"key":%q,"status":"miss"}]}`, a.key, b.key)
	if err != nil || out.String() != want+"\n" || reads.Load() != 1 {
		t.Fatalf("observation: %v, stdout=%s, reads=%d", err, out.String(), reads.Load())
	}
}

func TestReceiptLookupSingleDegradedSlots(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := signedReceipt(t, receiptTask("leased"), now, now.Add(time.Minute))
	for _, tc := range []struct {
		name         string
		degradedRead int32
		olderHit     bool
		wantError    string
	}{
		{"plain absence", 0, false, "remote cache miss"},
		{"degraded newest", 1, false, "degraded receipt lookup"},
		{"degraded oldest", 2, false, "degraded receipt lookup"},
		{"verified fallback", 1, true, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var reads atomic.Int32
			serveReceiptLookups(t, func(w http.ResponseWriter, r *http.Request) {
				n := reads.Add(1)
				if n == 2 && tc.olderHit {
					w.Write(f.data)
					return
				}
				if n == tc.degradedRead {
					w.Header().Set("X-LayerCache-Degraded", "")
				}
				w.WriteHeader(http.StatusNotFound)
			})
			var out bytes.Buffer
			err := Run(t.Context(), receiptLookupArgs(f), &out, io.Discard)
			if reads.Load() != 2 {
				t.Fatalf("got %d slot reads", reads.Load())
			}
			if tc.olderHit {
				if err != nil || out.String() != fmt.Sprintf(`{"key":%q,"verified":true}`, f.key)+"\n" {
					t.Fatalf("fallback: %v, stdout=%s", err, out.String())
				}
			} else if err == nil || err.Error() != tc.wantError || ExitCode(err) != 1 || out.Len() != 0 {
				t.Fatalf("got %v, stdout=%s", err, out.String())
			}
		})
	}
}
