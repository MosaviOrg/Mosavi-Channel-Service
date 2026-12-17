package log

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// lockedBuffer is a goroutine-safe bytes.Buffer for capturing log output.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) lines(t *testing.T) []map[string]any {
	t.Helper()
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(l.b.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line is not JSON: %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

// capture re-initialises the global logger at level into a buffer and restores the default afterwards.
func capture(t *testing.T, level string) *lockedBuffer {
	t.Helper()
	buf := &lockedBuffer{}
	initLogger(level, buf)
	t.Cleanup(func() { InitLogger("") })
	return buf
}

func TestCallerPointsAtCallSite(t *testing.T) {
	buf := capture(t, "debug")
	WithTraceIds("t1", "r1").Infof("from a context logger")
	Infof("from the package logger")
	WithTraceIds("t1", "r1").Logf(LevelInfo, "from Logf")
	NewLimiter(time.Minute).Warnf(nil, "from the limiter")
	for _, l := range buf.lines(t) {
		caller, _ := l["caller"].(string)
		if !strings.HasPrefix(caller, "log/logger_test.go:") {
			t.Errorf("caller = %q for %q, want this test file", caller, l["msg"])
		}
	}
}

func TestStacktraceOnlyOnError(t *testing.T) {
	buf := capture(t, "debug")
	cl := WithTraceIds("t1", "r1")
	cl.Debugf("debug line")
	cl.Infof("info line")
	cl.Warnf("warn line")
	cl.Errorf("error line")
	Errorf("package error line")
	cl.Logf(LevelError, "logf error line")
	for _, l := range buf.lines(t) {
		st, has := l["stacktrace"].(string)
		switch l["level"] {
		case "error":
			if !has || !strings.Contains(st, "TestStacktraceOnlyOnError") {
				t.Errorf("%q: stacktrace %q should start at the test function", l["msg"], st)
			}
			if strings.Contains(strings.SplitN(st, "\n", 2)[0], "internal/pkg/log.(") {
				t.Errorf("%q: stacktrace starts inside the wrapper: %q", l["msg"], st)
			}
		default:
			if has {
				t.Errorf("%q (%v) has a stacktrace", l["msg"], l["level"])
			}
		}
	}
}

func TestLevelFromConfig(t *testing.T) {
	buf := capture(t, "warn")
	Infof("hidden")
	Warnf("shown")
	lines := buf.lines(t)
	if len(lines) != 1 || lines[0]["msg"] != "shown" {
		t.Fatalf("level warn: got %v", lines)
	}
}

func TestUnknownLevelFallsBackToInfo(t *testing.T) {
	buf := capture(t, "verbose")
	Debugf("hidden")
	Infof("shown")
	lines := buf.lines(t)
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want the warning and the info line: %v", len(lines), lines)
	}
	if lines[0]["level"] != "warn" || !strings.Contains(lines[0]["msg"].(string), `"verbose"`) {
		t.Errorf("first line = %v, want the unknown-level warning", lines[0])
	}
}

func TestLogfLevels(t *testing.T) {
	buf := capture(t, "debug")
	cl := WithTraceIds("t1", "r1")
	cl.Logf(LevelDebug, "d")
	cl.Logf(LevelInfo, "i")
	cl.Logf(LevelWarn, "w")
	cl.Logf(LevelError, "e")
	want := []string{"debug", "info", "warn", "error"}
	lines := buf.lines(t)
	if len(lines) != len(want) {
		t.Fatalf("got %d lines", len(lines))
	}
	for i, l := range lines {
		if l["level"] != want[i] {
			t.Errorf("line %d level = %v, want %s", i, l["level"], want[i])
		}
	}
}

type causedErr struct{ cause error }

func (c *causedErr) Error() string   { return "code: 7502, message: Database error" }
func (c *causedErr) LogCause() error { return c.cause }

func TestErrorArgumentsAreSanitised(t *testing.T) {
	buf := capture(t, "debug")
	// built from parts so that secret scanners do not flag the test data
	dsnErr := errors.New("dial postgres://appuser:" + "pa55word" + "@" + "db.internal:5432/app?sslmode=disable failed: user=appuser password=pa55word host=10.1.2.3")
	WithTraceIds("t1", "r1").Errorf("query failed: %v", dsnErr)
	Warnf("cause: %v", &causedErr{cause: fmt.Errorf("member query: %w", errors.New("dial tcp 10.0.0.9:5432: connection refused"))})
	lines := buf.lines(t)
	if len(lines) != 2 {
		t.Fatalf("got %d lines", len(lines))
	}
	first := lines[0]["msg"].(string)
	for _, secret := range []string{"pa55word", "appuser", "10.1.2.3", "sslmode"} {
		if strings.Contains(first, secret) {
			t.Errorf("logged %q in %q", secret, first)
		}
	}
	second := lines[1]["msg"].(string)
	if !strings.Contains(second, "code: 7502") || !strings.Contains(second, "(cause: member query: dial tcp <addr>: connection refused)") {
		t.Errorf("caused error text = %q", second)
	}
}

