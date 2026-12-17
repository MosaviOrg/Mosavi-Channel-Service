package xerror

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

func TestWithCause(t *testing.T) {
	if got := WithCause(DatabaseExecutionError, nil); got != DatabaseExecutionError {
		t.Fatalf("nil cause should return the business error itself, got %v", got)
	}
	cause := fmt.Errorf("member query: %w", context.Canceled)
	err := WithCause(InviteCapacityInsufficient.WithArgs(10, 2), cause)

	var e *Error
	if !errors.As(err, &e) {
		t.Fatal("errors.As does not find the business error")
	}
	if e.Code != 7622 || e.I18nKey() != InviteCapacityInsufficient.I18nKey() || len(e.I18nArgs()) != 2 {
		t.Errorf("business error changed: %+v", e)
	}
	if err.Error() != e.Error() {
		t.Errorf("Error() = %q, want the business text %q", err.Error(), e.Error())
	}
	if !errors.Is(err, context.Canceled) {
		t.Error("errors.Is does not see the cause")
	}
	var ce *CausedError
	if !errors.As(err, &ce) || ce.LogCause() != cause || ce.Code() != 7622 {
		t.Errorf("CausedError accessors: %+v", ce)
	}
}

func TestWithCauseKeepsSentinelForErrorsIs(t *testing.T) {
	err := WithCause(DatabaseExecutionError, errors.New("deadlock"))
	if !errors.Is(err, DatabaseExecutionError) {
		t.Error("errors.Is(err, DatabaseExecutionError) = false")
	}
	var e *Error
	if errors.As(err, &e); e != DatabaseExecutionError {
		t.Error("errors.As should yield the sentinel pointer")
	}
}

func TestIsBusiness(t *testing.T) {
	if !IsBusiness(ChannelNotFound) || !IsBusiness(WithCause(DatabaseExecutionError, errors.New("x"))) {
		t.Error("business errors not recognised")
	}
	if IsBusiness(nil) || IsBusiness(errors.New("x")) || IsBusiness(fmt.Errorf("w: %w", ChannelNotFound)) {
		t.Error("non-business errors recognised")
	}
}
