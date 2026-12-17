package relay

import (
	"encoding/json"
	"fmt"

	"github.com/nbd-wtf/go-nostr"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/constants"
	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// Literal values of the gray-text content type -- member domain.
const (
	contentTypeChannelPreviewJoined     = "channelPreviewJoined"
	contentTypeChannelPreviewJoinedAnon = "channelPreviewJoinedAnon"
	contentTypeChannelInviteesJoined    = "channelInviteesJoined"
	contentTypeChannelMemberRemoved     = "channelMemberRemoved"
	contentTypeChannelAdminAdded        = "channelAdminAdded"
	contentTypeChannelAdminRemoved      = "channelAdminRemoved"
)

// ExtractUniqueInviteePTag parses the unique invitee p tag from an API-012 channel-card DM event.
//
// Contract (invitation channel-card push): each DM event must contain exactly 1 invitee p tag, which is the target of the channel
// card private-chat Push. With exactly 1 p tag it returns that pubkey + true; with 0 or more than one (non-compliant)
// it returns ""+false, and the caller skips that Push on a best-effort basis (the server does not validate the semantics of the other tags,
// and does not block the invitation).
func ExtractUniqueInviteePTag(ev modelreq.NostrEvent) (string, bool) {
	target := ""
	count := 0
	for _, t := range ev.Tags {
		if len(t) >= 2 && t[0] == "p" {
			target = t[1]
			count++
		}
	}
	if count != 1 {
		return "", false
	}
	return target, true
}

// channelPreviewJoinedInfo is the info field of the join (API-011) gray-text channelPreview*
// series.
//
//   - Username: the joiner's Nostr kind:0 metadata.name (pre-resolved in names by callerPubkey, "" if missing).
//   - Pubkey: the joiner's public key (gray-text event channelPreviewJoined; the client
//     fetches the kind:0 metadata by this pubkey itself to resolve the name).
//
// This struct is used only for **non-hidden** joins (channelPreviewJoined); for hidden joins
// (channelPreviewJoinedAnon) info is simply an empty object {} (defect 3, see
// NotifyMemberJoined), and this struct is not reused.
type channelPreviewJoinedInfo struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey,omitempty"`
}

// channelInviteesJoinedInfo is the info field of the invitation (API-012) gray-text channelInviteesJoined
// event.
//
//   - Username: the first joiner's (succeeded[0]) Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - OperatorUsername: the inviting operator's (callerPubkey) Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - OperatorPubkey: the inviting operator's public key (= callerPubkey), for the client to handle the join notification by operator identity.
//   - Number: total number of people joined by this invitation (= len(succeeded)).
//   - HasPending: whether this batch contains invitees that "require permission" (defect 2).
//   - Pubkeys: public keys of all joiners (= succeeded).
type channelInviteesJoinedInfo struct {
	Username         string   `json:"username"`
	OperatorUsername string   `json:"operatorUsername"`
	OperatorPubkey   string   `json:"operatorPubkey"`
	Number           int      `json:"number"`
	HasPending       bool     `json:"hasPending"`
	Pubkeys          []string `json:"pubkeys"`
}

// channelMemberRemovedInfo is the info field of the removal (API-014) gray-text channelMemberRemoved
// event. The field set follows the gray-text event contract: {username, number,
// allAnonymous}, plus the additive pubkey / operatorPubkey fields (older clients ignore them).
//
//   - Username: the first non-hidden removed user's Nostr kind:0 metadata.name (pre-resolved in names, "" if missing);
//     empty string when allAnonymous=true (all hidden).
//   - Number: total number removed = len(removed).
//   - AllAnonymous: whether all removed users are hidden (aggregated from each one's is_hidden).
//   - Pubkey: the public key of the removed user that Username refers to (the first non-hidden one); omitted when all
//     are hidden. A hidden removed user's public key is never included.
//   - OperatorPubkey: the public key of the operator who removed the members (= callerPubkey; same name as in
//     channelInviteesJoined).
type channelMemberRemovedInfo struct {
	Username       string `json:"username"`
	Number         int    `json:"number"`
	AllAnonymous   bool   `json:"allAnonymous"`
	Pubkey         string `json:"pubkey,omitempty"`
	OperatorPubkey string `json:"operatorPubkey"`
}

