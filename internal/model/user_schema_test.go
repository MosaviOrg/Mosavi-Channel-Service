package model

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
)

func TestDBConfigUserTable(t *testing.T) {
	cases := []struct {
		name string
		conf string
		want string
	}{
		{"defaults when not configured (mosavi behavior unchanged)", "", "mosavi_user.user_profile"},
		{"whitespace only is treated as not configured", "   ", "mosavi_user.user_profile"},
		{"configured value takes precedence (other deployments)", "other_user", "other_user.user_profile"},
		{"leading and trailing whitespace is trimmed", " other_user ", "other_user.user_profile"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := (DBConfig{UserSchema: c.conf}).UserTable("user_profile"); got != c.want {
				t.Errorf("UserTable() = %q, want %q", got, c.want)
			}
		})
	}
	if constants.UserSchema != "mosavi_user" {
		t.Errorf("the default user table schema should stay mosavi_user, got %q", constants.UserSchema)
	}
}
