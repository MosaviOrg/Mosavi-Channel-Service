package controller

import (
	"errors"
	"fmt"
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
)

// TestBlacklistSearchScenarioErr corresponds to the scenario replacement: the API-037 exit replaces the shared 7501/7502
// with the blacklist search scenario instance (keyed universal_please_try_again_later_toast),
// with a matching rule strictly aligned with response.Error (errors.As unwrapping + non-business errors downgrade to scenario 7501),
// other business errors pass through as is. With i18n off the JSON response is unchanged (code/msg have the same values) and is not observable at the ita layer,
// so the replacement taking effect is asserted here via I18nKey.
func TestBlacklistSearchScenarioErr(t *testing.T) {
	cases := []struct {
		name    string
		in      error
		want    error
		wantKey string
	}{
		{"7501 replaced with the scenario instance", xerror.InternalServerError, xerror.InternalServerErrorBlacklistSearch, "universal_please_try_again_later_toast"},
		{"7502 replaced with the scenario instance", xerror.DatabaseExecutionError, xerror.DatabaseExecutionErrorBlacklistSearch, "universal_please_try_again_later_toast"},
		{"a %w-wrapped sentinel is also replaced", fmt.Errorf("repo: %w", xerror.DatabaseExecutionError), xerror.DatabaseExecutionErrorBlacklistSearch, "universal_please_try_again_later_toast"},
		{"7603 passes through as is", xerror.ChannelNotFound, xerror.ChannelNotFound, xerror.ChannelNotFound.I18nKey()},
		{"non-xerror downgrades to scenario 7501 (aligned with response.Error)", errors.New("plain"), xerror.InternalServerErrorBlacklistSearch, "universal_please_try_again_later_toast"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := blacklistSearchScenarioErr(tc.in)
			if got != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, got)
			}
			if xe, ok := got.(*xerror.Error); ok && xe.I18nKey() != tc.wantKey {
				t.Fatalf("expected key=%s, got %s", tc.wantKey, xe.I18nKey())
			}
		})
	}
}
