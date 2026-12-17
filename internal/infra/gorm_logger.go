package infra

import (
	"context"
	"errors"
	"path/filepath"
	"time"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/gorm/utils"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// gormSlowThreshold: statements slower than this are logged at WARN.
const gormSlowThreshold = 200 * time.Millisecond

// gormMaxSQL caps the SQL text in a log line.
const gormMaxSQL = 500

// gormLogger sends GORM's slow-statement and statement-error traces to the service logger (JSON, same fields as the
// other lines) instead of stdout. The SQL keeps its placeholders: ParamsFilter drops the bound values (user data),
// and the error text goes through the logger's sanitiser. Record-not-found and cancelled statements are expected
// and not logged; the repository / service decides what they mean.
type gormLogger struct {
	level gormlogger.LogLevel
	slow  time.Duration
}

func newGormLogger(slow time.Duration) gormlogger.Interface {
	return &gormLogger{level: gormlogger.Warn, slow: slow}
}

func (l *gormLogger) LogMode(level gormlogger.LogLevel) gormlogger.Interface {
	c := *l
	c.level = level
	return &c
}

func (l *gormLogger) Info(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Info {
		log.Debugf("gorm: "+msg, data...)
	}
}

func (l *gormLogger) Warn(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Warn {
		log.Warnf("gorm: "+msg, data...)
	}
}

func (l *gormLogger) Error(_ context.Context, msg string, data ...interface{}) {
	if l.level >= gormlogger.Error {
		log.Warnf("gorm: "+msg, data...)
	}
}

// ParamsFilter implements gorm.ParamsFilter: the SQL handed to Trace keeps its placeholders.
func (l *gormLogger) ParamsFilter(_ context.Context, sql string, _ ...interface{}) (string, []interface{}) {
	return sql, nil
}

func (l *gormLogger) Trace(_ context.Context, begin time.Time, fc func() (string, int64), err error) {
	if l.level <= gormlogger.Silent {
		return
	}
	elapsed := time.Since(begin)
	switch {
	case err != nil && l.level >= gormlogger.Error &&
		!errors.Is(err, gorm.ErrRecordNotFound) && !errors.Is(err, context.Canceled):
		sql, rows := fc()
		log.Warnf("sql statement failed: %v (elapsed=%s rows=%d at=%s sql=%s)",
			err, elapsed, rows, shortFile(utils.FileWithLineNum()), capSQL(sql))
	case l.slow > 0 && elapsed > l.slow && l.level >= gormlogger.Warn:
		sql, rows := fc()
		log.Warnf("slow sql statement (elapsed=%s threshold=%s rows=%d at=%s sql=%s)",
			elapsed, l.slow, rows, shortFile(utils.FileWithLineNum()), capSQL(sql))
	}
}

func capSQL(sql string) string {
	if len(sql) > gormMaxSQL {
		return sql[:gormMaxSQL] + "..."
	}
	return sql
}

// shortFile keeps the last two path elements (package directory and file:line).
func shortFile(path string) string {
	dir, file := filepath.Split(path)
	return filepath.Join(filepath.Base(filepath.Clean(dir)), file)
}
