package repo

import (
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// MemberQueryRepository is the data access interface for member queries (member list / contacts / alias).
//
// Conventions (same as ChannelRepository):
//   - Non-transactional queries use r.db.DB; a miss returns (nil/false/empty set, nil) and is not treated as an error.
//   - Writes inside a transaction take tx *gorm.DB as the second parameter (passed in by the service's DoTx).
//   - Single-table CRUD / queries only, no business judgment (hidden-member merging and incremental filtering are in the service layer).
//
// Cross-domain table note: the gorm model of channel_blacklist (M domain modelgorm.ChannelBlacklist)
// file is created by the corresponding domain; the F domain of this repo only imports and references it and does not create that file.
type MemberQueryRepository interface {
	// IsActiveMember tells whether the caller is an active member of this channel (left_at IS NULL).
	// Used for member list / contacts / alias permission checks; not active -> the service maps it to 7640.
	IsActiveMember(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error)

	// GetMemberRole reads the role of the given member (the trait_type of channel_member_traits trait_category='role'
	// ); a miss returns ("", nil). The member list uses it for the default hidden-visibility decision.
	GetMemberRole(ctx *apicontext.ApiContext, channelID, pubkey string) (string, error)

	// IsMuted tells whether the given member is under a personal mute (channel_member_traits
	// trait_category='permission_deny' and not expired: expires_at IS NULL means a permanent mute,
	// or expires_at > now means a timed mute that has not expired). No hit returns (false, nil).
	// Used for channel message send validation (personal mute check).
	IsMuted(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error)

	// GetMemberWithRole reads the full MemberListRow of the given member (channel_members row + JOIN
	// role; a miss returns (nil, nil)). The alias update push NotifyAliasUpdated needs the full fields
	// to build res.ChannelMember; same JOIN definition as ListActiveMembersWithRole.
	GetMemberWithRole(ctx *apicontext.ApiContext, channelID, pubkey string) (*MemberListRow, error)

	// ListActiveMembersWithRole queries active members (left_at IS NULL) + JOIN role + JOIN mosavi_user.user_profile,
	// sorted by the AlphabeticIndex sort key, paginated by anchoring afterCursor on the sort key, taking limit rows.
	// When role is non-empty, filters by role; when keyword is non-empty, fuzzy-matches by alias substring (tentative);
	// lang is the normalized pinned group code; an empty afterCursor means start from the beginning.
	// Hidden-member visibility is pushed down to SQL by the three-state mode (same definition as SearchMembers), so that
	// LIMIT applies to the filtered set and the per-page capacity stays stable:
	//   hidden_only -> only is_hidden=true (the privilege-escalation check for ordinary members is in the service layer);
	//   non_hidden  -> only is_hidden=false (no exception for the caller themselves);
	//   not passed (default) -> !isPrivileged appends (is_hidden=false OR pubkey=caller), owner/admin see all.
	ListActiveMembersWithRole(
		ctx *apicontext.ApiContext,
		channelID string,
		role, keyword, lang string,
		isPrivileged bool,
		callerPubkey, mode string,
		afterCursor string, limit int,
	) ([]MemberListRow, error)

	// SearchMembers API-036 in-channel member search (page-based): channel_members LEFT JOIN
	// mosavi_user.user_profile (to get name/avatar) + LEFT JOIN channel_member_traits (to get role),
	// WHERE channel_id and left_at IS NULL. When exact=true it locates by equality on targetPubkey (ignoring
	// keyword); otherwise it matches by substring (name ILIKE OR alias ILIKE). Hidden-member visibility uses the three-state mode:
	// hidden_only only is_hidden=true; non_hidden only is_hidden=false (no exception for the caller themselves);
	// when not passed, !isPrivileged appends (is_hidden=false OR pubkey=caller) (exception for the caller themselves),
	// and owner/admin see all. Sorted by m.pubkey ascending, paginated by offset/limit (the service takes limit+1 to decide hasMore).
	// A miss returns an empty slice.
	SearchMembers(
		ctx *apicontext.ApiContext,
		channelID, keyword, targetPubkey string,
		exact, isPrivileged bool,
		callerPubkey, mode string,
		offset, limit int,
	) ([]MemberSearchRow, error)

	// SearchBlacklist API-037 channel blacklist search (page-based): channel_blacklist b LEFT JOIN
	// mosavi_user.user_profile (to get name/avatar), WHERE channel_id. When exact=true it locates by equality on targetPubkey;
	// otherwise it matches by name ILIKE substring (**name only, no alias**). Sorted by b.pubkey ascending,
	// paginated by offset/limit (the service takes limit+1 to decide hasMore). blockedAt takes b.created_at (13-digit milliseconds).
	// A miss returns an empty slice.
	SearchBlacklist(
		ctx *apicontext.ApiContext,
		channelID, keyword, targetPubkey string,
		exact bool,
		offset, limit int,
	) ([]BlacklistSearchRow, error)

	// FilterBlacklisted returns the subset of pubkeys that are blocked in this channel (channel_blacklist hits).
	FilterBlacklisted(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]bool, error)

	// ListBlacklist API-018 blacklist list cursor query: channel_blacklist LEFT JOIN mosavi_user.user_profile,
	// sorted by the AlphabeticIndex sort key (the username key), paginated by anchoring afterCursor on the sort key, taking limit rows.
	// lang is the normalized pinned group code; an empty afterCursor means start from the beginning. A miss returns an empty slice.
	ListBlacklist(ctx *apicontext.ApiContext, channelID, afterCursor, lang string, limit int) ([]BlacklistRow, error)

	// IsChannelActive tells whether the channel exists and is not dissolved (channels.deleted_at IS NULL).
	// For API-018 BlacklistList: a dissolved channel refuses to list the blacklist (liveness check, -> 7603).
	IsChannelActive(ctx *apicontext.ApiContext, channelID string) (bool, error)

	// FilterActiveMembers returns the subset of pubkeys that are active members of this channel (left_at IS NULL).
	FilterActiveMembers(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]bool, error)

	// ListActiveMemberPubkeys lists the pubkeys of all channel members (left_at IS NULL); returned in ascending
	// pubkey order (to keep the push audience list stable and make ita spy literal assertions easy). audience fetch:
	// Called by the API-033 updateMyAlias push-Switchboard-updateMember-to-all-members scenario, fetching data
	// after the transaction commits.
	ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error)

	// GetRequireApprovals returns the mosavi_user.user_preferences.require_approval of pubkeys (
	// moved into mosavi_user; after the materialized view was removed it reads directly);
	// only rows that exist are returned; missing rows are handled by the service with the default false (require_approval DEFAULT FALSE +
	// API-029 behavior; the direct read also uses COALESCE(...,FALSE), consistent in all three places, no flip).
	GetRequireApprovals(ctx *apicontext.ApiContext, pubkeys []string) (map[string]bool, error)

	// UpdateMemberAliasTx UPDATE channel_members.alias + updated_at=now inside a transaction.
	// Uses a map to force the write (empty string = clear, avoiding gorm skipping zero values); WHERE includes left_at IS NULL.
	// Returns the number of affected rows (0 means the target active row does not exist; the service maps it to 7640).
	UpdateMemberAliasTx(tx *gorm.DB, channelID, pubkey, alias string) (int64, error)

	// UpdateMemberHiddenTx UPDATE channel_members.is_hidden + updated_at=now inside a transaction.
	// is_hidden=false is the bool zero value, so a map is used to force the write (avoiding gorm skipping zero values); WHERE includes left_at IS NULL.
	// Returns the number of affected rows (0 means the target active row does not exist; the service maps it to 7640).
	UpdateMemberHiddenTx(tx *gorm.DB, channelID, pubkey string, isHidden bool) (int64, error)

	// CreateAuditLogTx writes channel_audit_logs inside a transaction (one row per call).
	CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error

	// IsActiveMemberWithLockTx locked liveness check inside a transaction: WHERE channel_id=? AND pubkey=? AND
	// left_at IS NULL FOR UPDATE. Locks the channel_members row, held until the transaction commits, eliminating TOCTOU.
	// Same convention as the common locked liveness / role check: business validation of write endpoints is placed inside the transaction.
	IsActiveMemberWithLockTx(tx *gorm.DB, channelID, pubkey string) (bool, error)

	// GetActiveChannelByIDWithLockTx / GetRoleTraitTx together form the ChannelRoleResolver required by the role-equality check RequireRoleEq
	// (see internal/service/common.go). disableMyHiddenInChannel
	// uses the common RequireRoleEq for the channel liveness check + role equality, so this F-domain repo implements these two methods itself
	// (same definition as ChannelRepository / MemberRepository, satisfying the resolver by duck typing).

	// GetActiveChannelByIDWithLockTx locked liveness check on channels inside a transaction: WHERE id=? AND
	// deleted_at IS NULL FOR UPDATE; a miss returns (nil, nil).
	GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error)

	// GetRoleTraitTx reads the role trait inside a transaction: WHERE channel_id=? AND pubkey=? AND
	// trait_category='role'; a miss returns (nil, nil).
	GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error)
}