// channelAdminEntry is an element of the channelAdminAddedInfo.Admins array: a single appointed user.
//
//   - Username: the appointed user's Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - Pubkey: the appointed user's public key.
type channelAdminEntry struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey"`
}

// channelAdminAddedInfo is the info field of the add-admin (API-015) gray-text channelAdminAdded
// event.
//
//   - OwnerPubkey: the channel owner's public key (= callerPubkey; AddAdmins can only be executed by the channel owner).
//   - Admins: array of users appointed this time, in appointed order (note:
//     the payload changed from the singular addedAdminPubkey to admins[]).
type channelAdminAddedInfo struct {
	OwnerPubkey string              `json:"ownerPubkey"`
	Admins      []channelAdminEntry `json:"admins"`
}

// channelAdminRemovedInfo is the info field of the remove-admin (API-016) gray-text channelAdminRemoved
// event.
//
//   - Username: the revoked user's (demoted[0]) Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - OwnerPubkey: the channel owner's public key (= callerPubkey; RemoveAdmins can only be executed by the channel owner).
//   - RemovedAdminPubkey: the revoked admin's public key. The gray-text event contract uses the singular; the server
//     can revoke several people at once (demoted); in this phase the first demoted[0] is taken, per the docs.
type channelAdminRemovedInfo struct {
	Username           string `json:"username"`
	OwnerPubkey        string `json:"ownerPubkey"`
	RemovedAdminPubkey string `json:"removedAdminPubkey"`
}

// memberNotifier is the MemberNotifier implementation of the M-domain Relay path.
//
// It holds a RelayPublisher rather than the concrete *gcrelay.Client, so that tests can later switch to the transport
// layer to observe nostr.Event literals (ita currently switches at the RelayPublisher layer).
//
// the gray-text username is pre-resolved by the service layer outside the transaction via NameResolver and then passed in via names
// map, so the notifier no longer holds a NameResolver.
type memberNotifier struct {
	publisher RelayPublisher
	// deleter is used for "clear messages along with a block": delegates to Mosavi-Api-Service (POST /internal/v1/events/deletions) to delete messages + send kind5.
	deleter MemberEventDeleter
}

// NewMemberNotifier constructs the M-domain Relay path Notifier.
//
// In production, fx injects *github.com/MosaviOrg/Mosavi-Go-Common/relay.Client
// as the RelayPublisher; during ita tests fx.Decorate replaces the injected RelayPublisher
// with a spy that intercepts the nostr.Event argument of PublishSync. deleter (MemberEventDeleter) is adapted by
// clientAsMemberEventDeleter in 0module.go over *pkg/eventdeleter.Client.
func NewMemberNotifier(publisher RelayPublisher, deleter MemberEventDeleter) MemberNotifier {
	return &memberNotifier{publisher: publisher, deleter: deleter}
}

// NotifyMemberJoined builds the channelPreviewJoined / channelPreviewJoinedAnon
// gray-text event and calls PublishSync.
//
// A single event with p=channelID (gray text is sent per channel). Delivered inside the business transaction
// Delivered synchronously (waits for >=1 relay ACK); on failure it returns xerror.RelayPublishFailed to trigger a rollback;
// the event pubkey / id / sig are signed automatically by the publisher using SignKey.
func (n *memberNotifier) NotifyMemberJoined(apiCtx *apicontext.ApiContext, callerPubkey string, isHidden bool, channelID string, names map[string]string) error {
	// Hidden join: content.type=...Anon, info is an empty object {} (gray-text event
	// channelPreviewJoinedAnon: a hidden join carries no joiner identifier, to protect anonymity, defect 3);
	// only non-hidden joins fill in the nickname and send the pubkey.
	contentType := contentTypeChannelPreviewJoined
	var info any = struct{}{}
	if isHidden {
		contentType = contentTypeChannelPreviewJoinedAnon
	} else {
		info = channelPreviewJoinedInfo{
			// username = the joiner's kind:0 metadata.name (pre-resolved, left empty if missing).
			Username: names[callerPubkey],
			Pubkey:   callerPubkey,
		}
	}
	content := grayContent{
		Type: contentType,
		Info: info,
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.memberNotifier: marshal content: %w", err)
	}

	event := nostr.Event{
		Kind:      grayEventKind,
		CreatedAt: grayEventCreatedAt(),
		Tags: nostr.Tags{
			{"p", channelID},
			{"msg_type", grayEventMsgTypeTag},
			{"nonce", grayEventNonce()},
		},
		Content: string(contentBytes),
		// Pubkey / ID / Sig are signed automatically by the publisher using SignKey.
	}

	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyMemberJoined - Relay PublishSync delivery failed (caller=%s, channel=%s)", logmask.Pubkey(callerPubkey), channelID))
	}
	return nil
}

