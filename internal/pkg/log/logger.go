// Package log is the logging adapter layer of Mosavi-Channel-Service.
//
// Business code accesses the go-common log package uniformly through this package; this file is a thin wrapper
// that forwards to github.com/MosaviOrg/Mosavi-Go-Common/log, keeping the blueprint API shape.
//
// When go-common is upgraded or its implementation replaced later, only this file needs to change; business code is unaffected.
//
// On top of go-common the wrapper:
//   - sets the caller skip so that the caller field names the business call site, not this file;
//   - adds a stacktrace field to ERROR and FATAL lines (go-common does not expose zap's AddStacktrace option);
//   - passes every error argument through SafeErr, so driver errors never put user names, passwords, hosts or IP
//     addresses into a log line, and appends the internal cause of a business error (see errText).
//
// Every log method calls go-common directly (one wrapper frame), which is what WithCallerSkip(2) assumes: do not add
// intermediate helper frames between a log method and go-common.
package log

import (
	"context"
	"io"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"

	commonlog "github.com/MosaviOrg/Mosavi-Go-Common/log"
	commonlogotel "github.com/MosaviOrg/Mosavi-Go-Common/log/otel"
)

// Level is the log level (go-common's Level).
type Level = commonlog.Level

// Log levels, for Logf.
const (
	LevelDebug = commonlog.LevelDebug
	LevelInfo  = commonlog.LevelInfo
	LevelWarn  = commonlog.LevelWarn
	LevelError = commonlog.LevelError
)

// callerSkip: go-common's default of 1 covers its own ContextLogger method; this package adds one forwarding frame.
const callerSkip = 2

func init() {
	// Default initialization (info level + OTel bridge); after env is loaded, InitLogger re-assembles it
	InitLogger("")
}

// InitLogger initializes the logger (keeps the blueprint signature)
//
// Internally assembles commonlog.Init + log/otel.Bridge, preserving the
// OTel bridging behavior of the blueprint's otelzap.NewCore. When logLevel is empty it defaults to "info";
// an unknown value also means "info" and is reported once at WARN.
func InitLogger(logLevel string) {
	initLogger(logLevel, nil)
}

// initLogger is InitLogger with an optional output writer (tests); nil writes to stderr.
func initLogger(logLevel string, out io.Writer) {
	level := strings.ToLower(strings.TrimSpace(logLevel))
	known := true
	switch level {
	case "":
		level = "info"
	case "debug", "info", "warn", "warning", "error", "fatal":
	default:
		known = false
		level = "info"
	}
	opts := []commonlog.Option{
		commonlog.WithLevelString(level),
		commonlog.WithCallerSkip(callerSkip),
		commonlogotel.Bridge(commonlogotel.WithServiceName("github.com/MosaviOrg/Mosavi-Channel-Service")),
	}
	if out != nil {
		opts = append(opts, commonlog.WithOutput(out))
	}
	if err := commonlog.Init(opts...); err != nil {
		panic(err)
	}
	if !known {
		commonlog.Warnf("unknown log level %q, using info", logLevel)
	}
}

// Shutdown flushes and shuts down the OTel LoggerProvider; can be called in fx OnStop
func Shutdown(ctx context.Context) error {
	return commonlog.Shutdown(ctx)
}

// ContextLogger is a chained logger carrying trace fields
type ContextLogger struct {
	inner *commonlog.ContextLogger
}

// WithTraceId creates a ContextLogger with a single TraceId field
func WithTraceId(traceId string) *ContextLogger {
	return &ContextLogger{inner: commonlog.WithTraceId(traceId)}
}

// WithTraceIds creates a ContextLogger with TraceId and RootTraceId fields
func WithTraceIds(traceId, rootTraceId string) *ContextLogger {
	return &ContextLogger{inner: commonlog.WithTraceIds(traceId, rootTraceId)}
}

// WithContext extracts trace fields from ctx
func WithContext(ctx context.Context) *ContextLogger {
	return &ContextLogger{inner: commonlog.WithContext(ctx)}
}

// stackField builds a zap-style stacktrace field (function, then "\n\t" file:line, per frame) that starts at the
// business call site. It must be called directly from a log method: frame 0 is runtime.Callers, 1 stackField,
// 2 the log method, 3 its caller.
func stackField() commonlog.Field {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(3, pcs)
	if n == 0 {
		return commonlog.String("stacktrace", "")
	}
	frames := runtime.CallersFrames(pcs[:n])
	var b strings.Builder
	for {
		f, more := frames.Next()
		b.WriteString(f.Function)
		b.WriteString("\n\t")
		b.WriteString(f.File)
		b.WriteString(":")
		b.WriteString(strconv.Itoa(f.Line))
		if !more {
			break
		}
		b.WriteString("\n")
	}
	return commonlog.String("stacktrace", b.String())
}

