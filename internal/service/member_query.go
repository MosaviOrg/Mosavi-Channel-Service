package service

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nbd-wtf/go-nostr/nip19"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	relaynotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/relay"
	sbnotifier "github.com/MosaviOrg/Mosavi-Channel-Service/internal/service/switchboard"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/util/alphabetic"
)

// Member query default page size (API-024 default:20) and alias length limit (API-033).
const (
	defaultMemberListLimit = 20
	maxAliasRuneLen        = 50
	// profileFetchTimeout is the explicit timeout for relay enrichment on the API-018 read path (2s,
	// on timeout it degrades to empty name/avatar, so the go-common default 5s does not slow down the blacklist GET).
	profileFetchTimeout = 2 * time.Second
	// searchDefaultPageSize is the default page size of API-036 searchChannelMembers (API default:20).
	searchDefaultPageSize = 20
	// searchKeywordMaxRune is the rune limit of the API-036 keyword (API maxLength:80, compatible with full npub input).
	searchKeywordMaxRune = 80
	// searchThrottleInterval is the minimum interval of the server-side backstop throttle of the search endpoint (700 ms, shared by the search endpoints).
	searchThrottleInterval = 700 * time.Millisecond
)

// MemberQuery is the member query business use cases: channelMemberList / myContactList /
// updateMyAlias.
//
// Layering responsibility: permission check (active member check), hidden visibility merging, incremental return filtering,
// alias update cross-table business transaction (UPDATE alias + INSERT audit_log), push after the transaction commits
// (split by channel: the Switchboard channel is handled by sbNotifier, alias changes do not send Relay gray text).
type MemberQuery struct {
	repo           repo.MemberQueryRepository
	db             *infra.ChannelClient           // used for the UpdateMyAlias DoTx cross-table transaction
	sbNotifier     sbnotifier.MemberQueryNotifier // Switchboard channel Notifier
	profileFetcher relaynotifier.ProfileFetcher   // blacklist name/avatar pulled via relay kind:0
	Config         model.Env

	// searchThrottle is the server-side backstop throttle of the API-036 search endpoint (key pubkey+endpoint+channelId -> last request time).
	// Minimal in-memory implementation: no eviction, keys grow with active users (TTL/LRU eviction can be added on demand, not in this phase).
	searchThrottle *sync.Map
}

// NewMemberQueryService constructs the F-domain service (fx driven; dependencies are all interfaces to ease test mocking).
func NewMemberQueryService(
	r repo.MemberQueryRepository,
	db *infra.ChannelClient,
	sbNotifier sbnotifier.MemberQueryNotifier,
	profileFetcher relaynotifier.ProfileFetcher,
	cfg model.Env,
) *MemberQuery {
	return &MemberQuery{
		repo:           r,
		db:             db,
		sbNotifier:     sbNotifier,
		profileFetcher: profileFetcher,
		Config:         cfg,
		searchThrottle: &sync.Map{},
	}
}

