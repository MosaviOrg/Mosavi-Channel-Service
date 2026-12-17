package controller

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	httpserver "github.com/MosaviOrg/Mosavi-Channel-Service/internal/server/http"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	"github.com/MosaviOrg/Mosavi-Go-Common/channelwatch"
)

type watchSource struct {
	mu  sync.Mutex
	ids []string
	err error
}

func (s *watchSource) Channels(context.Context, string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ids...), s.err
}
func (s *watchSource) set(ids []string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids = ids
	s.err = err
}

func TestChannelWatchRealHTTPContract(t *testing.T) {
	source := &watchSource{ids: []string{"channel-b", "channel-a", "channel-a"}}
	m := subscription.New(source, subscription.Config{Reconcile: time.Hour, Freshness: time.Second})
	engine := httpserver.Create(model.Env{Basic: model.Basic{Env: "test"}})
	RegisterChannelSubscription(ChannelSubscription{Manager: m, Route: engine.Group("/internal/v1")})
	srv := httptest.NewServer(engine)
	defer srv.Close()
	defer func() {
		if err := m.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	pk := strings.Repeat("a", 64)
	req, _ := http.NewRequest(http.MethodPost, srv.URL+channelwatch.Path, strings.NewReader(`{"pubkey":"`+pk+`","subId":"channel-agg-1"}`))
	req.Header.Set("Accept-Encoding", "gzip")
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Encoding") != "" || resp.Header.Get("Content-Type") != channelwatch.ContentType {
		t.Fatalf("headers %d %v", resp.StatusCode, resp.Header)
	}
	scan := bufio.NewScanner(resp.Body)
	read := func(first bool) channelwatch.Record {
		t.Helper()
		if !scan.Scan() {
			t.Fatalf("stream stopped: %v", scan.Err())
		}
		r, e := channelwatch.Decode(scan.Bytes(), "channel-agg-1", first)
		if e != nil {
			t.Fatal(e)
		}
		// Shared contract check: channels must be the same set as the #p of the frame (CLOSE corresponds to []).
		if e := r.Data.CheckChannels(); e != nil {
			t.Fatalf("%s: %v", scan.Bytes(), e)
		}
		return r
	}
	ready := read(true)
	if string(ready.Data.Frame) != `["REQ","channel-agg-1",{"kinds":[4001,5],"#p":["channel-a","channel-b"],"limit":0}]` {
		t.Fatal(string(ready.Data.Frame))
	}
	source.set(nil, nil)
	m.AfterCommit(subscription.Change{Pubkeys: []string{pk}})
	if got := read(false); string(got.Data.Frame) != `["CLOSE","channel-agg-1"]` {
		t.Fatal(string(got.Data.Frame))
	}
	source.set([]string{"channel-c"}, nil)
	m.AfterCommit(subscription.Change{Pubkeys: []string{pk}})
	if got := read(false); !strings.Contains(string(got.Data.Frame), "channel-c") {
		t.Fatal(got)
	}
	// A query failure does not end the stream immediately: keep the old state and retry; only after exceeding the freshness budget (1 second here) send a retryable end.
	failedAt := time.Now()
	source.set(nil, errors.New("database unavailable"))
	m.AfterCommit(subscription.Change{Pubkeys: []string{pk}})
	got := read(false)
	if got.Data.Type != channelwatch.End || got.Data.Reason != channelwatch.ReasonSourceUnavailable || got.Data.Permanent {
		t.Fatal(got)
	}
	if time.Since(failedAt) < 500*time.Millisecond {
		t.Fatal("stream ended before the freshness budget")
	}
}

// The set of an established stream exceeds the single-line limit: do not truncate, end after sending capacity_exceeded.
func TestChannelWatchCapacityExceededEnds(t *testing.T) {
	source := &watchSource{ids: []string{"small"}}
	m := subscription.New(source, subscription.Config{Reconcile: time.Hour})
	defer func() {
		if err := m.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	srv := httptest.NewServer(ChannelSubscription{Manager: m})
	defer srv.Close()
	pk := strings.Repeat("a", 64)
	resp, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"pubkey":"`+pk+`","subId":"channel-agg-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
	}()
	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 4096), channelwatch.MaxRecordBytes)
	if !scan.Scan() {
		t.Fatalf("ready missing: %v", scan.Err())
	}
	huge := make([]string, 8000)
	for i := range huge {
		huge[i] = fmt.Sprintf("%064d", i)
	}
	source.set(huge, nil)
	m.AfterCommit(subscription.Change{Pubkeys: []string{pk}})
	if !scan.Scan() {
		t.Fatalf("end missing: %v", scan.Err())
	}
	r, err := channelwatch.Decode(scan.Bytes(), "channel-agg-1", false)
	if err != nil || r.Data.Type != channelwatch.End || r.Data.Reason != channelwatch.ReasonCapacityExceeded || !r.Data.Permanent {
		t.Fatalf("record %+v err %v", r, err)
	}
	// Over the limit on the first frame: return 422 before the response (the gateway does not retry).
	resp2, err := http.Post(srv.URL, "application/json", strings.NewReader(`{"pubkey":"`+strings.Repeat("b", 64)+`","subId":"channel-agg-1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := resp2.Body.Close(); err != nil {
		t.Error(err)
	}
	if resp2.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("status %d", resp2.StatusCode)
	}
}

func TestChannelWatchInvalidAndFailure(t *testing.T) {
	source := &watchSource{err: errors.New("db down")}
	m := subscription.New(source, subscription.Config{})
	defer func() {
		if err := m.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	h := ChannelSubscription{Manager: m}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{}`, 400}, {`{"pubkey":"` + strings.Repeat("a", 64) + `","subId":"channel-agg-1"}`, 503},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", channelwatch.Path, strings.NewReader(tc.body)))
		if w.Code != tc.status {
			t.Fatalf("status %d body %s", w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), `"type":"ready"`) {
			t.Fatal("failure became empty subscription")
		}
		if !strings.Contains(w.Body.String(), `"data":{}`) {
			t.Fatalf("error body not in the shared envelope: %s", w.Body.String())
		}
	}
}
