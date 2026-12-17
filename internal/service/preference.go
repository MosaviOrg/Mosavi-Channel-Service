package service

import (
	"encoding/json"
	"fmt"
	"sort"

	"gorm.io/datatypes"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	modelgorm "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/gorm"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// API-032 paging defaults (from the API query schema).
const (
	defaultMyChannelPage     = 1
	defaultMyChannelPageSize = 20
)

// trait_type of the owner / admin roles.
const (
	roleTraitTypeOwner = "owner"
	roleTraitTypeAdmin = "admin"
)

// Preference is the channel preference business use cases: myChannelList (API-032, reused via InternalMyChannelList).
// Read-only query (no transaction, no audit, no push).
type Preference struct {
	preferenceRepo repo.PreferenceRepository
	db             *infra.ChannelClient // MyChannelList reads mosavi_user.user_profile via fillMemberProfiles
	linkGuard      *LinkGuard           // automatic code rotation (injected by fx.Invoke; nil = current behaviour)
	Config         model.Env
}

// NewPreferenceService constructs the Preference service (fx driven; depends on interfaces to ease test mocking).
func NewPreferenceService(
	preferenceRepo repo.PreferenceRepository,
	db *infra.ChannelClient,
	cfg model.Env,
) *Preference {
	return &Preference{
		preferenceRepo: preferenceRepo,
		db:             db,
		Config:         cfg,
	}
}

// myChannelEntry is the intermediate structure for merged sorting: metadata entries and member entries are interleaved,
// with the sort key unified as channel_members.updated_at (the change time of "my view of that channel").
type myChannelEntry struct {
	sortKey  int64 // sort key (milliseconds): metadata entry = channels.updated_at; member entry = channel_members.updated_at
	isMeta   bool  // true = metadata entry; false = member entry
	metadata *res.ChannelMetadata
	member   *res.ChannelMemberWithState
}

// channelID returns the channel ID the entry belongs to, used as a deterministic tiebreaker in merged sorting (P3).
func (e myChannelEntry) channelID() string {
	if e.isMeta {
		if e.metadata != nil {
			return e.metadata.ChannelId
		}
		return ""
	}
	if e.member != nil {
		return e.member.ChannelId
	}
	return ""
}

// pubkey returns the pubkey of a member entry (always "" for a metadata entry), as the final key of merged sorting:
// multiple member entries of the same channel in the same millisecond (e.g. an owner transfer bumping two people at once, batch admin appointment / revocation) are ordered by it.
func (e myChannelEntry) pubkey() string {
	if !e.isMeta && e.member != nil {
		return e.member.Pubkey
	}
	return ""
}

// MyChannelList pulls my channel list (API-032).
//
// Incremental sync: fetch "my related" channels (including left ones) by channel_members.updated_at>since;
// judge state per channel (active/disbanded/isBlocked); metadata entries and member entries are
// merged into one incremental result set, paged page-based in ascending updatedAt, then split into
// metadataList / memberList. Read-only, no transaction, no audit, no push.
func (s *Preference) MyChannelList(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	query req.MyChannelListQuery,
) (*res.MyChannelList, error) {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if callerPubkey == "" {
		logger.Debugf("%s MyChannelList - missing pubkey", constants.LogPrefixService)
		return nil, xerror.InvalidPubKey
	}

	// Paging default normalization (0/absent -> page=1, pageSize=20); out-of-range values were already intercepted by the controller.
	// Use *int pointers to distinguish "not passed" from "passed a zero value": nil (not passed) takes the default;
	// a passed 0 is already intercepted by the controller binding (min=1) returning 7400 and never reaches here.
	page := defaultMyChannelPage
	if query.Page != nil {
		page = *query.Page
	}
	pageSize := defaultMyChannelPageSize
	if query.PageSize != nil {
		pageSize = *query.PageSize
	}

	// incremental sync is the main path through which members get linkCode (the client shares using the locally cached code).
	// Before the cursor and incremental query, rotate codes about to expire and bump channels.updated_at, so this response already delivers the new code;
	// best-effort, failures do not affect sync. No DB query when expiry is off.
	if _, ok := s.linkGuard.staleBefore(); ok {
		if ids, e := s.preferenceRepo.ListActiveChannelIDs(apiCtx, callerPubkey); e != nil {
			logger.Warnf("%s MyChannelList - failed to query active channelIDs before code rotation (ignored): %v", constants.LogPrefixService, e)
		} else {
			s.linkGuard.RefreshChannels(apiCtx, ids)
		}
	}

	// === max updatedAt cursor of the full view ===
	// The time point must precede the incremental query: any concurrent change after it has an updated_at greater than this value, and the client using
	// this value as the next since will not miss deltas. Computed independently of the incremental result set (the cursor must
	// not go backwards when the delta is empty; old rows of leavers do not enter selfChanged but still take part in this comparison).
	maxUpdatedAt, err := s.preferenceRepo.GetMyViewMaxUpdatedAt(apiCtx, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query max updated_at of the full view: %w", err))
	}

	// === channel discovery (L2, since filter) ===
	// Q_selfchanged: self's own changed rows (including leavers), drives self entries + metadata of channels self left.
	selfChanged, err := s.preferenceRepo.ListMyMembershipsSince(apiCtx, callerPubkey, query.Since)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query self memberships: %w", err))
	}
	// Q_active: IDs of self's currently active channels (bounds the scan range for others' changes; fetches IDs only, lightweight).
	activeIDs, err := s.preferenceRepo.ListActiveChannelIDs(apiCtx, callerPubkey)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query active channelIDs: %w", err))
	}
	if len(selfChanged) == 0 && len(activeIDs) == 0 {
		return &res.MyChannelList{
			Page:         page,
			PageSize:     pageSize,
			HasMore:      false,
			MaxUpdatedAt: maxUpdatedAt,
			MetadataList: []res.ChannelMetadata{},
			MemberList:   []res.ChannelMemberWithState{},
		}, nil
	}
	activeSet := make(map[string]struct{}, len(activeIDs))
	for _, id := range activeIDs {
		activeSet[id] = struct{}{}
	}

	// metadata candidate channels = self's active channels union channels of self's changed rows.
	metaChannelSet := make(map[string]struct{}, len(activeIDs)+len(selfChanged))
	for _, id := range activeIDs {
		metaChannelSet[id] = struct{}{}
	}
	selfChangedChannels := make([]string, 0, len(selfChanged))
	for _, m := range selfChanged {
		if _, ok := metaChannelSet[m.ChannelID]; !ok {
			metaChannelSet[m.ChannelID] = struct{}{}
		}
		selfChangedChannels = append(selfChangedChannels, m.ChannelID)
	}
	metaChannelIDs := make([]string, 0, len(metaChannelSet))
	for id := range metaChannelSet {
		metaChannelIDs = append(metaChannelIDs, id)
	}

	// Batch read channel metadata (only used by metadata; self entries do not depend on the channel row).
	channels, err := s.preferenceRepo.GetChannelsByIDs(apiCtx, metaChannelIDs)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query channels: %w", err))
	}
	channelByID := make(map[string]modelgorm.Channel, len(channels))
	for _, c := range channels {
		channelByID[c.ID] = c
	}

	// self's changed rows indexed by channelID (used by the metadata loop to judge self's leaving snapshot;
	// self has at most one row per channel, guaranteed by uk_channel_members_channel_pubkey).
	selfMemberByChannel := make(map[string]modelgorm.ChannelMember, len(selfChanged))
	for _, m := range selfChanged {
		selfMemberByChannel[m.ChannelID] = m
	}

	// blacklist of the channels self changed (self entries judge blocked).
	blacklistedIDs, err := s.preferenceRepo.ListBlacklistedChannelIDs(apiCtx, callerPubkey, selfChangedChannels)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query blacklist: %w", err))
	}
	blacklisted := make(map[string]struct{}, len(blacklistedIDs))
	for _, id := range blacklistedIDs {
		blacklisted[id] = struct{}{}
	}

	// Q_memberchanged: active member rows with updated_at>since in self's active channels (others' changes).
	changedMembers, err := s.preferenceRepo.ListChangedMembersByChannels(apiCtx, activeIDs, query.Since)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query changed members: %w", err))
	}
	// Q_traits: role traits of self's active channels (self role + others' role decision).
	roleByChannelPubkey, err := s.roleMapByChannels(apiCtx, activeIDs)
	if err != nil {
		return nil, err
	}

	// first sync (since<=0) only returns channels with "self state=joined and disbanded=false" -
	// the client has no local cache on first sync, so there is no need to deliver leaving (left/removed/blocked) and disbanded history; these are only delivered in
	// incremental sync (since>0) for the client to correct gray state / removal (per the API-032 contract).
	// MQ-4 boundary (channel disbanded but self not detached) is excluded by "disbanded=false takes priority".
	firstSync := query.Since <= 0
	firstSyncEligible := func(channelID string) bool {
		_, active := activeSet[channelID]
		_, blocked := blacklisted[channelID]
		ch, has := channelByID[channelID]
		return active && !blocked && has && ch.DeletedAt == nil
	}

	entries := make([]myChannelEntry, 0, len(selfChanged)+len(changedMembers))

	// --- metadata entries (pure ChannelMetadata, state wrapper removed; including complete blocked, OQ-2) ---
	// emit rule (MQ-1): when since<=0 always emit in full; otherwise emit by channels.updated_at>since (including disbanded).
	for _, channelID := range metaChannelIDs {
		ch, hasChannel := channelByID[channelID]
		disbanded := !hasChannel || ch.DeletedAt != nil

		// self left (left/removed/blocked) and the channel is not disbanded -> metadata returns the left_info
		// snapshot of the leaving moment (frozen at the moment of leaving), not the latest state of the live row. Discovery is driven by self's leaving member row (left_at,
		// i.e. the rows in selfChanged with updated_at>since), so the snapshot can be emitted even if the channel has no further changes after leaving
		// (self's row alone triggers it). Decision order: disbanded first (disbanded uses the live row and emits disbanded=true) > snapshot available
		// (left_at non-null and the metadata channelId embedded in left_info non-empty) > missing/incomplete falls back to the live row.
		// First sync (firstSync) already filtered leaving/disbanded channels earlier, so it short-circuits here with !firstSync.
		if !firstSync && !disbanded {
			if selfRow, ok := selfMemberByChannel[channelID]; ok && selfRow.LeftAt != nil {
				if snap, ok := leftInfoMetadataOf(selfRow.LeftInfo); ok {
					snap.UpdatedAt = selfRow.LeftAt.UnixMilli() // overwrite with the leaving moment (inside the snapshot it is the old value before leaving)
					snap.LinkCode = ""                          // set to empty on read-side delivery
					snap.MemberCount = 0                        // member count of the leaving snapshot is always 0 (fallback overriding existing rows with real counts)
					snap.Disbanded = false                      // this branch's channel is not disbanded
					entries = append(entries, myChannelEntry{
						sortKey:  selfRow.LeftAt.UnixMilli(), // same moment as self's leaving member entry (left_at==updated_at)
						isMeta:   true,
						metadata: &snap,
					})
					continue
				}
			}
		}

		var meta res.ChannelMetadata
		var metaUpdatedAt int64
		if hasChannel {
			meta = s.buildChannelMetadata(apiCtx, ch, disbanded)
			metaUpdatedAt = ch.UpdatedAt.UnixMilli()
		} else {
			meta = res.ChannelMetadata{ChannelId: channelID, Disbanded: true}
		}
		// follow-up: when self left (not disbanded) and falls back to the live row, memberCount / linkCode still follow the contract
		// always 0 / always empty (reaching here with non-null left_at = an existing leaver row whose snapshot is unavailable; the snapshot-available case already
		// continues in the branch above; name etc. have no snapshot to freeze and keep the live row - compromise for existing rows).
		if !disbanded {
			if selfRow, ok := selfMemberByChannel[channelID]; ok && selfRow.LeftAt != nil {
				meta.MemberCount = 0
				meta.LinkCode = ""
			}
		}
		var emit bool
		if firstSync {
			emit = firstSyncEligible(channelID) // first sync only joined, active, non-disbanded channels
		} else {
			emit = hasChannel && metaUpdatedAt > query.Since
		}
		if emit {
			metaCopy := meta
			entries = append(entries, myChannelEntry{
				sortKey:  metaUpdatedAt, // MQ-2: sort key = channels.updated_at (= returned date)
				isMeta:   true,
				metadata: &metaCopy,
			})
		}
	}

	// --- self member entries (from Q_selfchanged: emitted only when self really changed) ---
	for _, m := range selfChanged {
		// first sync skips self rows that left / were blocked / disbanded, keeping only state=joined.
		if firstSync && !firstSyncEligible(m.ChannelID) {
			continue
		}
		_, isBlocked := blacklisted[m.ChannelID]
		_, isActive := activeSet[m.ChannelID]
		ch, hasChannel := channelByID[m.ChannelID]
		disbanded := !hasChannel || ch.DeletedAt != nil
		// selfActive must exclude disbanded channels (MQ-3/MQ-4): disbanding does not touch member rows, self left_at may still be
		// NULL, but then the self-only semantics apply (role=member, traits not fetched, others not emitted).
		selfActive := isActive && !isBlocked && !disbanded
		role := "member" // left / blocked / disbanded -> self-only, role takes member (OQ-3/MQ-4)
		if selfActive {
			if r, ok := roleByChannelPubkey[m.ChannelID][callerPubkey]; ok {
				role = r
			}
		}
		selfEntry := res.ChannelMemberWithState{
			ChannelMember: res.ChannelMember{
				ChannelId: m.ChannelID,
				Pubkey:    callerPubkey,
				Role:      role,
				IsHidden:  m.IsHidden,
				JoinedAt:  m.JoinedAt.UnixMilli(),
				Alias:     m.Alias,
				UpdatedAt: m.UpdatedAt.UnixMilli(),
			},
			State: selfMemberState(isBlocked, m),
		}
		entries = append(entries, myChannelEntry{
			sortKey: m.UpdatedAt.UnixMilli(),
			isMeta:  false,
			member:  &selfEntry,
		})
	}

	// --- other members' entries (from Q_memberchanged, excluding self) ---
	// Extracted objects: owner + all admins + ordinary members with an alias, state is always joined (active channel left_at IS NULL).
	for _, m := range changedMembers {
		if m.Pubkey == callerPubkey {
			continue // self was already handled by Q_selfchanged, avoid duplicates
		}
		// Disbanded channels do not emit other members' entries (MQ-3): disbanded is expressed by metadata.disbanded.
		if ch, ok := channelByID[m.ChannelID]; !ok || ch.DeletedAt != nil {
			continue
		}
		// first sync only joined, active, non-disbanded channels (defends the blocked-active boundary).
		if firstSync && !firstSyncEligible(m.ChannelID) {
			continue
		}
		role, isRole := roleByChannelPubkey[m.ChannelID][m.Pubkey]
		if !isRole {
			// Ordinary members without alias are not included by default (steady-state contract). Exception:
			// an existing member who drops out of the deliverable set this time (stepped-down owner/admin, cleared alias) must have the changed row delivered,
			// and the client upserts by pubkey to correct the old owner/admin/alias in the local cache. joined_at<=since
			// excludes new joiners (a new joiner without alias is not delivered, covered by memberCount, CASE-007);
			// first sync (firstSync) keeps the steady-state contract and does not deliver.
			if m.Alias == "" && (firstSync || m.JoinedAt.UnixMilli() > query.Since) {
				continue
			}
			role = "member"
		}
		mem := res.ChannelMemberWithState{
			ChannelMember: res.ChannelMember{
				ChannelId: m.ChannelID,
				Pubkey:    m.Pubkey,
				Role:      role,
				IsHidden:  m.IsHidden,
				JoinedAt:  m.JoinedAt.UnixMilli(),
				Alias:     m.Alias,
				UpdatedAt: m.UpdatedAt.UnixMilli(),
			},
			State: res.MemberStateJoined,
		}
		memCopy := mem
		entries = append(entries, myChannelEntry{
			sortKey: m.UpdatedAt.UnixMilli(),
			isMeta:  false,
			member:  &memCopy,
		})
	}

	// --- other members' leaving entries (a member who was owner/admin/had an alias leaves, deliver the leaving state to correct) ---
	// Contract 03: among others leaving, those the "client may have cached individually" (were owner/admin/had an alias) get one leaving change row delivered,
	// and the client removes / grays out by pubkey; an ordinary member without alias leaving is not delivered (no individual cache, covered by memberCount).
	// state is distinguished left/removed/blocked by left_info.left_reason (same contract as self). Incremental only (since>0)
	// delivery, not included in first sync. Criterion "was": left_info.role in {owner,admin} (the detach snapshot is retained,
	// write side) or alias<>'' (leaving does not clear alias, it stays on the row).
	if !firstSync {
		leftMembers, e := s.preferenceRepo.ListLeftMembersByChannels(apiCtx, activeIDs, query.Since)
		if e != nil {
			return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("MyChannelList - failed to query left members: %w", e))
		}
		for _, m := range leftMembers {
			if m.Pubkey == callerPubkey {
				continue // self leaving is handled by Q_selfchanged, avoid duplicates
			}
			// Disbanded channels do not emit other members' entries (MQ-3): disbanded is expressed by metadata.disbanded.
			if ch, ok := channelByID[m.ChannelID]; !ok || ch.DeletedAt != nil {
				continue
			}
			formerRole := leftInfoRoleOf(m.LeftInfo)
			// Only deliver those who were deliverable objects; an ordinary member without alias leaving is not delivered (the client has no individual cache).
			if formerRole != roleTraitTypeOwner && formerRole != roleTraitTypeAdmin && m.Alias == "" {
				continue
			}
			role := formerRole
			if role == "" {
				role = "member" // matched only by alias (was an ordinary member with an alias)
			}
			// Leaving state is distinguished by left_reason (same contract as self): removed = removed / blocked = blocked /
			// others (left or missing) = voluntary quit.
			state := res.MemberStateLeft
			switch leftReasonOf(m.LeftInfo) {
			case res.LeftReasonRemoved:
				state = res.MemberStateRemoved
			case res.LeftReasonBlocked:
				state = res.MemberStateBlocked
			}
			mem := res.ChannelMemberWithState{
				ChannelMember: res.ChannelMember{
					ChannelId: m.ChannelID,
					Pubkey:    m.Pubkey,
					Role:      role,
					IsHidden:  m.IsHidden,
					JoinedAt:  m.JoinedAt.UnixMilli(),
					Alias:     m.Alias,
					UpdatedAt: m.UpdatedAt.UnixMilli(),
				},
				State: state,
			}
			memCopy := mem
			entries = append(entries, myChannelEntry{
				sortKey: m.UpdatedAt.UnixMilli(),
				isMeta:  false,
				member:  &memCopy,
			})
		}
	}

	// Merged sort: ascending by updatedAt (small to large). Equal keys need a deterministic total order - otherwise when page-based
	// paging rebuilds the result set across requests the tie order drifts (metaChannelIDs comes from map iteration, which is random),
	// causing entries to be missed / duplicated across pages (P3; after the member count changes the metadata and the sortKey of the member rows in the same transaction
	// have the same value, so ties are frequent). Secondary = channelID, tertiary = metadata before member.
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].sortKey != entries[j].sortKey {
			return entries[i].sortKey < entries[j].sortKey
		}
		if ci, cj := entries[i].channelID(), entries[j].channelID(); ci != cj {
			return ci < cj
		}
		if entries[i].isMeta != entries[j].isMeta {
			return entries[i].isMeta // metadata before member
		}
		return entries[i].pubkey() < entries[j].pubkey()
	})

	// page-based paging (hasMore = total > page*pageSize).
	total := len(entries)
	hasMore := total > page*pageSize
	start := (page - 1) * pageSize
	end := start + pageSize
	if start > total {
		start = total
	}
	if end > total {
		end = total
	}
	pageEntries := entries[start:end]

	metadataList := make([]res.ChannelMetadata, 0, len(pageEntries))
	memberList := make([]res.ChannelMemberWithState, 0, len(pageEntries))
	for _, e := range pageEntries {
		if e.isMeta {
			metadataList = append(metadataList, *e.metadata)
		} else {
			memberList = append(memberList, *e.member)
		}
	}
	// name/avatar backfill: take the embedded ChannelMember pointer and reuse fillMemberProfilePtrs (written in place).
	profilePtrs := make([]*res.ChannelMember, 0, len(memberList))
	for i := range memberList {
		profilePtrs = append(profilePtrs, &memberList[i].ChannelMember)
	}
	fillMemberProfilePtrs(apiCtx, s.db, profilePtrs...)

	return &res.MyChannelList{
		Page:         page,
		PageSize:     pageSize,
		HasMore:      hasMore,
		MaxUpdatedAt: maxUpdatedAt,
		MetadataList: metadataList,
		MemberList:   memberList,
	}, nil
}