// ChannelMemberList queries the channel member list (API-024, read-only, no transaction, no audit, no push).
//
// Flow: (1) parameters were already parsed and validated by the controller -> (2) permission check (caller is an active member, otherwise 7640) ->
// (3) read the caller's role (decides the default hidden visibility) -> (4) cursor decode -> (5) query limit+1 rows ->
// (6) hidden visibility + mode merging -> (7) assemble hasMore / nextCursor.
func (s *MemberQuery) ChannelMemberList(
	apiCtx *apicontext.ApiContext,
	channelID string,
	query req.ChannelMemberListQuery,
	callerPubkey string,
) (*res.ChannelMemberListData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s ChannelMemberList - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== permission check: the caller must be an active member of this channel =====
	active, err := s.repo.IsActiveMember(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("ChannelMemberList - active member check failed: %w", err))
	}
	if !active {
		logger.Debugf("%s ChannelMemberList - not an active member of the channel", constants.LogPrefixService)
		return nil, xerror.NotChannelMember
	}

	// ===== read the caller's role: decides the default hidden visibility behaviour =====
	callerRole, err := s.repo.GetMemberRole(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("ChannelMemberList - failed to read the caller's role: %w", err))
	}
	isPrivileged := callerRole == "owner" || callerRole == "admin"

	// ===== cursor decode (cursor-based paging) =====
	// the cursor is now anchored to the AlphabeticIndex sort key (opaque string), so paging is stable.
	afterCursor := ""
	if query.Cursor != "" {
		afterCursor, err = decodeCursorStr(query.Cursor)
		if err != nil {
			logger.Debugf("%s ChannelMemberList - cursor decode failed", constants.LogPrefixService)
			return nil, xerror.RequestParamsValidateError
		}
	}

	limit := query.Limit
	if limit <= 0 {
		limit = defaultMemberListLimit
	}

	// A non-empty keyword takes priority (role/mode are ignored).
	role := query.Role
	if query.Keyword != "" {
		role = ""
	}

	// ===== hidden visibility + mode merging (pushed down to the DB) =====
	// Ordinary members (not owner/admin): drop is_hidden=true entries; the caller's own
	// row (pubkey==caller) is an exception, always kept regardless of is_hidden and carries the isHidden flag
	// (the "memberList view self guarantee").
	// owner/admin: kept and carry the isHidden flag.
	// mode=hidden_only only takes effect for owner/admin; an ordinary member passing it is a privilege violation -> 7604.
	// mode=non_hidden keeps only is_hidden=false (tentative: the self x non_hidden interaction does not widen the scope).
	// When keyword is non-empty, mode is ignored.
	// The is_hidden-dimension filtering above is pushed down to SQL by the repo, so LIMIT applies to the filtered set and the page size stays stable.
	effectiveMode := query.Mode
	if query.Keyword != "" {
		effectiveMode = ""
	}
	// An ordinary member misusing the owner/admin-only hidden_only view -> insufficient permission.
	if effectiveMode == "hidden_only" && !isPrivileged {
		logger.Debugf("%s ChannelMemberList - ordinary member requested hidden_only without permission", constants.LogPrefixService)
		return nil, xerror.PermissionDeniedGeneric /* generic no-permission error */
	}

	// Fetch limit+1 rows to decide hasMore; anchored by the AlphabeticIndex sort key (afterCursor).
	// Hidden visibility was already pushed down in the repo by the three effectiveMode states, so the returned rows are the final display set.
	rows, err := s.repo.ListActiveMembersWithRole(apiCtx, channelID, role, query.Keyword, alphabetic.NormalizeLang(query.Lang), isPrivileged, callerPubkey, effectiveMode, afterCursor, limit+1)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("ChannelMemberList - member list query failed: %w", err))
	}

	filtered := make([]res.ChannelMember, 0, len(rows))
	for _, row := range rows {
		filtered = append(filtered, res.ChannelMember{
			ChannelId: row.ChannelID,
			Pubkey:    row.Pubkey,
			Role:      row.Role,
			IsHidden:  row.IsHidden,
			JoinedAt:  row.JoinedAt,
			Alias:     row.Alias,
			UpdatedAt: row.UpdatedAt,
		})
	}

	// ===== hasMore / nextCursor: decided from the number of rows returned by the DB (limit+1) =====
	// Hidden filtering was pushed down to the DB, rows is the filtered set, and the paging anchor matches the display set.
	hasMore := false
	var nextCursor *string
	if len(rows) > limit {
		hasMore = true
		c := encodeCursorStr(rows[limit-1].SortKey) // anchors to the AlphabeticIndex sort key
		nextCursor = &c
		// Truncate the display set to the original row range corresponding to this page's limit (the merged set corresponds in order).
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
	}
	fillMemberProfiles(apiCtx, s.db, filtered)

	return &res.ChannelMemberListData{
		MemberList: filtered,
		Limit:      limit,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// BlacklistList views the channel blacklist (API-018, read-only, no transaction, no audit, no push).
//
// Flow: (1) callerPubkey required -> (2) channel liveness check (IsChannelActive queries channels.deleted_at,
// disbanded / not found -> 7603) -> (3) permission check (read the caller role to judge owner/admin,
// non owner/admin is uniformly 7604) -> (4) cursor decode (string version, anchored to pubkey) ->
// (5) limit falls back to default 20 ->
// (6) query limit+1 rows -> (7) take the first limit rows, decide hasMore / nextCursor -> (8) relay pulls
// name/avatar (2s timeout / degrade to empty string on failure) -> (9) assemble the response.
func (s *MemberQuery) BlacklistList(
	apiCtx *apicontext.ApiContext,
	channelID string,
	query req.BlacklistListQuery,
	callerPubkey string,
) (*res.ChannelBlacklistListData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s BlacklistList - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== channel validity check: reject disbanded / non-existent channels (liveness check -> 7603) =====
	// Disbanding only soft-deletes channels.deleted_at and does not clear role traits, so channels must be queried (the IsActiveMember
	// liveness check cannot catch a disbanded one); not found / disbanded -> ChannelNotFound(7603), same contract as the write endpoints' LoadActiveChannelAndRequireRole.
	chActive, err := s.repo.IsChannelActive(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("BlacklistList - channel validity check failed: %w", err))
	}
	if !chActive {
		logger.Debugf("%s BlacklistList - channel does not exist / disbanded", constants.LogPrefixService)
		return nil, xerror.ChannelNotFound
	}

	// ===== permission check: only owner/admin can call (read the role to judge owner/admin) =====
	// Ordinary members / non-members have no role -> 7604.
	callerRole, err := s.repo.GetMemberRole(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("BlacklistList - failed to read the caller's role: %w", err))
	}
	if callerRole != "owner" && callerRole != "admin" {
		logger.Debugf("%s BlacklistList - not owner/admin, no permission (role=%q)", constants.LogPrefixService, callerRole)
		return nil, xerror.PermissionDeniedGeneric /* generic no-permission error */
	}

	// ===== cursor decode (anchored to the AlphabeticIndex sort key, opaque string) =====
	afterCursor := ""
	if query.Cursor != "" {
		afterCursor, err = decodeCursorStr(query.Cursor)
		if err != nil {
			logger.Debugf("%s BlacklistList - cursor decode failed", constants.LogPrefixService)
			return nil, xerror.RequestParamsValidateError
		}
	}

	limit := query.Limit
	if limit <= 0 {
		limit = defaultMemberListLimit
	}

	// Fetch limit+1 rows to decide hasMore; pages by the AlphabeticIndex sort key, with the cursor anchored to the sort key.
	rows, err := s.repo.ListBlacklist(apiCtx, channelID, afterCursor, alphabetic.NormalizeLang(query.Lang), limit+1)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("BlacklistList - blacklist query failed: %w", err))
	}

	// ===== hasMore / nextCursor: decided from the number of rows returned by the DB (limit+1) =====
	hasMore := false
	var nextCursor *string
	if len(rows) > limit {
		hasMore = true
		c := encodeCursorStr(rows[limit-1].SortKey) // anchor to the sort key of the limit-th row
		nextCursor = &c
		rows = rows[:limit] // truncate to this page's limit rows
	}

	pubkeys := make([]string, len(rows))
	for i, row := range rows {
		pubkeys[i] = row.Pubkey
	}

	// ===== relay pulls name/avatar (failure / timeout / missing degrades to empty string, does not block the main response) =====
	// The read path gets an explicit 2s timeout (profileFetchTimeout), so the go-common default 5s does not slow down the blacklist GET.
	fetchCtx, cancel := context.WithTimeout(apiCtx.Context, profileFetchTimeout)
	defer cancel()
	profiles := s.profileFetcher.FetchProfiles(fetchCtx, pubkeys)

	list := make([]res.ChannelBlacklistEntry, 0, len(rows))
	for _, row := range rows {
		p := profiles[row.Pubkey] // a missing entry is a zero-value NostrProfile (name/avatar empty strings)
		list = append(list, res.ChannelBlacklistEntry{
			Pubkey: row.Pubkey,
			Name:   p.Name,
			Avatar: p.Avatar,
		})
	}

	return &res.ChannelBlacklistListData{
		List:       list,
		Limit:      limit,
		HasMore:    hasMore,
		NextCursor: nextCursor,
	}, nil
}

