package channelwatch_test

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/subscription"
	"github.com/MosaviOrg/Mosavi-Channel-Service/ita/util"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestMain(m *testing.M) { util.RequireTestEnv(); os.Exit(m.Run()) }

func TestAuthoritativeMembershipAndCommitBoundary(t *testing.T) {
	// Connects only to the local test DB created by RequireTestEnv, using an independent schema.
	dsn := "host=" + os.Getenv("CHANNEL_TEST_DB_HOST") + " port=" + os.Getenv("CHANNEL_TEST_DB_PORT") + " user=" + os.Getenv("CHANNEL_TEST_DB_USER") + " password=" + os.Getenv("CHANNEL_TEST_DB_PASSWORD") + " dbname=" + os.Getenv("CHANNEL_TEST_DB_DATABASE") + " sslmode=disable"
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := sqlDB.Close(); err != nil {
			t.Error(err)
		}
	}()
	sqlDB.SetMaxOpenConns(1)
	schema := "watch_test_" + strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	exec := func(q string, args ...any) {
		t.Helper()
		if e := db.Exec(q, args...).Error; e != nil {
			t.Fatal(e)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer db.Exec("DROP SCHEMA " + schema + " CASCADE")
	exec("SET search_path TO " + schema)
	exec("CREATE TABLE channels (id text PRIMARY KEY, deleted_at timestamptz)")
	exec("CREATE TABLE channel_members (channel_id text, pubkey text, left_at timestamptz)")
	exec("CREATE TABLE channel_blacklist (channel_id text, pubkey text)")
	exec("INSERT INTO channels VALUES ('active',NULL),('dissolved',now()),('left',NULL),('blocked',NULL)")
	exec("INSERT INTO channel_members VALUES ('active','pk',NULL),('dissolved','pk',NULL),('left','pk',now()),('blocked','pk',NULL),('missing','pk',NULL)")
	exec("INSERT INTO channel_blacklist VALUES ('blocked','pk')")
	source := repo.NewChannelSubscription(&infra.ChannelClient{DB: db, Db: sqlDB})
	ids, err := source.Channels(context.Background(), "pk")
	if err != nil || !reflect.DeepEqual(ids, []string{"active"}) {
		t.Fatalf("ids %v err %v", ids, err)
	}
	m := subscription.New(source, subscription.Config{Reconcile: time.Hour})
	defer func() {
		if err := m.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	o, err := m.Subscribe("pk")
	if err != nil {
		t.Fatal(err)
	}
	defer o.Close()
	next := func() subscription.Snapshot {
		t.Helper()
		select {
		case s := <-o.Updates:
			return s
		case <-time.After(time.Second):
			t.Fatal("missing state")
			return subscription.Snapshot{}
		}
	}
	next()
	client := &infra.ChannelClient{DB: db, Db: sqlDB}
	// Follows the order of the production business entry, notify after commit; a disbanded channel keeping member rows should also be excluded from the result.
	err = client.DB.Transaction(func(tx *gorm.DB) error {
		return tx.Exec("UPDATE channels SET deleted_at=now() WHERE id='active'").Error
	})
	if err != nil {
		t.Fatal(err)
	}
	m.AfterCommit(subscription.Change{ChannelID: "active"})
	if s := next(); s.Err != nil || len(s.Channels) != 0 {
		t.Fatalf("disband did not clear: %+v", s)
	}
}