// buildChannelMetadata assembles the full ChannelMetadata (memberCount derived by COUNT,
// same contract as API-002, does not read the channels cache column). disbanded is passed through from the argument.
func (s *Preference) buildChannelMetadata(
	apiCtx *apicontext.ApiContext,
	ch modelgorm.Channel,
	disbanded bool,
) res.ChannelMetadata {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	// memberCount of a disbanded channel is always 0 (contract schema "should be 0 after the channel is disbanded",
	// same contract as the API-009 disband response); disbanding does not clear member rows and COUNT would give a non-zero value, so it is not queried.
	memberCount := 0
	if !disbanded {
		var err error
		memberCount, err = s.preferenceRepo.CountActiveMembers(apiCtx, ch.ID)
		if err != nil {
			// A derivation failure does not block the whole response: memberCount degrades to 0 with a warning.
			logger.Warnf("%s buildChannelMetadata - memberCount derivation failed (degraded to 0): %v", constants.LogPrefixService, err)
			memberCount = 0
		}
	}
	// For a disbanded channel (including non-null channels.deleted_at, caller LeftAt already detached) linkCode is
	// always an empty string: same contract as the isBlocked minimal metadata (API-032 test case
	// assertion table / "invalid state returns linkCode: \"\""),
	// and channel_invite_links has no revoke linked to channels soft delete, so a read-back would leak an already invalid link.
	var linkCode string
	if !disbanded {
		var err error
		linkCode, err = s.preferenceRepo.GetLinkCodeByChannelID(apiCtx, ch.ID)
		if err != nil {
			// A read-back failure does not block the whole response: linkCode degrades to an empty string with a warning.
			logger.Warnf("%s buildChannelMetadata - linkCode read-back failed (degraded to empty string): %v", constants.LogPrefixService, err)
			linkCode = ""
		}
	}
	return res.ChannelMetadata{
		ChannelId:           ch.ID,
		Name:                ch.Name,
		Description:         ch.Description,
		Avatar:              ch.AvatarURL,
		Announcement:        ch.Announcement,
		MemberCount:         memberCount,
		PublicSearchEnabled: ch.IsSearchable,
		AllMuted:            ch.IsMuted,
		Disbanded:           disbanded,
		CreatedAt:           ch.CreatedAt.UnixMilli(),
		UpdatedAt:           ch.UpdatedAt.UnixMilli(),
		LinkCode:            linkCode,
	}
}

