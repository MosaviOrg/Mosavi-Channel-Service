package infra

import (
	"bytes"
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	commonlog "github.com/MosaviOrg/Mosavi-Go-Common/log"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// syncBuffer captures log output from several goroutines.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// captureLogs sends the global logger to a buffer for the test (debug level) and restores the default afterwards.
func captureLogs(t *testing.T) *syncBuffer {
	t.Helper()
	buf := &syncBuffer{}
	if err := commonlog.Init(commonlog.WithLevelString("debug"), commonlog.WithOutput(buf), commonlog.WithCallerSkip(2)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.InitLogger("") })
	return buf
}

const trickyPassword = "p@ss/w?rd%41:x"

func testDBConfig() model.Env {
	return model.Env{DBConfig: model.DBConfig{
		Host: "127.0.0.1", Port: "1", User: "chan_user", Password: trickyPassword,
		Database: "chan_db", Schema: "mosavi_channel", SSLMode: "disable", TimeZone: "Asia/Tokyo",
	}}
}

func TestBuildDSNRoundTrip(t *testing.T) {
	dsn := buildDSN(testDBConfig())
	cfg, err := pgconn.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("pgx cannot parse the DSN: %v", log.SafeErr(err))
	}
	if cfg.User != "chan_user" || cfg.Password != trickyPassword || cfg.Database != "chan_db" ||
		cfg.Host != "127.0.0.1" || cfg.Port != 1 {
		t.Errorf("round trip: user=%q db=%q host=%q port=%d password ok=%v",
			cfg.User, cfg.Database, cfg.Host, cfg.Port, cfg.Password == trickyPassword)
	}
	if got := cfg.RuntimeParams["search_path"]; got != "mosavi_channel" {
		t.Errorf("search_path = %q", got)
	}
	if strings.Contains(dsn, trickyPassword) {
		t.Error("the password appears unescaped in the DSN")
	}

	// The GORM postgres driver reads the time zone from the raw DSN with this expression and loads it as is.
	tz := regexp.MustCompile("(time_zone|TimeZone|timezone)=(.*?)($|&| )").FindStringSubmatch(dsn)
	if len(tz) < 3 || tz[2] != "Asia/Tokyo" {
		t.Fatalf("time zone seen by the GORM driver = %v, want Asia/Tokyo", tz)
	}
	if _, err := time.LoadLocation(tz[2]); err != nil {
		t.Errorf("time zone does not load: %v", err)
	}
}

func TestBuildDSNIPv6Host(t *testing.T) {
	env := testDBConfig()
	env.DBConfig.Host = "::1"
	cfg, err := pgconn.ParseConfig(buildDSN(env))
	if err != nil {
		t.Fatalf("parse: %v", log.SafeErr(err))
	}
	if cfg.Host != "::1" {
		t.Errorf("host = %q", cfg.Host)
	}
}

// The error of a failed connection, as logged at start-up, names neither the password nor the user, database or host.
func TestOpenErrorIsSanitisedInLog(t *testing.T) {
	buf := captureLogs(t)
	dsn := buildDSN(testDBConfig()) + "&connect_timeout=2"
	_, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: newGormLogger(gormSlowThreshold)})
	if err == nil {
		t.Skip("something accepts connections on 127.0.0.1:1")
	}
	log.Errorf("failed to open the database: %v", err)
	out := buf.String()
	for _, s := range []string{trickyPassword, "p@ss", "chan_user", "chan_db", "127.0.0.1"} {
		if strings.Contains(out, s) {
			t.Errorf("log output contains %q: %s", s, out)
		}
	}
	if !strings.Contains(out, "failed to open the database: failed to connect to the database") {
		t.Errorf("unexpected log line: %s", out)
	}
}

