package switchboard

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/res"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
)

// MemberQueryNotifier is the F-domain Switchboard path push interface.
//
// Only updateMyAlias (API-033) triggers the Switchboard path (updateMember event).
// channelMemberList / myContactList are query interfaces with no push.
// An alias change does not trigger a Relay gray text (silent by design, following the Discord server nickname semantics).
// See member_query_impl.go for the implementation.
//
// The callerPubkey of all methods is passed in explicitly by the caller (consistent with the ChannelNotifier style,
// second position in the signature), and does not rely on the implicit apiCtx.Pubkey convention.
type MemberQueryNotifier interface {
	// NotifyAliasUpdated pushes via Switchboard after the alias is modified successfully (API-033).
	//
	// Audience: all channel members + the user's own multiple devices.
	// The business side produces the payload: { action="updateMember", data:{ memberList:[*member] } }
	// (the outermost { category="channel-chat", data: <payload> } visible to the frontend is wrapped automatically by
	// the SDK's SendForward; the business side does not wrap it again).
	// callerPubkey = the user themself (== member.Pubkey; parameterized explicitly to keep the style consistent).
	NotifyAliasUpdated(apiCtx *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error

	// NotifyHiddenDisabled pushes via Switchboard after API-035 successfully disables hidden mode.
	//
	// Audience: **only the caller's own multiple devices** (unlike alias, which goes to all channel members -- from other members' view
	// hidden members were never visible, so no broadcast is needed). The wire shape is the same as alias: { action="updateMember",
	// data:{ memberList:[*member] } }; no Relay gray text is sent.
	NotifyHiddenDisabled(apiCtx *apicontext.ApiContext, callerPubkey string, member *res.ChannelMember) error
}
