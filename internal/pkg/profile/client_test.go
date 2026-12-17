package profile

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
)

// newTestClient builds a Client pointing at an httptest server.
func newTestClient(baseURL string) *Client {
	return NewClient(model.Env{InternalConfig: model.InternalConfig{MossAPIBaseUrl: baseURL}})
}

// TestResolveNames_HappyPath: hits return a name; misses / empty names are not included.
func TestResolveNames_HappyPath(t *testing.T) {
	var gotBody map[string][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != defaultProfilesPath {
			t.Errorf("path got=%s want=%s", r.URL.Path, defaultProfilesPath)
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &gotBody)
		// Return the Mosavi-Api-Service envelope: pubkey-1 has a name, pubkey-3 has an empty name, pubkey-2 is a miss (omitted).
		_, _ = w.Write([]byte(`{"code":0,"msg":"success","data":{"profiles":[` +
			`{"pubkey":"pk1","name":"Alice"},` +
			`{"pubkey":"pk3","name":""}` +
			`]}}`))
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	got := c.ResolveNames(context.Background(), []string{"pk1", "pk2", "pk3"})

	if got["pk1"] != "Alice" {
		t.Errorf("pk1 got=%q want=Alice", got["pk1"])
	}
	if _, ok := got["pk2"]; ok {
		t.Errorf("pk2 is a miss and should not be included, got=%q", got["pk2"])
	}
	if _, ok := got["pk3"]; ok {
		t.Errorf("pk3 has an empty name and should not be included, got=%q", got["pk3"])
	}
	// The request body pubkeys should be deduplicated and passed through.
	if len(gotBody["pubkeys"]) != 3 {
		t.Errorf("request pubkeys got=%v want 3 items", gotBody["pubkeys"])
	}
}

// TestResolveNames_Unconfigured: empty BaseUrl -> returns an empty map, no request sent.
func TestResolveNames_Unconfigured(t *testing.T) {
	c := newTestClient("")
	if c.Enabled() {
		t.Fatal("empty BaseUrl should not be Enabled")
	}
	got := c.ResolveNames(context.Background(), []string{"pk1"})
	if len(got) != 0 {
		t.Errorf("not configured should return an empty map, got=%v", got)
	}
}

// TestResolveNames_Non200: non-200 -> best-effort returns an empty map (no error returned).
func TestResolveNames_Non200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	got := c.ResolveNames(context.Background(), []string{"pk1"})
	if len(got) != 0 {
		t.Errorf("non-200 should return an empty map, got=%v", got)
	}
}

// TestResolveNames_EmptyInput: empty input / all-empty pubkeys -> no request sent, returns an empty map.
func TestResolveNames_EmptyInput(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		_, _ = w.Write([]byte(`{"code":0,"msg":"ok","data":{"profiles":[]}}`))
	}))
	defer srv.Close()

	c := newTestClient(srv.URL)
	if got := c.ResolveNames(context.Background(), nil); len(got) != 0 {
		t.Errorf("nil input should return an empty map, got=%v", got)
	}
	if got := c.ResolveNames(context.Background(), []string{"", ""}); len(got) != 0 {
		t.Errorf("all-empty pubkeys should return an empty map, got=%v", got)
	}
	if called {
		t.Error("no request should be sent when there is no valid pubkey")
	}
}

// TestDedupNonEmpty: removes empty values, deduplicates, preserves order.
func TestDedupNonEmpty(t *testing.T) {
	got := dedupNonEmpty([]string{"a", "", "b", "a", "c", ""})
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("len got=%v want=%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("idx %d got=%s want=%s", i, got[i], want[i])
		}
	}
}
