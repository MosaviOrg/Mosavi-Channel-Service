package log

import (
	"errors"
	"net"
	"regexp"

	"github.com/jackc/pgx/v5/pgconn"
)

// SafeErr returns the text of err for a log line without the connection details that driver and network errors carry:
// a PostgreSQL connect error names the database user, database name, address and host name, a connection-string parse
// error the host and user, a *net.OpError the local and remote addresses, a *url.Error the full URL. The log methods of
// this package apply it to every error argument; call it directly only when an error's text is used outside a log
// argument list (for example in a field or a message built beforehand).
func SafeErr(err error) string {
	if err == nil {
		return "<nil>"
	}
	// a connection string that pgx cannot parse: its message and wrapped error may quote the host and the user
	var parseErr *pgconn.ParseConfigError
	if errors.As(err, &parseErr) {
		return "cannot parse the database connection string (check host, port, user, password and database)"
	}
	var connectErr *pgconn.ConnectError
	if errors.As(err, &connectErr) {
		// keep only the reason: the SQLSTATE of a server answer, or the operation of a network failure
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return "failed to connect to the database: SQLSTATE " + pgErr.Code
		}
		var opErr *net.OpError
		if errors.As(err, &opErr) && opErr.Err != nil {
			return "failed to connect to the database: " + opErr.Op + " " + opErr.Net + ": " + Scrub(opErr.Err.Error())
		}
		return "failed to connect to the database"
	}
	return Scrub(err.Error())
}

// causer is implemented by business errors that carry an internal cause for the log line (xerror.CausedError).
// Declared here so that this package does not depend on the business error package.
type causer interface {
	LogCause() error
}

// errText is the log text of an error argument: SafeErr of the error, plus the sanitised internal cause when the
// error carries one (the client-visible text of such an error never includes the cause).
func errText(err error) string {
	s := SafeErr(err)
	var c causer
	if errors.As(err, &c) {
		if cause := c.LogCause(); cause != nil {
			s += " (cause: " + SafeErr(cause) + ")"
		}
	}
	return s
}

// safeArgs replaces every error argument with its sanitised text. The slice is copied only when it holds an error.
func safeArgs(args []any) []any {
	var out []any
	for i, a := range args {
		err, ok := a.(error)
		if !ok || err == nil {
			continue
		}
		if out == nil {
			out = make([]any, len(args))
			copy(out, args)
		}
		out[i] = errText(err)
	}
	if out == nil {
		return args
	}
	return out
}

var (
	// scheme://user:password@host/path?query#fragment: keep scheme, host and path
	urlPattern = regexp.MustCompile(`\b([a-zA-Z][a-zA-Z0-9+.\-]*://)(?:[^/\s"'@]*@)?([^\s"'?#]*)(?:\?[^\s"']*)?(?:#[^\s"']*)?`)
	// key=value pairs of connection strings and PostgreSQL connect errors
	kvPattern = regexp.MustCompile("(?i)\\b(user|password|passwd|pwd|database|dbname|host|hostaddr|token|secret)=(\"[^\"]*\"|'[^']*'|[^\\s`'\"]+)")
	// IPv4 address with an optional port
	ipv4Pattern = regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`)
	// bracketed IPv6 address with an optional port, and bare IPv6 addresses with 8 groups or a "::"
	ipv6Pattern = regexp.MustCompile(`\[[0-9a-fA-F:.]+(?:%[0-9a-zA-Z]+)?\](?::\d+)?|\b(?:[0-9a-fA-F]{1,4}:){7}[0-9a-fA-F]{1,4}\b|(?:[0-9a-fA-F]{1,4})?::(?:[0-9a-fA-F]{1,4}:){0,6}[0-9a-fA-F]{1,4}\b`)
)

// Scrub removes connection details from a message: URL credentials and query strings, key=value connection parameters
// (user, password, database, host, token, secret) and IP addresses.
func Scrub(s string) string {
	s = urlPattern.ReplaceAllString(s, "$1$2")
	s = kvPattern.ReplaceAllString(s, "$1=<masked>")
	s = ipv6Pattern.ReplaceAllString(s, "<addr>")
	s = ipv4Pattern.ReplaceAllString(s, "<addr>")
	return s
}