// SearchChannelMembers searches members within a channel (API-036, read-only, no transaction, no audit, no push).
//
// Flow: (1) keyword trim validation -> (2) throttle (700ms, key pubkey+endpoint+channelId) -> (3) permission (active member,
// otherwise 7640) + read role to decide hidden visibility -> (4) page/pageSize fallback -> (5) keyword normalization to decide exact pubkey ->
// (6) repo search (channel_members LEFT JOIN mosavi_user.user_profile, fetch limit+1 to decide hasMore) ->
// (7) assemble matchedHighlights (application layer, empty array for an exact pubkey match).
func (s *MemberQuery) SearchChannelMembers(
	apiCtx *apicontext.ApiContext,
	channelID string,
	query req.SearchChannelMembersQuery,
	callerPubkey string,
) (*res.SearchChannelMembersData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s SearchChannelMembers - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== keyword: non-empty after trim, rune <= 80 (all whitespace -> 7400) =====
	keyword := strings.TrimSpace(query.Keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > searchKeywordMaxRune {
		logger.Debugf("%s SearchChannelMembers - keyword invalid (empty / too long)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}

	// ===== server-side backstop throttle: key pubkey+endpoint+channelId, minimum interval 700ms -> 7605 =====
	throttleKey := callerPubkey + "|members/search|" + channelID
	if !s.allowSearch(throttleKey) {
		throttledRequests.Warnf(logger, "%s SearchChannelMembers - throttled", constants.LogPrefixService)
		return nil, xerror.TooManyRequests
	}

	// ===== permission check: the caller must be an active member of this channel (non-member / blacklisted -> 7640) =====
	active, err := s.repo.IsActiveMember(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelMembers - active member check failed: %w", err))
	}
	if !active {
		logger.Debugf("%s SearchChannelMembers - not an active member of the channel", constants.LogPrefixService)
		return nil, xerror.NotChannelMember
	}

	// ===== read the caller's role: decides the hidden visibility predicate (owner/admin see all) =====
	callerRole, err := s.repo.GetMemberRole(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelMembers - failed to read the caller's role: %w", err))
	}
	isPrivileged := callerRole == "owner" || callerRole == "admin"

	// ===== mode permission check: hidden_only only for owner/admin (ordinary member violating -> 7604) =====
	// Same as API-024; non_hidden is available to everyone, when not passed the default visibility by role applies (the predicate belongs to the repo).
	// Note: the API-036 keyword is required, mode and keyword apply together (the API-024 keyword-takes-priority mutual exclusion is not followed).
	if query.Mode == "hidden_only" && !isPrivileged {
		logger.Debugf("%s SearchChannelMembers - ordinary member requested hidden_only without permission", constants.LogPrefixService)
		return nil, xerror.PermissionDenied
	}

	// ===== paging fallback: page defaults to 1, pageSize defaults to 20 (binding already limits to [1,100]) =====
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = searchDefaultPageSize
	}
	offset := (page - 1) * pageSize

	// ===== keyword normalization: a pubkey match (npub/64hex) -> exact branch, otherwise alias/name substring =====
	targetPubkey, isExact := normalizePubkey(keyword)

	// Fetch pageSize+1 rows to decide hasMore.
	rows, err := s.repo.SearchMembers(apiCtx, channelID, keyword, targetPubkey, isExact, isPrivileged, callerPubkey, query.Mode, offset, pageSize+1)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelMembers - search failed: %w", err))
	}

	hasMore := false
	if len(rows) > pageSize {
		hasMore = true
		rows = rows[:pageSize]
	}

	list := make([]res.ChannelMemberSearchItem, 0, len(rows))
	for _, row := range rows {
		item := res.ChannelMemberSearchItem{
			Pubkey:            row.Pubkey,
			Role:              row.Role,
			IsHidden:          row.IsHidden,
			Alias:             row.Alias,
			Name:              row.Name,
			Avatar:            row.Avatar,
			MatchedHighlights: []res.SearchHighlight{},
		}
		// Exact pubkey match: matchedHighlights is an empty array; otherwise compute the alias/name match ranges.
		if !isExact {
			if h, ok := computeHighlight("alias", row.Alias, keyword); ok {
				item.MatchedHighlights = append(item.MatchedHighlights, h)
			}
			if h, ok := computeHighlight("name", row.Name, keyword); ok {
				item.MatchedHighlights = append(item.MatchedHighlights, h)
			}
		}
		list = append(list, item)
	}

	return &res.SearchChannelMembersData{
		Page:     page,
		PageSize: pageSize,
		HasMore:  hasMore,
		List:     list,
	}, nil
}

// allowSearch is the search throttle gate: if less than 700ms since the key's last request, reject; otherwise record this time and let it through.
// Minimal in-memory implementation (sync.Map, no eviction); under concurrency two requests may both pass, acceptable as a backstop.
func (s *MemberQuery) allowSearch(key string) bool {
	now := time.Now()
	if v, ok := s.searchThrottle.Load(key); ok {
		if last, ok2 := v.(time.Time); ok2 && now.Sub(last) < searchThrottleInterval {
			return false
		}
	}
	s.searchThrottle.Store(key, now)
	return true
}

// normalizePubkey normalizes the keyword into a standard 64-character lowercase hex pubkey; on a match (npub or 64hex) returns
// (hex, true), otherwise ("", false). Used for the API-036/037 exact pubkey match decision.
func normalizePubkey(s string) (string, bool) {
	s = strings.TrimSpace(s)
	// 64-character hex: validate directly (hex.DecodeString checks character validity + length of 32 bytes).
	if len(s) == 64 {
		if _, err := hex.DecodeString(s); err == nil {
			return strings.ToLower(s), true
		}
	}
	// npub (bech32): decode to get the hex pubkey.
	if strings.HasPrefix(s, "npub1") {
		if prefix, data, err := nip19.Decode(s); err == nil && prefix == "npub" {
			if hexPub, ok := data.(string); ok && len(hexPub) == 64 {
				return strings.ToLower(hexPub), true
			}
		}
	}
	return "", false
}

// computeHighlight matches the keyword as a case-insensitive substring in text and returns the rune offset match range
// (start inclusive, end exclusive). Returns (zero value, false) when there is no match. Compared by rune, start/end are rune indexes.
func computeHighlight(field, text, keyword string) (res.SearchHighlight, bool) {
	tr := []rune(text)
	kr := []rune(keyword)
	if len(kr) == 0 || len(kr) > len(tr) {
		return res.SearchHighlight{}, false
	}
	lower := func(rs []rune) []rune {
		out := make([]rune, len(rs))
		for i, r := range rs {
			out[i] = unicode.ToLower(r)
		}
		return out
	}
	lt := lower(tr)
	lk := lower(kr)

	var ranges []res.SearchHighlightRange
	for i := 0; i+len(lk) <= len(lt); i++ {
		matched := true
		for j := 0; j < len(lk); j++ {
			if lt[i+j] != lk[j] {
				matched = false
				break
			}
		}
		if matched {
			ranges = append(ranges, res.SearchHighlightRange{Start: i, End: i + len(lk)})
			i += len(lk) - 1 // skip this match to avoid overlap
		}
	}
	if len(ranges) == 0 {
		return res.SearchHighlight{}, false
	}
	return res.SearchHighlight{Field: field, Ranges: ranges}, true
}

// SearchChannelBlacklist searches the channel blacklist (API-037, read-only, no transaction, no audit, no push).
//
// Flow: (1) keyword trim validation -> (2) throttle (700ms, key pubkey+endpoint+channelId) -> (3) channel liveness check
// (disbanded / not found -> 7603) -> (4) permission (role in {owner,admin}, otherwise 7604) -> (5) page/pageSize fallback ->
// (6) keyword normalization to decide exact pubkey -> (7) repo search (channel_blacklist LEFT JOIN mosavi_user.user_profile,
// fetch limit+1 to decide hasMore) -> (8) assemble matchedHighlights (name only, empty array for an exact pubkey match).
func (s *MemberQuery) SearchChannelBlacklist(
	apiCtx *apicontext.ApiContext,
	channelID string,
	query req.SearchChannelBlacklistQuery,
	callerPubkey string,
) (*res.SearchChannelBlacklistData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s SearchChannelBlacklist - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== keyword: non-empty after trim, rune <= 80 (all whitespace -> 7400) =====
	keyword := strings.TrimSpace(query.Keyword)
	if keyword == "" || utf8.RuneCountInString(keyword) > searchKeywordMaxRune {
		logger.Debugf("%s SearchChannelBlacklist - keyword invalid (empty / too long)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}

	// ===== server-side backstop throttle: key pubkey+endpoint+channelId, minimum interval 700ms -> 7605 =====
	throttleKey := callerPubkey + "|blacklist/search|" + channelID
	if !s.allowSearch(throttleKey) {
		throttledRequests.Warnf(logger, "%s SearchChannelBlacklist - throttled", constants.LogPrefixService)
		return nil, xerror.TooManyRequests
	}

	// ===== channel liveness check: disbanded / not found -> 7603 (same as API-018, placed before permission) =====
	chActive, err := s.repo.IsChannelActive(apiCtx, channelID)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelBlacklist - channel validity check failed: %w", err))
	}
	if !chActive {
		logger.Debugf("%s SearchChannelBlacklist - channel does not exist / disbanded", constants.LogPrefixService)
		return nil, xerror.ChannelNotFound
	}

	// ===== permission check: only owner/admin can call (ordinary member / non-member has no role -> 7604) =====
	callerRole, err := s.repo.GetMemberRole(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelBlacklist - failed to read the caller's role: %w", err))
	}
	if callerRole != "owner" && callerRole != "admin" {
		logger.Debugf("%s SearchChannelBlacklist - not owner/admin, no permission (role=%q)", constants.LogPrefixService, callerRole)
		return nil, xerror.PermissionDeniedGeneric /* generic no-permission error */
	}

	// ===== paging fallback: page defaults to 1, pageSize defaults to 20 (binding already limits to [1,100]) =====
	page := query.Page
	if page <= 0 {
		page = 1
	}
	pageSize := query.PageSize
	if pageSize <= 0 {
		pageSize = searchDefaultPageSize
	}
	offset := (page - 1) * pageSize

	// ===== keyword normalization: a pubkey match (npub/64hex) -> exact branch, otherwise name substring =====
	targetPubkey, isExact := normalizePubkey(keyword)

	// Fetch pageSize+1 rows to decide hasMore.
	rows, err := s.repo.SearchBlacklist(apiCtx, channelID, keyword, targetPubkey, isExact, offset, pageSize+1)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("SearchChannelBlacklist - search failed: %w", err))
	}

	hasMore := false
	if len(rows) > pageSize {
		hasMore = true
		rows = rows[:pageSize]
	}

	list := make([]res.ChannelBlacklistSearchItem, 0, len(rows))
	for _, row := range rows {
		item := res.ChannelBlacklistSearchItem{
			Pubkey:            row.Pubkey,
			Name:              row.Name,
			Avatar:            row.Avatar,
			BlockedAt:         row.BlockedAt,
			MatchedHighlights: []res.SearchHighlight{},
		}
		// Exact pubkey match: matchedHighlights is an empty array; otherwise compute the name match range (field is fixed to name).
		if !isExact {
			if h, ok := computeHighlight("name", row.Name, keyword); ok {
				item.MatchedHighlights = append(item.MatchedHighlights, h)
			}
		}
		list = append(list, item)
	}

	return &res.SearchChannelBlacklistData{
		Page:     page,
		PageSize: pageSize,
		HasMore:  hasMore,
		List:     list,
	}, nil
}

