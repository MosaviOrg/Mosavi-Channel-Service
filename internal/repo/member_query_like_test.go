package repo

import (
	"context"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// sqlCapture records the SQL gorm would run (DryRun: nothing is sent to a database).
type sqlCapture struct {
	logger.Interface
	sql []string
}

func (c *sqlCapture) Trace(_ context.Context, _ time.Time, fc func() (string, int64), _ error) {
	s, _ := fc()
	c.sql = append(c.sql, s)
}

// ListActiveMembersWithRole must match the keyword as a literal substring of the alias: "%" / "_" / "\" are escaped
// and the LIKE carries ESCAPE '\' (same as SearchMembers / SearchBlacklist).
func TestListActiveMembersWithRoleEscapesKeyword(t *testing.T) {
	capture := &sqlCapture{Interface: logger.Discard}
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=127.0.0.1 port=1 user=x dbname=x sslmode=disable"}),
		&gorm.Config{DryRun: true, DisableAutomaticPing: true, Logger: capture})
	if err != nil {
		t.Fatalf("open dry-run db: %v", err)
	}
	r := &MemberQuery{db: &infra.ChannelClient{DB: db}}

	_, _ = r.ListActiveMembersWithRole(&apicontext.ApiContext{Context: context.Background()}, "ch", "", `50%_a\b`, "en", false, "caller", "", "", 20)

	if len(capture.sql) == 0 {
		t.Fatal("no SQL captured")
	}
	got := capture.sql[len(capture.sql)-1]
	if !strings.Contains(got, `m.alias LIKE '%50\%\_a\\b%' ESCAPE '\'`) {
		t.Fatalf("keyword not escaped as a literal substring:\n%s", got)
	}
}
