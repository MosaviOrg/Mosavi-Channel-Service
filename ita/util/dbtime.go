package util

// dbtime.go: test helper that directly reads updated_at (timestamptz) as a 13-digit millisecond timestamp.
//
// Same convention as the server NowTx().UnixMilli() (millisecond truncation of the same transaction_timestamp),
// used for strong assertions that member.updatedAt / metadata.updatedAt of detach-type pushes (API-013/014/017)
// == the value after the DB bump. Table names carry no schema qualifier and rely on the connection search_path
// resolving to the schema dedicated to this test package (same pattern as the existing helpers in assert.go / runner.go).

import (
	"database/sql"
	"testing"
	"time"
)

// ChannelUpdatedAtMs reads channels.updated_at as a 13-digit millisecond timestamp.
func ChannelUpdatedAtMs(t *testing.T, db *sql.DB, channelID string) int64 {
	t.Helper()
	var ts time.Time
	if err := db.QueryRow(
		`SELECT updated_at FROM channels WHERE id=$1`, channelID).Scan(&ts); err != nil {
		t.Fatalf("query channels.updated_at: %v", err)
	}
	return ts.UnixMilli()
}

// MemberUpdatedAtMs reads channel_members.updated_at of the given channel+pubkey as a 13-digit millisecond timestamp.
func MemberUpdatedAtMs(t *testing.T, db *sql.DB, channelID, pubkey string) int64 {
	t.Helper()
	var ts time.Time
	if err := db.QueryRow(
		`SELECT updated_at FROM channel_members WHERE channel_id=$1 AND pubkey=$2`,
		channelID, pubkey).Scan(&ts); err != nil {
		t.Fatalf("query channel_members.updated_at: %v", err)
	}
	return ts.UnixMilli()
}