func TestGormLoggerTrace(t *testing.T) {
	buf := captureLogs(t)
	l := newGormLogger(50 * time.Millisecond)
	sql := func() (string, int64) { return "SELECT * FROM channel_members WHERE pubkey = $1", 0 }

	l.Trace(context.Background(), time.Now(), sql, gorm.ErrRecordNotFound)
	l.Trace(context.Background(), time.Now(), sql, context.Canceled)
	if out := buf.String(); out != "" {
		t.Fatalf("expected no line for not-found / cancelled, got %s", out)
	}

	l.Trace(context.Background(), time.Now(), sql, errors.New("dial tcp 10.2.3.4:5432: connect: connection refused"))
	l.Trace(context.Background(), time.Now().Add(-time.Second), sql, nil)
	out := buf.String()
	if strings.Count(out, `"level":"warn"`) != 2 {
		t.Fatalf("want two WARN lines, got %s", out)
	}
	if strings.Contains(out, "10.2.3.4") {
		t.Errorf("address not sanitised: %s", out)
	}
	if !strings.Contains(out, "sql statement failed") || !strings.Contains(out, "slow sql statement") ||
		!strings.Contains(out, "pubkey = $1") {
		t.Errorf("unexpected lines: %s", out)
	}

	silent := l.LogMode(gormlogger.Silent)
	before := buf.String()
	silent.Trace(context.Background(), time.Now(), sql, errors.New("boom"))
	if buf.String() != before {
		t.Error("silent mode still logs")
	}
}

func TestGormLoggerDropsBoundValues(t *testing.T) {
	l := newGormLogger(gormSlowThreshold).(*gormLogger)
	sql, vars := l.ParamsFilter(context.Background(), "UPDATE x SET alias = $1", "secret alias")
	if sql != "UPDATE x SET alias = $1" || vars != nil {
		t.Errorf("ParamsFilter = %q, %v", sql, vars)
	}
}

// A full broadcast queue writes one WARN per interval, not one per dropped message.
func TestSubscriptionQueueFullIsRateLimited(t *testing.T) {
	buf := captureLogs(t)
	busQueueFull = log.NewLimiter(time.Minute)
	b := NewSubscriptionBus(model.Env{Switchboard: model.SwitchboardConfig{Redis: model.SwitchboardRedis{Addr: "127.0.0.1:1"}}})
	defer func() { _ = b.client.Close() }()
	for range 300 { // the queue holds 256; nothing drains it because Start is not called
		b.Publish([]byte("x"))
	}
	if b.Dropped.Load() != 44 {
		t.Fatalf("dropped = %d, want 44", b.Dropped.Load())
	}
	out := buf.String()
	if n := strings.Count(out, `"level":"warn"`); n != 1 {
		t.Errorf("WARN lines = %d, want 1: %s", n, out)
	}
	if n := strings.Count(out, "broadcast queue full"); n != 44 {
		t.Errorf("queue-full lines (WARN + DEBUG) = %d, want 44", n)
	}
}

// The relay SDK's per-event INFO goes to DEBUG; SDK warnings are rate-limited; error attrs are sanitised.
func TestSDKLogAdapters(t *testing.T) {
	buf := captureLogs(t)
	relaySDKWarnings = log.NewLimiter(time.Minute)
	switchboardSDKWarnings = log.NewLimiter(time.Minute)

	relayLogAdapter{}.Info("publish ok", "url", "wss://relay.example.com", "event_id", "e1")
	for range 3 {
		relayLogAdapter{}.Warn("relay connect failed", "url", "wss://relay.example.com", "err", errors.New("dial tcp 10.4.4.4:443: timeout"))
		switchboardLogAdapter{}.Warn("switchboard: invalid payload, dropping", "err", errors.New("bad json"))
	}
	out := buf.String()
	if !strings.Contains(out, `"level":"debug"`) {
		t.Fatalf("no DEBUG line: %s", out)
	}
	if strings.Contains(out, `"level":"info"`) {
		t.Errorf("relay publish ok still at INFO: %s", out)
	}
	if n := strings.Count(out, `"level":"warn"`); n != 2 {
		t.Errorf("WARN lines = %d, want one per adapter: %s", n, out)
	}
	if strings.Contains(out, "10.4.4.4") {
		t.Errorf("address in error attr not sanitised: %s", out)
	}
}