// MemberSearchRow is the API-036 search result projection: channel_members row + JOIN role + mosavi_user.user_profile name/avatar.
type MemberSearchRow struct {
	Pubkey   string
	Role     string
	IsHidden bool
	Alias    string
	Name     string // mosavi_user.user_profile.name, empty string if missing
	Avatar   string // mosavi_user.user_profile.avatar, empty string if missing
}

// BlacklistSearchRow is the API-037 blacklist search result projection: channel_blacklist row + mosavi_user.user_profile name/avatar.
type BlacklistSearchRow struct {
	Pubkey    string
	Name      string // mosavi_user.user_profile.name, empty string if missing
	Avatar    string // mosavi_user.user_profile.avatar, empty string if missing
	BlockedAt int64  // channel_blacklist.created_at, 13-digit milliseconds
}

// MemberListRow is the list query projection: channel_members row + the joined role.
type MemberListRow struct {
	ChannelID  string
	Pubkey     string
	Role       string
	IsHidden   bool
	Alias      string
	ChannelSeq int
	JoinedAt   int64  // 13-digit milliseconds
	UpdatedAt  int64  // 13-digit milliseconds
	Group      string `gorm:"column:member_group"` // effective group bucket code (returned in the response so the frontend can draw group titles)
	SortKey    string `gorm:"column:sort_key"`     // AlphabeticIndex cursor pagination anchor key
}