// ===== ContextLogger methods (explicitly forwarded to inner) =====

func (cl *ContextLogger) Infof(template string, args ...interface{}) {
	cl.inner.Infof(template, safeArgs(args)...)
}
func (cl *ContextLogger) Info(args ...interface{}) { cl.inner.Info(safeArgs(args)...) }
func (cl *ContextLogger) Errorf(template string, args ...interface{}) {
	cl.inner.WithFields(stackField()).Errorf(template, safeArgs(args)...)
}
func (cl *ContextLogger) Error(args ...interface{}) {
	cl.inner.WithFields(stackField()).Error(safeArgs(args)...)
}
func (cl *ContextLogger) Warnf(template string, args ...interface{}) {
	cl.inner.Warnf(template, safeArgs(args)...)
}
func (cl *ContextLogger) Warn(args ...interface{}) { cl.inner.Warn(safeArgs(args)...) }
func (cl *ContextLogger) Debugf(template string, args ...interface{}) {
	cl.inner.Debugf(template, safeArgs(args)...)
}
func (cl *ContextLogger) Debug(args ...interface{}) { cl.inner.Debug(safeArgs(args)...) }
func (cl *ContextLogger) Fatalf(template string, args ...interface{}) {
	cl.inner.WithFields(stackField()).Fatalf(template, safeArgs(args)...)
}
func (cl *ContextLogger) Fatal(args ...interface{}) {
	cl.inner.WithFields(stackField()).Fatal(safeArgs(args)...)
}

// Logf writes the line at the given level (for callers that pick the level from the error class, see
// response.LogLevel). ERROR lines carry a stacktrace like Errorf.
func (cl *ContextLogger) Logf(level Level, template string, args ...interface{}) {
	switch level {
	case LevelDebug:
		cl.inner.Debugf(template, safeArgs(args)...)
	case LevelInfo:
		cl.inner.Infof(template, safeArgs(args)...)
	case LevelWarn:
		cl.inner.Warnf(template, safeArgs(args)...)
	default:
		cl.inner.WithFields(stackField()).Errorf(template, safeArgs(args)...)
	}
}

// Recovered writes a recovered panic at ERROR with the panic value and the goroutine stack. Call it from the
// deferred function that called recover(); what names the work that panicked.
func (cl *ContextLogger) Recovered(what string, r any) {
	cl.inner.WithFields(commonlog.String("stacktrace", string(debug.Stack()))).
		Errorf("%s: panic recovered: %v", what, safeArgs([]any{r})[0])
}

// ===== package-level global methods (explicitly forwarded) =====

func Infof(template string, args ...interface{}) { commonlog.Infof(template, safeArgs(args)...) }
func Info(args ...interface{})                   { commonlog.Info(safeArgs(args)...) }
func Errorf(template string, args ...interface{}) {
	commonlog.WithContext(context.Background()).WithFields(stackField()).Errorf(template, safeArgs(args)...)
}
func Error(args ...interface{}) {
	commonlog.WithContext(context.Background()).WithFields(stackField()).Error(safeArgs(args)...)
}
func Warnf(template string, args ...interface{})  { commonlog.Warnf(template, safeArgs(args)...) }
func Warn(args ...interface{})                    { commonlog.Warn(safeArgs(args)...) }
func Debugf(template string, args ...interface{}) { commonlog.Debugf(template, safeArgs(args)...) }
func Debug(args ...interface{})                   { commonlog.Debug(safeArgs(args)...) }
func Fatalf(template string, args ...interface{}) {
	commonlog.WithContext(context.Background()).WithFields(stackField()).Fatalf(template, safeArgs(args)...)
}
func Fatal(args ...interface{}) {
	commonlog.WithContext(context.Background()).WithFields(stackField()).Fatal(safeArgs(args)...)
}

// Recovered is the package-level form of (*ContextLogger).Recovered.
func Recovered(what string, r any) {
	commonlog.WithContext(context.Background()).
		WithFields(commonlog.String("stacktrace", string(debug.Stack()))).
		Errorf("%s: panic recovered: %v", what, safeArgs([]any{r})[0])
}
