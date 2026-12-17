package repo

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// UserProfileView is a single-row projection of mosavi_user.user_profile (owned by Mosavi-Api-Service, read directly by cross-schema
// query within the same physical database, see docs/design/table-definitions.md).
type UserProfileView struct {
	Pubkey string
	Name   string
	Avatar string
}

// GetUserProfilesByPubkeys queries mosavi_user.user_profile in batch by pubkey, returning pubkey -> profile projection.
// Pubkeys that are not found are not in the result; when name / avatar is NULL, COALESCE turns it into an empty string.
//
// A package-level function rather than attached to some repo struct: the name/avatar backfill (formerly the stub) is a
// cross-domain cross-cutting read-only operation; the five services Channel / Member / MemberQuery / Preference / ChannelTransfer
// all need to call it and all already hold *infra.ChannelClient, so widening five constructor signatures for this has negative payoff.
func GetUserProfilesByPubkeys(
	ctx *apicontext.ApiContext,
	db *infra.ChannelClient,
	pubkeys []string,
) (map[string]UserProfileView, error) {
	out := make(map[string]UserProfileView, len(pubkeys))
	if len(pubkeys) == 0 {
		return out, nil
	}

	seen := make(map[string]struct{}, len(pubkeys))
	uniq := make([]string, 0, len(pubkeys))
	for _, p := range pubkeys {
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		uniq = append(uniq, p)
	}
	if len(uniq) == 0 {
		return out, nil
	}

	var rows []UserProfileView
	err := db.DB.WithContext(ctx.Context).
		Table(model.EnvConfig.DBConfig.UserTable("user_profile")).
		Select(`pubkey, COALESCE(name, '') AS name, COALESCE(avatar, '') AS avatar`).
		Where("pubkey IN ?", uniq).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Pubkey] = r
	}
	return out, nil
}

// UserNameSortKey is the projection of the AlphabeticIndex precomputed username keys of mosavi_user.user_profile.
type UserNameSortKey struct {
	Pubkey     string
	NameRomaji string
	NameGroup  string
}

// GetUserNameSortKeysByPubkeys queries name_romaji / name_group of mosavi_user.user_profile in batch by pubkey,
// for assembleChannel / assembleChannelWithRoleMembers subset sorting "take the username key when there is no alias" (same source as API-024,
// the read path takes the precomputed columns directly and does not compute on the fly). Kept separate from the name/avatar backfill, to avoid dragging along the stubs of all callers of the shared GetUserProfilesByPubkeys.
// Pubkeys that are not found are not in the result; when a column is NULL, COALESCE turns it into an empty string.
func GetUserNameSortKeysByPubkeys(
	ctx *apicontext.ApiContext,
	db *infra.ChannelClient,
	pubkeys []string,
) (map[string]UserNameSortKey, error) {
	out := make(map[string]UserNameSortKey, len(pubkeys))
	seen := make(map[string]struct{}, len(pubkeys))
	uniq := make([]string, 0, len(pubkeys))
	for _, p := range pubkeys {
		if p == "" {
			continue
		}
		if _, ok := seen[p]; ok {
			continue
		}
		seen[p] = struct{}{}
		uniq = append(uniq, p)
	}
	if len(uniq) == 0 {
		return out, nil
	}

	var rows []UserNameSortKey
	err := db.DB.WithContext(ctx.Context).
		Table(model.EnvConfig.DBConfig.UserTable("user_profile")).
		Select(`pubkey, COALESCE(name_romaji, '') AS name_romaji, COALESCE(name_group, '') AS name_group`).
		Where("pubkey IN ?", uniq).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Pubkey] = r
	}
	return out, nil
}