// MemberQuery is the GORM implementation of MemberQueryRepository.
type MemberQuery struct {
	db     *infra.ChannelClient
	Config model.Env
}

// NewMemberQueryRepository constructs a MemberQueryRepository (provided by fx; returns an interface to ease test mocking).
func NewMemberQueryRepository(db *infra.ChannelClient, cfg model.Env) MemberQueryRepository {
	return &MemberQuery{db: db, Config: cfg}
}

func (r *MemberQuery) IsActiveMember(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NULL", channelID, pubkey).
		Count(&n).Error
	if err != nil {
		logger.Debugf("%s IsActiveMember - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

// IsActiveMemberWithLockTx is the locked liveness check inside a transaction (FOR UPDATE row lock, held until commit).
// Used for in-transaction business validation of write endpoints such as UpdateMyAlias, eliminating TOCTOU.
func (r *MemberQuery) IsActiveMemberWithLockTx(tx *gorm.DB, channelID, pubkey string) (bool, error) {
	var row modelgorm.ChannelMember
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NULL", channelID, pubkey).
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func (r *MemberQuery) GetMemberRole(ctx *apicontext.ApiContext, channelID, pubkey string) (string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var row modelgorm.ChannelMemberTrait
	err := r.db.DB.WithContext(ctx.Context).
		Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Debugf("%s GetMemberRole - role not found: %s/%s", constants.LogPrefixRepo, channelID, logmask.Pubkey(pubkey))
			return "", nil
		}
		logger.Debugf("%s GetMemberRole - query failed: %v", constants.LogPrefixRepo, err)
		return "", err
	}
	return row.TraitType, nil
}

// IsMuted: see the interface comment: a permission_deny trait that has not expired (expires_at IS NULL permanent /
// expires_at > now not expired). No hit (including expired) returns (false, nil).
func (r *MemberQuery) IsMuted(ctx *apicontext.ApiContext, channelID, pubkey string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMemberTrait{}).
		Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "permission_deny").
		Where("expires_at IS NULL OR expires_at > ?", time.Now()).
		Count(&n).Error
	if err != nil {
		logger.Debugf("%s IsMuted - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

func (r *MemberQuery) ListActiveMembersWithRole(
	ctx *apicontext.ApiContext,
	channelID string,
	role, keyword, lang string,
	isPrivileged bool,
	callerPubkey, mode string,
	afterCursor string, limit int,
) ([]MemberListRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// AlphabeticIndex sort key: role segment (owner -> admin -> member) -> pin -> fixed group order -> in-group romaji
	// -> tie-break (pubkey). Effective key: use alias_* if alias is non-empty, otherwise the user name_* (read directly from the Mosavi-Api-Service user_profile table).
	groupExpr := "COALESCE(NULLIF(m.alias_group, ''), NULLIF(p.name_group, ''), chr(63))" // chr(63)='?', avoids gorm mistaking it for a placeholder
	romajiExpr := "COALESCE(NULLIF(m.alias_romaji, ''), p.name_romaji, '')"
	originalExpr := "COALESCE(NULLIF(m.alias, ''), p.name, '')" // the effective original name for the code point tie-break (same source as romaji: alias first, otherwise username)
	roleSection := "CASE COALESCE(t.trait_type, '') WHEN 'owner' THEN '0' WHEN 'admin' THEN '1' ELSE '2' END"
	sortKey := alphabeticSortKeySQL(roleSection, groupExpr, romajiExpr, originalExpr, "m.pubkey", lang)

	// channel_members m LEFT JOIN channel_member_traits t (role category) gets each member's role; LEFT JOIN user_profile gets the username key.
	q := r.db.DB.WithContext(ctx.Context).
		Table("channel_members AS m").
		Select(`m.channel_id AS channel_id, m.pubkey AS pubkey,
			COALESCE(t.trait_type, '') AS role,
			m.is_hidden AS is_hidden, m.alias AS alias, m.channel_seq AS channel_seq,
			(EXTRACT(EPOCH FROM m.joined_at) * 1000)::bigint AS joined_at,
			(EXTRACT(EPOCH FROM m.updated_at) * 1000)::bigint AS updated_at,
			`+groupExpr+` AS member_group, `+sortKey+` AS sort_key`).
		Joins(`LEFT JOIN channel_member_traits AS t
			ON t.channel_id = m.channel_id AND t.pubkey = m.pubkey AND t.trait_category = 'role'`).
		Joins("LEFT JOIN "+model.EnvConfig.DBConfig.UserTable("user_profile")+" AS p ON p.pubkey = m.pubkey").
		Where("m.channel_id = ? AND m.left_at IS NULL", channelID)

	if afterCursor != "" {
		q = q.Where(sortKey+" > ?", afterCursor) // cursor = sort key of the last row of the previous page; pagination takes strictly greater ones
	}
	if keyword != "" {
		// Tentative: alias substring fuzzy match (matched fields / case rules not finalized).
		// keyword has % / _ / \ escaped by escapeLikePattern, used with ESCAPE '\' to match only as a literal substring
		// (same as SearchMembers / SearchBlacklist); otherwise "%" or "_" would match every alias.
		q = q.Where(`m.alias LIKE ? ESCAPE '\'`, "%"+escapeLikePattern(keyword)+"%")
	} else if role != "" && role != "all" {
		q = q.Where("t.trait_type = ?", role)
	}

	// Hidden-member visibility predicate (three-state mode; same definition as SearchMembers): pushed down to SQL so that
	// LIMIT applies to the filtered set, avoiding distorted per-page capacity from "paginate first, filter later".
	//   hidden_only -> only is_hidden=true (owner/admin hidden view; the privilege-escalation check for ordinary members is in the service layer)
	//   non_hidden  -> only is_hidden=false (no exception for the caller themselves)
	//   not passed (default) -> ordinary members exclude other is_hidden=true (exception for the caller themselves); owner/admin see all
	switch mode {
	case "hidden_only":
		q = q.Where("m.is_hidden = true")
	case "non_hidden":
		q = q.Where("m.is_hidden = false")
	default:
		if !isPrivileged {
			q = q.Where("(m.is_hidden = false OR m.pubkey = ?)", callerPubkey)
		}
	}

	var rows []MemberListRow
	err := q.Order(sortKey).Limit(limit).Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s ListActiveMembersWithRole - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

// escapeLikePattern escapes the LIKE wildcards (\ % _) in keyword, used together with ILIKE ... ESCAPE '\'
// so that keyword matches only as a literal substring and is not widened by % / _. Escape order: \ first, then % _,
// to avoid double escaping.
func escapeLikePattern(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, "%", `\%`)
	s = strings.ReplaceAll(s, "_", `\_`)
	return s
}

func (r *MemberQuery) SearchMembers(
	ctx *apicontext.ApiContext,
	channelID, keyword, targetPubkey string,
	exact, isPrivileged bool,
	callerPubkey, mode string,
	offset, limit int,
) ([]MemberSearchRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// channel_members m
	//   LEFT JOIN mosavi_user.user_profile p (to get name/avatar; missing row -> COALESCE empty string)
	//   LEFT JOIN channel_member_traits t (role category)
	q := r.db.DB.WithContext(ctx.Context).
		Table("channel_members AS m").
		Select(`m.pubkey AS pubkey,
			COALESCE(t.trait_type, '') AS role,
			m.is_hidden AS is_hidden, m.alias AS alias,
			COALESCE(p.name, '') AS name, COALESCE(p.avatar, '') AS avatar`).
		Joins("LEFT JOIN "+model.EnvConfig.DBConfig.UserTable("user_profile")+" AS p ON p.pubkey = m.pubkey").
		Joins(`LEFT JOIN channel_member_traits AS t
			ON t.channel_id = m.channel_id AND t.pubkey = m.pubkey AND t.trait_category = 'role'`).
		Where("m.channel_id = ? AND m.left_at IS NULL", channelID)

	if exact {
		// Exact pubkey branch: locate by equality (ignoring the keyword substring).
		q = q.Where("m.pubkey = ?", targetPubkey)
	} else {
		// Substring branch: name (mosavi_user.user_profile) / alias (channel_members) ILIKE hit.
		// keyword has % / _ escaped by escapeLikePattern, used with ESCAPE '\' to match only as a literal substring.
		kw := "%" + escapeLikePattern(keyword) + "%"
		q = q.Where(`(p.name ILIKE ? ESCAPE '\' OR m.alias ILIKE ? ESCAPE '\')`, kw, kw)
	}

	// Hidden-member visibility predicate (three-state mode); also applied on top of both the exact-pubkey and substring branches:
	//   hidden_only -> only is_hidden=true (owner/admin hidden Tab; the privilege-escalation check for ordinary members is in the service layer)
	//   non_hidden  -> only is_hidden=false (**no exception for the caller themselves**: an @ mention cannot hit hidden members, including oneself)
	//   not passed (default) -> ordinary members exclude other is_hidden=true (exception for the caller themselves); owner/admin see all
	switch mode {
	case "hidden_only":
		q = q.Where("m.is_hidden = true")
	case "non_hidden":
		q = q.Where("m.is_hidden = false")
	default:
		if !isPrivileged {
			q = q.Where("(m.is_hidden = false OR m.pubkey = ?)", callerPubkey)
		}
	}

	var rows []MemberSearchRow
	err := q.Order("m.pubkey ASC").Offset(offset).Limit(limit).Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s SearchMembers - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *MemberQuery) SearchBlacklist(
	ctx *apicontext.ApiContext,
	channelID, keyword, targetPubkey string,
	exact bool,
	offset, limit int,
) ([]BlacklistSearchRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// channel_blacklist b LEFT JOIN mosavi_user.user_profile p (to get name/avatar; missing row -> COALESCE empty string).
	q := r.db.DB.WithContext(ctx.Context).
		Table("channel_blacklist AS b").
		Select(`b.pubkey AS pubkey,
			COALESCE(p.name, '') AS name, COALESCE(p.avatar, '') AS avatar,
			(EXTRACT(EPOCH FROM b.created_at) * 1000)::bigint AS blocked_at`).
		Joins("LEFT JOIN "+model.EnvConfig.DBConfig.UserTable("user_profile")+" AS p ON p.pubkey = b.pubkey").
		Where("b.channel_id = ?", channelID)

	if exact {
		// Exact pubkey branch: locate by equality (ignoring the name substring).
		q = q.Where("b.pubkey = ?", targetPubkey)
	} else {
		// Substring branch: only name (mosavi_user.user_profile) ILIKE hit; the blacklist does not search alias.
		// keyword has % / _ escaped by escapeLikePattern, used with ESCAPE '\' to match only as a literal substring.
		q = q.Where(`p.name ILIKE ? ESCAPE '\'`, "%"+escapeLikePattern(keyword)+"%")
	}

	var rows []BlacklistSearchRow
	err := q.Order("b.pubkey ASC").Offset(offset).Limit(limit).Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s SearchBlacklist - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

func (r *MemberQuery) GetMemberWithRole(ctx *apicontext.ApiContext, channelID, pubkey string) (*MemberListRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	q := r.db.DB.WithContext(ctx.Context).
		Table("channel_members AS m").
		Select(`m.channel_id AS channel_id, m.pubkey AS pubkey,
			COALESCE(t.trait_type, '') AS role,
			m.is_hidden AS is_hidden, m.alias AS alias, m.channel_seq AS channel_seq,
			(EXTRACT(EPOCH FROM m.joined_at) * 1000)::bigint AS joined_at,
			(EXTRACT(EPOCH FROM m.updated_at) * 1000)::bigint AS updated_at`).
		Joins(`LEFT JOIN channel_member_traits AS t
			ON t.channel_id = m.channel_id AND t.pubkey = m.pubkey AND t.trait_category = 'role'`).
		Where("m.channel_id = ? AND m.pubkey = ? AND m.left_at IS NULL", channelID, pubkey)

	var row MemberListRow
	err := q.Scan(&row).Error
	if err != nil {
		logger.Debugf("%s GetMemberWithRole - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	if row.Pubkey == "" {
		// Scan miss: returns a zero-value struct (rows=0); judged by an empty Pubkey.
		return nil, nil
	}
	return &row, nil
}

func (r *MemberQuery) FilterBlacklisted(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]bool)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var hits []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelBlacklist{}).
		Where("channel_id = ? AND pubkey IN ?", channelID, pubkeys).
		Pluck("pubkey", &hits).Error
	if err != nil {
		logger.Debugf("%s FilterBlacklisted - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, p := range hits {
		result[p] = true
	}
	return result, nil
}

// BlacklistRow is an API-018 blacklist row: pubkey + username group bucket + AlphabeticIndex pagination sort key.
type BlacklistRow struct {
	Pubkey  string
	Group   string `gorm:"column:member_group"` // username group bucket code (returned in the response so the frontend can draw group titles)
	SortKey string `gorm:"column:sort_key"`     // AlphabeticIndex cursor pagination anchor key
}

func (r *MemberQuery) ListBlacklist(ctx *apicontext.ApiContext, channelID, afterCursor, lang string, limit int) ([]BlacklistRow, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	// AlphabeticIndex: blacklist entries are users with no alias -> sorted by the username key (read directly from the Mosavi-Api-Service user_profile table):
	// pin -> fixed group order -> in-group romaji -> tie-break (pubkey); the cursor anchors on the sort key, so pagination is stable.
	groupExpr := "COALESCE(NULLIF(p.name_group, ''), chr(63))" // chr(63)='?', avoids gorm mistaking it for a placeholder
	romajiExpr := "COALESCE(p.name_romaji, '')"
	originalExpr := "COALESCE(p.name, '')" // the username is used for the code point tie-break (the blacklist has no alias)
	sortKey := alphabeticSortKeySQL("", groupExpr, romajiExpr, originalExpr, "bl.pubkey", lang)

	q := r.db.DB.WithContext(ctx.Context).
		Table("channel_blacklist AS bl").
		Select("bl.pubkey AS pubkey, "+groupExpr+" AS member_group, "+sortKey+" AS sort_key").
		Joins("LEFT JOIN "+model.EnvConfig.DBConfig.UserTable("user_profile")+" AS p ON p.pubkey = bl.pubkey").
		Where("bl.channel_id = ?", channelID)
	if afterCursor != "" {
		q = q.Where(sortKey+" > ?", afterCursor)
	}

	var rows []BlacklistRow
	err := q.Order(sortKey).Limit(limit).Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s ListBlacklist - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return rows, nil
}

// IsChannelActive tells whether the channel exists and is not dissolved (channels.deleted_at IS NULL).
func (r *MemberQuery) IsChannelActive(ctx *apicontext.ApiContext, channelID string) (bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var n int64
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.Channel{}).
		Where("id = ? AND deleted_at IS NULL", channelID).
		Count(&n).Error
	if err != nil {
		logger.Debugf("%s IsChannelActive - query failed: %v", constants.LogPrefixRepo, err)
		return false, err
	}
	return n > 0, nil
}

func (r *MemberQuery) FilterActiveMembers(ctx *apicontext.ApiContext, channelID string, pubkeys []string) (map[string]bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]bool)
	if len(pubkeys) == 0 {
		return result, nil
	}
	var hits []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey IN ? AND left_at IS NULL", channelID, pubkeys).
		Pluck("pubkey", &hits).Error
	if err != nil {
		logger.Debugf("%s FilterActiveMembers - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, p := range hits {
		result[p] = true
	}
	return result, nil
}

func (r *MemberQuery) ListActiveMemberPubkeys(ctx *apicontext.ApiContext, channelID string) ([]string, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	var pubkeys []string
	err := r.db.DB.WithContext(ctx.Context).
		Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND left_at IS NULL", channelID).
		Order("pubkey ASC").
		Pluck("pubkey", &pubkeys).Error
	if err != nil {
		logger.Debugf("%s ListActiveMemberPubkeys - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	return pubkeys, nil
}

func (r *MemberQuery) GetRequireApprovals(ctx *apicontext.ApiContext, pubkeys []string) (map[string]bool, error) {
	logger := log.WithTraceIds(ctx.GetTraceId(), ctx.GetRootTraceId())

	result := make(map[string]bool)
	if len(pubkeys) == 0 {
		return result, nil
	}
	// Reads mosavi_user.user_preferences.require_approval (moved into mosavi_user, owned by Mosavi-Api-Service;
	// after the materialized view was removed, read directly by cross-schema query within the same physical database; pubkeys with a missing row are not put in the map, and consumers fall back to false).
	var rows []struct {
		Pubkey          string
		RequireApproval bool
	}
	err := r.db.DB.WithContext(ctx.Context).
		Table(model.EnvConfig.DBConfig.UserTable("user_preferences")).
		Select("pubkey, COALESCE(require_approval, FALSE) AS require_approval").
		Where("pubkey IN ?", pubkeys).
		Scan(&rows).Error
	if err != nil {
		logger.Debugf("%s GetRequireApprovals - query failed: %v", constants.LogPrefixRepo, err)
		return nil, err
	}
	for _, row := range rows {
		result[row.Pubkey] = row.RequireApproval
	}
	return result, nil
}

func (r *MemberQuery) UpdateMemberAliasTx(tx *gorm.DB, channelID, pubkey, alias string) (int64, error) {
	// Use a map to force writing empty values (empty string = clear, avoiding gorm struct zero-value skipping);
	// updated_at is assigned now explicitly (not relying on autoUpdateTime, to keep consistent with audit/push ordering).
	// writing alias computes the AlphabeticIndex sort key / group immediately; an empty alias -> both columns left empty,
	// and when sorting, COALESCE(alias_*, user name_*) automatically takes the username key.
	var aliasRomaji, aliasGroup string
	if alias != "" {
		aliasRomaji, aliasGroup = alphabetic.Convert(alias)
	}
	res := tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NULL", channelID, pubkey).
		Updates(map[string]interface{}{
			"alias":        alias,
			"alias_romaji": aliasRomaji,
			"alias_group":  aliasGroup,
			"updated_at":   gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *MemberQuery) UpdateMemberHiddenTx(tx *gorm.DB, channelID, pubkey string, isHidden bool) (int64, error) {
	// is_hidden=false is the bool zero value, so a map is used to force the write (avoiding gorm struct zero-value skipping);
	// updated_at is assigned now explicitly (also serves as the API-032 since delta baseline).
	res := tx.Model(&modelgorm.ChannelMember{}).
		Where("channel_id = ? AND pubkey = ? AND left_at IS NULL", channelID, pubkey).
		Updates(map[string]interface{}{
			"is_hidden":  isHidden,
			"updated_at": gorm.Expr("NOW()"),
		})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

func (r *MemberQuery) CreateAuditLogTx(tx *gorm.DB, row *modelgorm.ChannelAuditLog) error {
	return tx.Create(row).Error
}

// GetActiveChannelByIDWithLockTx is the channel liveness check for RequireRoleEq (locked inside a transaction; a miss returns nil/nil).
func (r *MemberQuery) GetActiveChannelByIDWithLockTx(tx *gorm.DB, channelID string) (*modelgorm.Channel, error) {
	var row modelgorm.Channel
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND deleted_at IS NULL", channelID).First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

// GetRoleTraitTx is the role read for RequireRoleEq (inside a transaction; a miss returns nil/nil).
func (r *MemberQuery) GetRoleTraitTx(tx *gorm.DB, channelID, pubkey string) (*modelgorm.ChannelMemberTrait, error) {
	var row modelgorm.ChannelMemberTrait
	err := tx.Where("channel_id = ? AND pubkey = ? AND trait_category = ?", channelID, pubkey, "role").
		First(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}