// MyContactList queries the channel-dimension features of the address book (API-029, read-only, no transaction, no audit, no push).
//
// Flow: (1) parameters were already parsed and validated by the controller -> (2) permission check (active member, otherwise 7640) ->
// (3) empty-array short circuit -> (4) three IN queries (blacklist / already members / require_approval) ->
// (5) merge per pubkey + incremental filtering (only return entries with at least one non-default item).
func (s *MemberQuery) MyContactList(
	apiCtx *apicontext.ApiContext,
	channelID string,
	pubkeys []string,
	callerPubkey string,
) (*res.MyContactListData, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s MyContactList - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== permission check: the caller must be an active member of this channel =====
	active, err := s.repo.IsActiveMember(apiCtx, channelID, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyContactList - active member check failed: %w", err))
	}
	if !active {
		logger.Debugf("%s MyContactList - not an active member of the channel", constants.LogPrefixService)
		return nil, xerror.NotChannelMember
	}

	// ===== empty-array short circuit =====
	if len(pubkeys) == 0 {
		return &res.MyContactListData{List: []res.ContactEntry{}}, nil
	}

	// Dedupe (tentative: 64-character lowercase HEX, search after deduping duplicates, does not affect merge semantics).
	uniq := make([]string, 0, len(pubkeys))
	seen := make(map[string]struct{}, len(pubkeys))
	for _, p := range pubkeys {
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		uniq = append(uniq, p)
	}

	blocked, err := s.repo.FilterBlacklisted(apiCtx, channelID, uniq)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyContactList - blacklist query failed: %w", err))
	}
	members, err := s.repo.FilterActiveMembers(apiCtx, channelID, uniq)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyContactList - already-member query failed: %w", err))
	}
	// requireApproval takes mosavi_user.user_preferences.require_approval (user level, missing row -> false).
	// Best-effort: on query failure it degrades to false for everyone (same contract as API-012 InviteMembers), does not block the address book.
	approvals, err := s.repo.GetRequireApprovals(apiCtx, uniq)
	if err != nil {
		logger.Warnf("%s MyContactList - require_approval query failed, degrading to false for everyone: %v", constants.LogPrefixService, err)
		approvals = nil
	}

	// ===== merge + incremental filtering: defaults isBlocked=false / alreadyMember=false /
	// requireApproval=false; only keep entries with at least one non-default item =====
	list := make([]res.ContactEntry, 0, len(uniq))
	for _, p := range uniq {
		isBlocked := blocked[p]
		alreadyMember := members[p]
		requireApproval := false
		if v, ok := approvals[p]; ok {
			requireApproval = v
		}
		if !isBlocked && !alreadyMember && !requireApproval {
			continue // all defaults, not returned (the client handles them with default values)
		}
		list = append(list, res.ContactEntry{
			Pubkey:          p,
			RequireApproval: requireApproval,
			IsBlocked:       isBlocked,
			AlreadyMember:   alreadyMember,
		})
	}

	return &res.MyContactListData{List: list}, nil
}