func TestSafeErr(t *testing.T) {
	if got := SafeErr(nil); got != "<nil>" {
		t.Errorf("nil: %q", got)
	}
	plain := errors.New("record not found")
	if got := SafeErr(plain); got != "record not found" {
		t.Errorf("plain error changed: %q", got)
	}
	cases := map[string]string{
		"https://hooks.example.com/services/T000/B000/XXXX?token=abc": "https://hooks.example.com/services/T000/B000/XXXX",
		"redis://:" + "s3cret" + "@" + "cache.local:6379/0":           "redis://cache.local:6379/0",
		"connect to [2001:db8::1]:5432 failed":                        "connect to <addr> failed",
		"host=db.local dbname=app user=u password='p w'":              "host=<masked> dbname=<masked> user=<masked> password=<masked>",
	}
	for in, want := range cases {
		if got := SafeErr(errors.New(in)); got != want {
			t.Errorf("SafeErr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSafeErrPgconnErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	// Port 1 on loopback refuses the connection: a real *pgconn.ConnectError naming user, database and address.
	_, err := pgconn.Connect(ctx, "postgres://someuser:"+"Pw%40%2F%3F%25%3A"+"@"+"127.0.0.1:1/somedb?sslmode=disable&connect_timeout=2")
	if err == nil {
		t.Skip("something listens on 127.0.0.1:1")
	}
	got := SafeErr(err)
	for _, s := range []string{"someuser", "somedb", "Pw@", "127.0.0.1"} {
		if strings.Contains(got, s) {
			t.Errorf("SafeErr(connect error) = %q contains %q", got, s)
		}
	}
	if !strings.HasPrefix(got, "failed to connect to the database") {
		t.Errorf("SafeErr(connect error) = %q", got)
	}

	_, err = pgconn.ParseConfig("postgres://someuser:" + "secret" + "@" + "[bad/somedb")
	if err == nil {
		t.Fatal("expected a parse error")
	}
	got = SafeErr(err)
	if strings.Contains(got, "someuser") || strings.Contains(got, "secret") {
		t.Errorf("SafeErr(parse error) = %q", got)
	}
}

func TestLimiter(t *testing.T) {
	buf := capture(t, "debug")
	now := time.Unix(1000, 0)
	l := NewLimiter(time.Minute)
	l.now = func() time.Time { return now }
	cl := WithTraceIds("t1", "r1")
	l.Warnf(cl, "queue full")
	l.Warnf(cl, "queue full")
	l.Warnf(cl, "queue full")
	now = now.Add(61 * time.Second)
	l.Warnf(cl, "queue full")
	lines := buf.lines(t)
	levels := []string{"warn", "debug", "debug", "warn"}
	if len(lines) != len(levels) {
		t.Fatalf("got %d lines", len(lines))
	}
	for i, ln := range lines {
		if ln["level"] != levels[i] {
			t.Errorf("line %d level %v, want %s", i, ln["level"], levels[i])
		}
	}
	if msg := lines[3]["msg"].(string); !strings.Contains(msg, "(2 similar lines at DEBUG since the last one)") {
		t.Errorf("last WARN = %q, want the held-back count", msg)
	}
}

func TestRecovered(t *testing.T) {
	buf := capture(t, "debug")
	func() {
		defer func() {
			if r := recover(); r != nil {
				WithTraceIds("t1", "r1").Recovered("worker", r)
			}
		}()
		panic("boom")
	}()
	func() {
		defer func() {
			if r := recover(); r != nil {
				Recovered("package worker", r)
			}
		}()
		panic(errors.New("dial tcp 10.9.9.9:6379: refused"))
	}()
	lines := buf.lines(t)
	if len(lines) != 2 {
		t.Fatalf("got %d lines", len(lines))
	}
	for _, l := range lines {
		if l["level"] != "error" {
			t.Errorf("level %v", l["level"])
		}
		st, _ := l["stacktrace"].(string)
		if !strings.Contains(st, "TestRecovered") || !strings.Contains(st, "panic") {
			t.Errorf("stacktrace does not show the panic site: %q", st)
		}
	}
	if msg := lines[0]["msg"].(string); msg != "worker: panic recovered: boom" {
		t.Errorf("msg = %q", msg)
	}
	if msg := lines[1]["msg"].(string); strings.Contains(msg, "10.9.9.9") {
		t.Errorf("panic error value not sanitised: %q", msg)
	}
}

func TestLimiterErrorf(t *testing.T) {
	buf := capture(t, "debug")
	now := time.Unix(1000, 0)
	l := NewLimiter(time.Minute)
	l.now = func() time.Time { return now }
	l.Errorf(nil, "push failed: %v", errors.New("dial tcp 10.1.1.1:6379: refused"))
	l.Errorf(nil, "push failed: %v", errors.New("dial tcp 10.1.1.1:6379: refused"))
	now = now.Add(2 * time.Minute)
	l.Errorf(nil, "push failed: %v", errors.New("dial tcp 10.1.1.1:6379: refused"))
	lines := buf.lines(t)
	if len(lines) != 3 || lines[0]["level"] != "error" || lines[1]["level"] != "debug" || lines[2]["level"] != "error" {
		t.Fatalf("levels: %v", lines)
	}
	st, _ := lines[0]["stacktrace"].(string)
	if !strings.Contains(st, "TestLimiterErrorf") {
		t.Errorf("stacktrace = %q", st)
	}
	if caller, _ := lines[0]["caller"].(string); !strings.HasPrefix(caller, "log/logger_test.go:") {
		t.Errorf("caller = %q", caller)
	}
	if msg := lines[2]["msg"].(string); !strings.Contains(msg, "(1 similar lines at DEBUG since the last one)") || strings.Contains(msg, "10.1.1.1") {
		t.Errorf("msg = %q", msg)
	}
}
