package repo

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// SearchRepository is the aggregate search data access (API-025/038 share the same retrieval core).
type SearchRepository interface {
	// SearchUnjoinedChannels retrieves channels that the caller has not joined, is not blocked from, are searchable (is_searchable), have been created for at least
	// createdDays days, have active member count >= memberThreshold, and name ILIKE keyword, with a
	// three-level stable sort (memberCount DESC, createdAt ASC, id ASC) and page-based pagination.
	// To decide hasMore it actually fetches pageSize+1 rows (the service uses this to decide and truncate).
	SearchUnjoinedChannels(ctx *apicontext.ApiContext, caller, keyword string, page, pageSize, memberThreshold, createdDays int) ([]SearchChannelRow, error)
}

// SearchChannelRow is the projection of an aggregate search hit row (channels row + derived member_count).
type SearchChannelRow struct {
	ID          string
	Name        string
	AvatarURL   string
	MemberCount int
}

// Search is the GORM implementation of SearchRepository (non-transactional read-only, using r.db.DB).
type Search struct {
	db     *infra.ChannelClient
	Config model.Env
}

func NewSearchRepository(db *infra.ChannelClient, cfg model.Env) SearchRepository {
	return &Search{db: db, Config: cfg}
}

// Candidate channel retrieval: 6 filters (soft delete / searchable / name ILIKE / created for N days / not joined / not blocked)
// + COUNT-derived memberCount + HAVING threshold + three-level stable sort + pagination (keeps API-038 paging free of duplicates and gaps).
const searchUnjoinedChannelsSQL = `
SELECT c.id AS id, c.name AS name, c.avatar_url AS avatar_url,
       COUNT(m.pubkey) FILTER (WHERE m.left_at IS NULL) AS member_count
FROM channels c
LEFT JOIN channel_members m ON m.channel_id = c.id
WHERE c.deleted_at IS NULL
  AND c.is_searchable = true
  AND c.name ILIKE ? ESCAPE '\'
  AND c.created_at <= NOW() - make_interval(days => ?)
  AND NOT EXISTS (SELECT 1 FROM channel_members me WHERE me.channel_id = c.id AND me.pubkey = ? AND me.left_at IS NULL)
  AND NOT EXISTS (SELECT 1 FROM channel_blacklist b WHERE b.channel_id = c.id AND b.pubkey = ?)
GROUP BY c.id
HAVING COUNT(m.pubkey) FILTER (WHERE m.left_at IS NULL) >= ?
ORDER BY member_count DESC, c.created_at ASC, c.id ASC
LIMIT ? OFFSET ?`

func (r *Search) SearchUnjoinedChannels(ctx *apicontext.ApiContext, caller, keyword string, page, pageSize, memberThreshold, createdDays int) ([]SearchChannelRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	kw := "%" + escapeLikePattern(keyword) + "%" // escape %/_, used with ESCAPE '\' to match only as a literal substring (reuses #121 escapeLikePattern, same definition as API-036/037)
	limit := pageSize + 1                        // fetch one extra row for the hasMore decision
	offset := (page - 1) * pageSize

	var rows []SearchChannelRow
	err := r.db.DB.WithContext(ctx.Context).
		Raw(searchUnjoinedChannelsSQL, kw, createdDays, caller, caller, memberThreshold, limit, offset).
		Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s SearchUnjoinedChannels - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}