// UpdateMyAlias changes my alias in this channel (API-033, write endpoint).
//
// Flow: (1) parameters were already parsed by the controller (alias is *string) -> (2) business validation
// (nil -> 7400; length > 50 runes -> 7400) -> (3) pre-transaction permission check (active member) ->
// (4) business transaction (UPDATE alias + updated_at + INSERT audit_log) ->
// (5) after the transaction commits, Switchboard pushes updateMember to all channel members (including the caller's
// multiple devices). No Relay gray text is sent (alias changes are silent).
func (s *MemberQuery) UpdateMyAlias(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.UpdateMyAliasParams,
	callerPubkey string,
) (map[string]any, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s UpdateMyAlias - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// ===== business validation: alias two states =====
	// nil = not passed -> 7400 (required); non-nil pointing to "" = clear;
	// non-nil, non-empty, <= 50 runes and without control characters = set / change (rule defined by this repo).
	if params.Alias == nil {
		logger.Debugf("%s UpdateMyAlias - alias field missing", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}
	alias := *params.Alias
	if utf8.RuneCountInString(alias) > maxAliasRuneLen {
		logger.Debugf("%s UpdateMyAlias - alias too long (>%d runes)", constants.LogPrefixService, maxAliasRuneLen)
		return nil, xerror.RequestParamsValidateError
	}
	if containsControlChar(alias) {
		logger.Debugf("%s UpdateMyAlias - alias contains control characters (C0/DEL/C1)", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}

	// ===== audit payload (serialized before the transaction, to avoid the rollback cost of a marshal failure inside the transaction) =====
	payloadBytes, err := json.Marshal(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("UpdateMyAlias - audit payload serialization failed: %w", err))
	}

	// ===== business transaction: locked liveness check -> UPDATE alias + INSERT audit =====
	// All business validation of write endpoints is placed inside the transaction; lock the channel_members
	// row (FOR UPDATE, held until commit) to eliminate TOCTOU, same contract as addAdmins / removeAdmins.
	err = s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		// Locked liveness check (single-layer check, no role check needed)
		active, e := s.repo.IsActiveMemberWithLockTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "UpdateMyAlias - locked liveness check failed")
		}
		if !active {
			logger.Debugf("%s UpdateMyAlias - not an active member of the channel", constants.LogPrefixService)
			return xerror.NotChannelMember
		}

		// UPDATE channel_members.alias
		affected, e := s.repo.UpdateMemberAliasTx(tx, channelID, callerPubkey, alias)
		if e != nil {
			return e
		}
		if affected == 0 {
			// affected=0 inside the FOR UPDATE lock should theoretically not happen (the active row is already locked);
			// defensive fallback to 7640 (for DDL / test-phase edge scenarios).
			return xerror.NotChannelMember
		}

		// INSERT channel_audit_logs
		auditChannelID := channelID
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathUpdateMyAlias,
			Payload:        datatypes.JSON(payloadBytes),
			// id / created_at rely on DB defaults
		}
		return s.repo.CreateAuditLogTx(tx, auditRow)
	})
	if err != nil {
		// Business errors (xerror) are returned as is, other DB errors are classified as 7502.
		if xerror.IsBusiness(err) {
			return nil, err
		}
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("UpdateMyAlias - business transaction failed: %w", err))
	}

	// ===== push after the transaction commits: Switchboard channel (updateMember) =====
	// A single event: action=updateMember, audience = all channel members (including the caller's multiple devices, the SDK routes naturally by pubkey),
	// data={memberList:[the caller]} (same wire shape as addAdmins / removeAdmins, only memberList without
	// metadata, an alias change does not affect memberCount). The audience query calls
	// memberQueryRepo.ListActiveMemberPubkeys inside the impl.
	//
	// **No Relay gray text is sent** (alias changes are silent, following the Discord semantics where a server nickname change sends no
	// system message; alias changes are pushed only as the Switchboard updateMember event).
	//
	// After the transaction, read back the full MemberListRow (including role / is_hidden / joined_at / updated_at)
	// to build res.ChannelMember for the Notifier; name / avatar are backfilled via mosavi_user.user_profile.
	// A read-back failure is only logged and does not block the committed transaction (same contract as push failure), the push is skipped.
	row, rerr := s.repo.GetMemberWithRole(apiCtx, channelID, callerPubkey)
	if rerr != nil {
		logger.Warnf("%s UpdateMyAlias - ChannelMember read-back failed (push skipped): %v", constants.LogPrefixService, rerr)
	} else if row == nil {
		// Abnormal state: right after UpdateMemberAliasTx affected=1 the read-back misses, DB anomaly.
		logger.Warnf("%s UpdateMyAlias - ChannelMember read-back not found (push skipped): channel=%s pubkey=%s",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
	} else {
		member := &res.ChannelMember{
			ChannelId: row.ChannelID,
			Pubkey:    row.Pubkey,
			Role:      row.Role,
			IsHidden:  row.IsHidden,
			JoinedAt:  row.JoinedAt,
			Alias:     row.Alias,
			UpdatedAt: row.UpdatedAt,
		}
		fillMemberProfilePtrs(apiCtx, s.db, member)
		if pErr := s.sbNotifier.NotifyAliasUpdated(apiCtx, callerPubkey, member); pErr != nil {
			logger.Debugf("%s UpdateMyAlias - push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}

	// The response data is an empty object {} (the updated alias is delivered via the Switchboard push).
	return map[string]any{}, nil
}

// DisableMyHiddenInChannel API-035 turns off my hidden state in this channel.
//
// Flow: parameter validation (isHidden required and fixed to false) -> business transaction (locked liveness check 7640 ->
// RequireRoleEq: role equals member, owner/admin 7604 -> UPDATE is_hidden=false -> audit) ->
// after the transaction Switchboard updateMember (audience = the caller's own multiple devices). See
// API-035-disableMyHiddenInChannel.
func (s *MemberQuery) DisableMyHiddenInChannel(
	apiCtx *apicontext.ApiContext,
	channelID string,
	params req.DisableMyHiddenParams,
	callerPubkey string,
) (map[string]any, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s DisableMyHiddenInChannel - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// Parameter validation: isHidden is required and fixed to false (API enum). nil -> 7400; true -> 7400.
	if params.IsHidden == nil || *params.IsHidden {
		logger.Debugf("%s DisableMyHiddenInChannel - isHidden missing or not false", constants.LogPrefixService)
		return nil, xerror.RequestParamsValidateError
	}

	// Audit payload (serialized before the transaction, to avoid the rollback cost of a marshal failure inside the transaction).
	payload, err := marshalPayload(params)
	if err != nil {
		return nil, xerror.WithCause(xerror.InternalServerError, fmt.Errorf("DisableMyHiddenInChannel - audit payload serialization failed: %w", err))
	}

	// Business transaction: locked liveness check -> RequireRoleEq role equality -> UPDATE -> audit.
	err = s.db.DoTx(apiCtx, func(tx *gorm.DB) error {
		active, e := s.repo.IsActiveMemberWithLockTx(tx, channelID, callerPubkey)
		if e != nil {
			return stepErr(e, "DisableMyHiddenInChannel - locked liveness check failed")
		}
		if !active {
			logger.Debugf("%s DisableMyHiddenInChannel - not an active member of the channel", constants.LogPrefixService)
			return xerror.NotChannelMember
		}

		// RequireRoleEq: (1) channel liveness check (not found / disbanded -> 7603); (2) the role must be exactly member (owner/admin -> 7604).
		// The resolver uses this service's own repo (MemberQueryRepository implements ChannelRoleResolver,
		// same contract as 015 using memberRepo, no extra ChannelRepository injection).
		if _, _, e := RequireRoleEq(apiCtx, tx, channelID, callerPubkey, memberTraitLevel, s.repo); e != nil {
			return stepErr(e, "DisableMyHiddenInChannel - channel liveness / role check")
		}

		// UPDATE channel_members.is_hidden=false (idempotent, affected=1 means success).
		affected, e := s.repo.UpdateMemberHiddenTx(tx, channelID, callerPubkey, false)
		if e != nil {
			return e
		}
		if affected == 0 {
			// affected=0 inside the FOR UPDATE lock should theoretically not happen; defensive fallback to 7640.
			return xerror.NotChannelMember
		}

		// INSERT channel_audit_logs.
		auditChannelID := channelID
		auditRow := &modelgorm.ChannelAuditLog{
			OperatorPubkey: callerPubkey,
			ChannelID:      &auditChannelID,
			APIPath:        constants.AuditPathDisableMyHidden,
			Payload:        payload,
		}
		return s.repo.CreateAuditLogTx(tx, auditRow)
	})
	if err != nil {
		return nil, classifyDBError(err)
	}

	// Push after the transaction commits: Switchboard updateMember, audience = the caller's own multiple devices (NotifyHiddenDisabled).
	// Read back the full ChannelMember to build the push payload; read-back / push failures are only logged and do not block the committed transaction.
	row, rerr := s.repo.GetMemberWithRole(apiCtx, channelID, callerPubkey)
	if rerr != nil {
		logger.Warnf("%s DisableMyHiddenInChannel - ChannelMember read-back failed (push skipped): %v", constants.LogPrefixService, rerr)
	} else if row == nil {
		logger.Warnf("%s DisableMyHiddenInChannel - ChannelMember read-back not found (push skipped): channel=%s pubkey=%s",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
	} else {
		member := &res.ChannelMember{
			ChannelId: row.ChannelID,
			Pubkey:    row.Pubkey,
			Role:      row.Role,
			IsHidden:  row.IsHidden,
			JoinedAt:  row.JoinedAt,
			Alias:     row.Alias,
			UpdatedAt: row.UpdatedAt,
		}
		fillMemberProfilePtrs(apiCtx, s.db, member)
		if pErr := s.sbNotifier.NotifyHiddenDisabled(apiCtx, callerPubkey, member); pErr != nil {
			logger.Debugf("%s DisableMyHiddenInChannel - push failed (does not affect the committed transaction): %v", constants.LogPrefixService, pErr)
		}
	}

	// The response data is an empty object {}.
	return map[string]any{}, nil
}

// encodeCursorStr encodes a string sort key as an opaque cursor. Uses URL-safe unpadded base64 (-_, no +/=),
// so the cursor can be put directly into a query parameter without being broken by URL parsing (the sort key contains control characters and is long, which easily triggers +/).
func encodeCursorStr(s string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(s))
}

// decodeCursorStr decodes an opaque cursor into the sort key string; invalid base64 returns an error (-> 7400).
func decodeCursorStr(cursor string) (string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// containsControlChar reports whether a string contains control characters (API-033 alias rule defined by this repo).
// Rejected ranges: C0 `U+0000`-`U+001F` / DEL `U+007F` / C1 `U+0080`-`U+009F`.
// Allowed: emoji / ordinary Unicode / leading and trailing whitespace / zero-width characters.
func containsControlChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || (r >= 0x7F && r <= 0x9F) {
			return true
		}
	}
	return false
}

// ListActiveMemberPubkeys returns the pubkeys of all active members of a channel (internal service-to-service endpoint).
//
// Used by the push server to fetch the channel's offline members for message push fanout. No caller authentication / membership check is done
// (internal endpoint, private network only); a non-existent channel returns an empty list.
func (s *MemberQuery) ListActiveMemberPubkeys(apiCtx *apicontext.ApiContext, channelID string) ([]string, error) {
	pubkeys, err := s.repo.ListActiveMemberPubkeys(apiCtx, channelID)
	if err != nil {
		return nil, err
	}
	if pubkeys == nil {
		pubkeys = []string{}
	}
	return pubkeys, nil
}