// NotifyMembersInvited builds the invitation gray text channelInviteesJoined (kind=4001)
// pushed to all channel members + passes the whole eventList through.
//
// Gray-text event (a single event with p=channelID): content={"type":"channelInviteesJoined",
// "info":{"username":<names[succeeded[0]]>,"operatorUsername":<names[caller]>,
// "operatorPubkey":<caller>,"number":<len(succeeded)>,"hasPending":<...>,"pubkeys":<succeeded>}};
// pubkey/id/sig are signed automatically by the publisher using the service SignKey.
//
// eventList passthrough (DM channel card): each NostrEvent is already signed with the inviter's
// private key (pubkey/id/sig non-empty); go-common publishOne skips Sign when Sig != ""
// and delivers directly; the service side does not re-sign.
//
// both the gray text and the eventList passthrough now use PublishSync inside the business transaction; if either delivery
// fails, it returns xerror.RelayPublishFailed to roll back the whole invitation transaction.
func (n *memberNotifier) NotifyMembersInvited(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	succeeded []string,
	hasPending bool,
	eventList []modelreq.NostrEvent,
	names map[string]string,
) error {
	// ===== Gray text channelInviteesJoined: a single event with p=channelID =====
	// When succeeded is empty the gray text is skipped (no one joined, so the "channelInviteesJoined" trigger condition is not met);
	// but an eventList may still exist (e.g. the all-require-permission branch), so after skipping the gray text the eventList is still passed through.
	if len(succeeded) > 0 {
		content := grayContent{
			Type: contentTypeChannelInviteesJoined,
			Info: channelInviteesJoinedInfo{
				// username = the first joiner, operatorUsername = the inviting operator's kind:0
				// metadata.name (pre-resolved, left empty if missing); operatorPubkey = the inviting operator's public key.
				Username:         names[succeeded[0]],
				OperatorUsername: names[callerPubkey],
				OperatorPubkey:   callerPubkey,
				Number:           len(succeeded),
				HasPending:       hasPending,
				Pubkeys:          succeeded,
			},
		}
		contentBytes, err := json.Marshal(content)
		if err != nil {
			return fmt.Errorf("relay.memberNotifier: marshal channelInviteesJoined content: %w", err)
		}
		event := nostr.Event{
			Kind:      grayEventKind,
			CreatedAt: grayEventCreatedAt(),
			Tags: nostr.Tags{
				{"p", channelID},
				{"msg_type", grayEventMsgTypeTag},
				{"nonce", grayEventNonce()},
			},
			Content: string(contentBytes),
			// Pubkey / ID / Sig are signed automatically by the publisher using the service SignKey.
		}
		if !n.publisher.PublishSync(apiCtx, event) {
			return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyMembersInvited - channelInviteesJoined PublishSync delivery failed (channel=%s)", channelID))
		}
	}

	// ===== eventList passthrough publish (DM event: channel card) =====
	// The eventList now uses PublishSync inside the transaction, rolling back on failure. Each event is
	// already signed by the client (pubkey/id/sig non-empty); go-common publishOne skips Sign automatically and delivers directly;
	// the service side does not re-sign or parse kind/tags/content.
	for i, src := range eventList {
		// Literal conversion modelreq.NostrEvent -> nostr.Event; tags type adaptation ([][]string -> nostr.Tags).
		tags := make(nostr.Tags, 0, len(src.Tags))
		for _, t := range src.Tags {
			tags = append(tags, nostr.Tag(t))
		}
		event := nostr.Event{
			ID:        src.ID,
			PubKey:    src.Pubkey,
			CreatedAt: nostr.Timestamp(src.CreatedAt),
			Kind:      src.Kind,
			Tags:      tags,
			Content:   src.Content,
			Sig:       src.Sig,
		}
		if !n.publisher.PublishSync(apiCtx, event) {
			return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyMembersInvited - eventList[%d] PublishSync delivery failed (id=%s, channel=%s)", i, src.ID, channelID))
		}
	}
	return nil
}

