package push

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	commonlog "github.com/MosaviOrg/Mosavi-Go-Common/log"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// panicSender panics on every send and signals when it was called.
type panicSender struct{ called chan struct{} }

func (p *panicSender) SendMessage(context.Context, string, pkgpush.MessageBody) error {
	close(p.called)
	panic("push transport exploded")
}

func (p *panicSender) SendDMMessage(context.Context, string, pkgpush.MessageBody) error {
	close(p.called)
	panic("push transport exploded")
}

func captureLogs(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	if err := commonlog.Init(commonlog.WithLevelString("debug"), commonlog.WithOutput(buf), commonlog.WithCallerSkip(2)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.InitLogger("") })
	return buf
}

// waitFor polls until the log output contains s.
func waitFor(t *testing.T, buf *syncBuf, s string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if out := buf.String(); strings.Contains(out, s) {
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("log output never contained %q: %s", s, buf.String())
	return ""
}

const (
	recipient = "1f2e3d4c5b6a79881f2e3d4c5b6a79881f2e3d4c5b6a79881f2e3d4c5b6a7988"
	sender    = "a0b1c2d3e4f5061728394a5b6c7d8e9fa0b1c2d3e4f5061728394a5b6c7d8e9f"
)

// A panic in the asynchronous transfer push is logged at ERROR with its stack; the process keeps running.
func TestTransferDispatchPanicIsRecovered(t *testing.T) {
	buf := captureLogs(t)
	s := &panicSender{called: make(chan struct{})}
	NewTransferPushNotifier(s).NotifyTransferPending(apicontext.New(), "channel-1", "name", recipient, sender)
	<-s.called
	out := waitFor(t, buf, "panic recovered: push transport exploded")
	if !strings.Contains(out, `"level":"error"`) || !strings.Contains(out, `"stacktrace":"goroutine`) {
		t.Errorf("want an ERROR line with the goroutine stack: %s", out)
	}
	if strings.Contains(out, recipient) {
		t.Error("full recipient pubkey logged")
	}
}

// Same for the asynchronous channel-card push.
func TestInviteCardPanicIsRecovered(t *testing.T) {
	buf := captureLogs(t)
	s := &panicSender{called: make(chan struct{})}
	NewInviteCardPushNotifier(s).NotifyInviteCard(apicontext.New(), recipient, sender, "inviter", "event-1", "{}")
	<-s.called
	out := waitFor(t, buf, "panic recovered: push transport exploded")
	if !strings.Contains(out, `"stacktrace":"goroutine`) {
		t.Errorf("want the goroutine stack: %s", out)
	}
	if strings.Contains(out, recipient) || strings.Contains(out, sender) {
		t.Error("full pubkey logged")
	}
}
