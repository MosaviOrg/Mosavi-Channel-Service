package switchboard

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// *apicontext.ApiContext must satisfy traceCarrier - loggerFor relies on a duck typing assertion to get
// the trace ID. If ApiContext renames the method, the assertion fails silently and degrades to log.WithContext (which cannot get
// the TraceId, because it is a field rather than ctx.Value), so outbound logs silently lose the trace field. Locked down here at compile time.
var _ traceCarrier = (*apicontext.ApiContext)(nil)

func TestActionOf(t *testing.T) {
	cases := []struct {
		name    string
		payload string
		want    string
	}{
		{"business wire structure", `{"action":"updateMetadata","data":{"metadata":{}}}`, "updateMetadata"},
		{"action in last position", `{"data":{},"action":"transferOwner"}`, "transferOwner"},
		{"missing action field", `{"data":{}}`, "unknown"},
		{"action is empty string", `{"action":"","data":{}}`, "unknown"},
		{"invalid JSON", `{oops`, "unknown"},
		{"empty payload", ``, "unknown"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := actionOf([]byte(tc.payload)); got != tc.want {
				t.Errorf("actionOf(%q) = %q, want %q", tc.payload, got, tc.want)
			}
		})
	}
}

func TestSummarizePubkeys(t *testing.T) {
	const (
		pkA = "aaaaaaaabbbbbbbb" // 16 characters, longer than logPubkeyPrefixLen
		pkB = "ccccccccdddddddd"
		pkC = "eeeeeeeeffffffff"
		pkD = "1111111122222222"
	)
	cases := []struct {
		name    string
		pubkeys []string
		want    string
	}{
		{"empty audience", nil, "-"},
		{"shorter than prefix length is not truncated", []string{"abc"}, "abc"},
		{"single one truncated to 8 characters", []string{pkA}, "aaaaaaaa"},
		{"exactly 3 without count", []string{pkA, pkB, pkC}, "aaaaaaaa,cccccccc,eeeeeeee"},
		{"more than 3 ends with +N", []string{pkA, pkB, pkC, pkD}, "aaaaaaaa,cccccccc,eeeeeeee+1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := summarizePubkeys(tc.pubkeys); got != tc.want {
				t.Errorf("summarizePubkeys(%v) = %q, want %q", tc.pubkeys, got, tc.want)
			}
		})
	}
}

// TestSummarizePubkeysLargeAudience: channel-wide broadcast scenario; a single log line should not grow linearly with the audience.
func TestSummarizePubkeysLargeAudience(t *testing.T) {
	pubkeys := make([]string, 5000)
	for i := range pubkeys {
		pubkeys[i] = "0123456789abcdef0123456789abcdef"
	}
	got := summarizePubkeys(pubkeys)
	if len(got) > 64 {
		t.Errorf("summary length %d for a 5000-person audience exceeds the expected upper bound (should be fixed length): %q", len(got), got)
	}
	if want := "01234567,01234567,01234567+4997"; got != want {
		t.Errorf("summarizePubkeys(5000 people) = %q, want %q", got, want)
	}
}
