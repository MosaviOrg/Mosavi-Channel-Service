package service

// profile_fill.go: name / avatar backfill of res.ChannelMember (replaces the former stub).
//
// Data source = mosavi_user.user_profile (owned by Mosavi-Api-Service, read directly at query time across schemas in the same physical DB, same source as API-036 /
// API-037 search, so list and search display the same contract; after removed the materialized view it reads live with no refresh delay).
//
// Best-effort: a query failure is only log.Warn and the fields stay empty strings - consistent with the API schema contract "return an empty string
// when identity profile data is missing", not blocking the main response / push.

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
)

// fillMemberProfiles backfills name / avatar for all members in the slice (one batch query, written in place).
func fillMemberProfiles(apiCtx *apicontext.ApiContext, db *infra.ChannelClient, list []res.ChannelMember) {
	ptrs := make([]*res.ChannelMember, 0, len(list))
	for i := range list {
		ptrs = append(ptrs, &list[i])
	}
	fillMemberProfilePtrs(apiCtx, db, ptrs...)
}

// fillMemberProfilePtrs is the pointer version of the backfill: for single / cross-slice aggregation scenarios (one query per call).
func fillMemberProfilePtrs(apiCtx *apicontext.ApiContext, db *infra.ChannelClient, ptrs ...*res.ChannelMember) {
	if len(ptrs) == 0 {
		return
	}
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	pubkeys := make([]string, 0, len(ptrs))
	for _, m := range ptrs {
		if m != nil {
			pubkeys = append(pubkeys, m.Pubkey)
		}
	}
	profiles, err := repo.GetUserProfilesByPubkeys(apiCtx, db, pubkeys)
	if err != nil {
		// Best-effort: view missing / query failure -> name/avatar stay empty strings (allowed by the contract), not blocking.
		logger.Warnf("%s fillMemberProfiles - mosavi_user.user_profile query failed (name/avatar left empty): %v",
			constants.LogPrefixService, err)
		return
	}
	for _, m := range ptrs {
		if m == nil {
			continue
		}
		if p, ok := profiles[m.Pubkey]; ok {
			m.Name = p.Name
			m.Avatar = p.Avatar
		}
	}
}
