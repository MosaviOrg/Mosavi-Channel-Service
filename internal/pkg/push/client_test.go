package push

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
)

// A non-200 answer becomes an error with the status code and body size, never the body text.
func TestPostErrorCarriesNoBody(t *testing.T) {
	const echoed = "echo of pubkey 5f1e2d3c4b5a69788f9e0d1c2b3a49586f7e8d9c0b1a2938475665748392a1b0 and content"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(echoed))
	}))
	defer srv.Close()

	c := NewClient(model.Env{InternalConfig: model.InternalConfig{PushServerBaseUrl: srv.URL, PushServerPath: "/push"}})
	err := c.SendMessage(context.Background(), "sender", MessageBody{ChatID: "c1"})
	if err == nil {
		t.Fatal("expected an error for HTTP 502")
	}
	if strings.Contains(err.Error(), "echo") || strings.Contains(err.Error(), "5f1e2d3c") {
		t.Errorf("error carries the response body: %v", err)
	}
	want := "push: server returned status 502 (" + strconv.Itoa(len(echoed)) + " bytes body)"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err.Error(), want)
	}
}
