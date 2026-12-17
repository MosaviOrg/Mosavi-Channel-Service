package xerror

// CausedError is a business error that also carries the internal cause of the failure for the log line. Clients see
// exactly the wrapped *Error: response.Error finds it with errors.As, Error() returns its text, and the i18n key and
// arguments are its own. The cause appears only where the error is logged (internal/pkg/log appends it).
type CausedError struct {
	err   *Error
	cause error
}

// WithCause returns e carrying cause for the log line; with a nil cause it returns e unchanged.
// Use it where a server failure (database, relay, upstream) is turned into a business code, so that the single
// top-level log line can say what failed.
func WithCause(e *Error, cause error) error {
	if cause == nil {
		return e
	}
	return &CausedError{err: e, cause: cause}
}

// Error returns the text of the wrapped business error (the cause is not part of it).
func (c *CausedError) Error() string { return c.err.Error() }

// Unwrap exposes the business error first and then the cause, so errors.As(err, **Error) finds the business error and
// errors.Is(err, context.Canceled) also looks at the cause.
func (c *CausedError) Unwrap() []error { return []error{c.err, c.cause} }

// LogCause returns the internal cause (used by internal/pkg/log).
func (c *CausedError) LogCause() error { return c.cause }

// Code returns the code of the wrapped business error.
func (c *CausedError) Code() int { return c.err.Code }

// IsBusiness reports whether err itself (not something it wraps) is a business error: an *Error or a *CausedError.
// Services use it to return business errors from a transaction as they are and to turn anything else into 7502;
// it replaces the type assertion err.(*Error), which a *CausedError would not pass.
func IsBusiness(err error) bool {
	switch err.(type) {
	case *Error, *CausedError:
		return true
	}
	return false
}