// roleMapByChannels batch fetches the role traits of the given channel set and assembles channelID -> (pubkey -> role).
// When the same pubkey has both owner/admin, owner takes priority. Used for self role value + others' owner/admin decision.
func (s *Preference) roleMapByChannels(
	apiCtx *apicontext.ApiContext,
	channelIDs []string,
) (map[string]map[string]string, error) {
	traits, err := s.preferenceRepo.ListRoleTraitsByChannels(apiCtx, channelIDs)
	if err != nil {
		return nil, xerror.WithCause(xerror.DatabaseExecutionError, fmt.Errorf("roleMapByChannels - failed to query role traits: %w", err))
	}
	m := make(map[string]map[string]string, len(channelIDs))
	for _, t := range traits {
		byPubkey := m[t.ChannelID]
		if byPubkey == nil {
			byPubkey = make(map[string]string)
			m[t.ChannelID] = byPubkey
		}
		// If the same pubkey has both owner/admin, owner takes priority.
		if t.TraitType == roleTraitTypeOwner {
			byPubkey[t.Pubkey] = roleTraitTypeOwner
		} else if t.TraitType == roleTraitTypeAdmin {
			if byPubkey[t.Pubkey] != roleTraitTypeOwner {
				byPubkey[t.Pubkey] = roleTraitTypeAdmin
			}
		}
	}
	return m, nil
}