// NotifyMembersRemoved builds the removal gray text channelMemberRemoved (kind=4001) and sends it as a single event
// with p=channelID.
//
// content.info (see the channelMemberRemovedInfo comment): number=len(removed);
// allAnonymous=whether all are hidden; username=the name of the first non-hidden removed user (taken from names; empty string when all
// are hidden); info.pubkey=that user's public key (omitted when all are hidden); operatorPubkey=callerPubkey.
// The event's pubkey/id/sig are signed automatically by the publisher using the service SignKey.
//
// delivered synchronously inside the business transaction; on failure it returns xerror.RelayPublishFailed to trigger a rollback.
// If removed is empty the whole thing is skipped (the service layer's valid==0 -> 7606 already blocks it; the check is kept defensively).
func (n *memberNotifier) NotifyMembersRemoved(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	removed []RemovedMember,
	names map[string]string,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(removed) == 0 {
		logger.Warnf("%s NotifyMembersRemoved - removed is empty, skipping gray text (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	// Aggregated by each user's is_hidden (defect 4): allAnonymous=whether all are hidden;
	// username=nickname of the first non-hidden removed user (empty string when all are hidden).
	allAnonymous := true
	firstVisible := ""
	for _, m := range removed {
		if !m.IsHidden {
			allAnonymous = false
			if firstVisible == "" {
				firstVisible = m.Pubkey
			}
		}
	}
	username := ""
	if !allAnonymous {
		username = names[firstVisible]
	}
	content := grayContent{
		Type: contentTypeChannelMemberRemoved,
		Info: channelMemberRemovedInfo{
			Username:       username,
			Number:         len(removed),
			AllAnonymous:   allAnonymous,
			Pubkey:         firstVisible,
			OperatorPubkey: callerPubkey,
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.memberNotifier: marshal channelMemberRemoved content: %w", err)
	}

	event := nostr.Event{
		Kind:      grayEventKind,
		CreatedAt: grayEventCreatedAt(),
		Tags: nostr.Tags{
			{"p", channelID},
			{"msg_type", grayEventMsgTypeTag},
			{"nonce", grayEventNonce()},
		},
		Content: string(contentBytes),
		// Pubkey / ID / Sig are signed automatically by the publisher using the service SignKey.
	}
	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyMembersRemoved - channelMemberRemoved PublishSync delivery failed (channel=%s)", channelID))
	}
	return nil
}

// NotifyAdminsAdded builds the add-admin gray text channelAdminAdded (kind=4001) and publishes it as a single event with p=channelID
// (msg_type tag 10, plus a nonce tag).
//
// content={"type":"channelAdminAdded","info":{"ownerPubkey":callerPubkey,
// "admins":[{"username":names[pk],"pubkey":pk},...]}} (admins carries all appointed users,
// in appointed order); pubkey/id/sig are signed automatically by the publisher using the service SignKey.
//
// delivered synchronously inside the business transaction; on failure it returns xerror.RelayPublishFailed to trigger a rollback.
// If appointed is empty, return nil directly (the service layer's valid>0 check already guarantees this; the check is kept defensively).
func (n *memberNotifier) NotifyAdminsAdded(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	appointed []string,
	names map[string]string,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(appointed) == 0 {
		logger.Warnf("%s NotifyAdminsAdded - appointed is empty, skipping gray text (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	// Build the admins array in appointed order, taking nicknames from names (left empty if missing).
	admins := make([]channelAdminEntry, 0, len(appointed))
	for _, pk := range appointed {
		admins = append(admins, channelAdminEntry{
			Username: names[pk], // the appointed user's kind:0 metadata.name (left empty if missing)
			Pubkey:   pk,
		})
	}
	content := grayContent{
		Type: contentTypeChannelAdminAdded,
		Info: channelAdminAddedInfo{
			// callerPubkey is the owner (AddAdmins can only be executed by the channel owner).
			OwnerPubkey: callerPubkey,
			Admins:      admins,
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.memberNotifier: marshal channelAdminAdded content: %w", err)
	}
	event := nostr.Event{
		Kind:      grayEventKind,
		CreatedAt: grayEventCreatedAt(),
		Tags: nostr.Tags{
			{"p", channelID},
			{"msg_type", grayEventMsgTypeTag},
			{"nonce", grayEventNonce()},
		},
		Content: string(contentBytes),
		// Pubkey / ID / Sig are signed automatically by the publisher using the service SignKey.
	}
	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyAdminsAdded - channelAdminAdded PublishSync delivery failed (channel=%s)", channelID))
	}
	return nil
}

// NotifyAdminsRemoved builds the remove-admin gray text channelAdminRemoved (kind=4001) and publishes it as a single event with p=channelID
// (msg_type tag 10, plus a nonce tag).
//
// content={"type":"channelAdminRemoved","info":{"username":names[demoted[0]],
// "ownerPubkey":callerPubkey,"removedAdminPubkey":demoted[0]}}; pubkey/id/sig are signed automatically by the
// publisher using the service SignKey.
//
// delivered synchronously inside the business transaction; on failure it returns xerror.RelayPublishFailed to trigger a rollback.
// If demoted is empty, return nil directly (the service layer's valid>0 check already guarantees this; the check is kept defensively).
func (n *memberNotifier) NotifyAdminsRemoved(
	apiCtx *apicontext.ApiContext,
	callerPubkey string,
	channelID string,
	demoted []string,
	names map[string]string,
) error {
	logger := log.WithTraceIds(apiCtx.GetTraceId(), apiCtx.GetRootTraceId())

	if len(demoted) == 0 {
		logger.Warnf("%s NotifyAdminsRemoved - demoted is empty, skipping gray text (channel=%s, caller=%s)",
			constants.LogPrefixService, channelID, logmask.Pubkey(callerPubkey))
		return nil
	}

	content := grayContent{
		Type: contentTypeChannelAdminRemoved,
		Info: channelAdminRemovedInfo{
			// username = the revoked user's kind:0 metadata.name (pre-resolved, left empty if missing).
			Username: names[demoted[0]],
			// callerPubkey is the owner (RemoveAdmins can only be executed by the channel owner).
			OwnerPubkey: callerPubkey,
			// The docs use a singular field; this phase takes the first one; len(demoted) >= 1 is guaranteed by the valid>0 check above.
			RemovedAdminPubkey: demoted[0],
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.memberNotifier: marshal channelAdminRemoved content: %w", err)
	}
	event := nostr.Event{
		Kind:      grayEventKind,
		CreatedAt: grayEventCreatedAt(),
		Tags: nostr.Tags{
			{"p", channelID},
			{"msg_type", grayEventMsgTypeTag},
			{"nonce", grayEventNonce()},
		},
		Content: string(contentBytes),
		// Pubkey / ID / Sig are signed automatically by the publisher using the service SignKey.
	}
	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyAdminsRemoved - channelAdminRemoved PublishSync delivery failed (channel=%s)", channelID))
	}
	return nil
}

// NotifyMessagesDeleted implements MemberNotifier.NotifyMessagesDeleted.
//
// The responsibility of deleting a blocked user's recent messages and sending kind5 now belongs to the user service (Mosavi-Api-Service POST /internal/v1/events/deletions,
// which owns user-message deletion): this method makes a single call to deleter, delegating to Mosavi-Api-Service (query relay.event
// for the ids to delete -> publish kind5); on failure it returns xerror.RelayPublishFailed (strongly consistent response convention).
// It is called inside the block transaction -- failure triggers a rollback of the block transaction.
//
// If blacklistedPubkeys is empty it returns nil directly; when deleter is not configured (local / test) it silently skips internally and returns nil.
func (n *memberNotifier) NotifyMessagesDeleted(
	apiCtx *apicontext.ApiContext,
	channelID string,
	blacklistedPubkeys []string,
) error {
	if len(blacklistedPubkeys) == 0 {
		return nil
	}

	if err := n.deleter.DeleteMemberEvents(apiCtx, channelID, blacklistedPubkeys); err != nil {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyMessagesDeleted - calling Mosavi-Api-Service to clear messages along with the block failed (channel=%s, authors=%d): %w",
			channelID, len(blacklistedPubkeys), err))
	}
	return nil
}