// selfMemberState derives self's member state in a channel (section 5).
// Only used for the self-only path (disbanded / left / blocked).
// Priority: blocked (channel_blacklist has a row) > joined (left_at IS NULL, including the boundary where the channel is disbanded but
// self has not left, MQ-4) > removed (left_reason=removed) > left (the rest, including no left_reason, OQ-4).
func selfMemberState(isBlocked bool, m modelgorm.ChannelMember) string {
	switch {
	case isBlocked:
		return res.MemberStateBlocked
	case m.LeftAt == nil:
		return res.MemberStateJoined
	case leftReasonOf(m.LeftInfo) == res.LeftReasonRemoved:
		return res.MemberStateRemoved
	default:
		return res.MemberStateLeft
	}
}

// leftReasonOf parses left_reason from left_info (datatypes.JSON).
// Missing / parse failure returns "" (selfMemberState falls back to the default left).
func leftReasonOf(leftInfo datatypes.JSON) string {
	if len(leftInfo) == 0 {
		return ""
	}
	var li struct {
		LeftReason string `json:"left_reason"`
	}
	if err := json.Unmarshal(leftInfo, &li); err != nil {
		return ""
	}
	return li.LeftReason
}

// leftInfoRoleOf parses role from left_info (datatypes.JSON) (the member's role before leaving).
// Missing (old data) / parse failure returns "" (the caller falls back to the alias decision).
func leftInfoRoleOf(leftInfo datatypes.JSON) string {
	if len(leftInfo) == 0 {
		return ""
	}
	var li struct {
		Role string `json:"role"`
	}
	if err := json.Unmarshal(leftInfo, &li); err != nil {
		return ""
	}
	return li.Role
}

// leftInfoMetadataOf parses the ChannelMetadata snapshot of the leaving moment from left_info (datatypes.JSON)
// Missing / parse failure / incomplete snapshot returns (zero value, false),
// and the caller falls back to reading the live row. The "incomplete" criterion: the embedded metadata is null / zero value -
// which lands as an empty channelId (old data that only stored left_reason with no metadata snapshot deserializes to this state).
func leftInfoMetadataOf(leftInfo datatypes.JSON) (res.ChannelMetadata, bool) {
	if len(leftInfo) == 0 {
		return res.ChannelMetadata{}, false
	}
	var li res.LeftInfo
	if err := json.Unmarshal(leftInfo, &li); err != nil {
		return res.ChannelMetadata{}, false
	}
	if li.ChannelId == "" {
		return res.ChannelMetadata{}, false
	}
	return li.ChannelMetadata, true
}
