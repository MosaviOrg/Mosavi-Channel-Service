package relay

import (
	"encoding/json"
	"fmt"

	"github.com/nbd-wtf/go-nostr"

	modelreq "github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/req"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model/xerror"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/apicontext"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/logmask"
)

// Gray-text event constants.
const (
	// grayEventKind is the Nostr event kind of gray-text messages (fixed as 4001).
	grayEventKind = 4001
	// grayEventMsgTypeTag is the msg_type value in tags (fixed as "10").
	grayEventMsgTypeTag = "10"
)

// Literal values of the gray-text content type -- channel events.
const (
	contentTypeChannelCreated = "channelCreated"
	// contentTypeChannelNameChanged is the channel rename gray text (the channelNameChanged
	// row of the gray-text Event table).
	contentTypeChannelNameChanged = "channelNameChanged"
	// contentTypeChannelDescChanged is the description change gray text (the channelDescChanged
	// row of the gray-text Event table).
	contentTypeChannelDescChanged = "channelDescChanged"
	// contentTypeChannelMuteAllEnabled is the mute-all enabled gray text (the channelMuteAllEnabled
	// row of the gray-text Event table; merged the all-muted setting entry into API-002).
	contentTypeChannelMuteAllEnabled = "channelMuteAllEnabled"
	// contentTypeChannelMuteAllDisabled is the mute-all disabled gray text (the channelMuteAllDisabled
	// row of the gray-text Event table).
	contentTypeChannelMuteAllDisabled = "channelMuteAllDisabled"
	// Note: announcement changes derive no gray-text type -- announcements go through eventList, sent on behalf of
	// the author as an author-signed event (NotifyAnnouncementPublished); the former channelAnnouncementChanged
	// gray text was a temporary stub for the period before eventList was implemented, removed.
	// contentTypeChannelOwnerTransferred is the owner transfer gray text (API-006
	// accept-branch gray text; published one by one per p tag to all channel members, text variants decided by the client from the p tag
	// and its relation to from/to_pubkey).
	contentTypeChannelOwnerTransferred = "channelOwnerTransferred"
	// contentTypeChannelDissolved is the channel dissolve gray text (API-009;
	// published one by one per p tag to all channel members, text variants decided by the client from the p tag and its relation to the operator).
	contentTypeChannelDissolved = "channelDissolved"
)

// channelCreatedInfo is the info field of the channelCreated gray text.
//
// Username holds the creator's Nostr kind:0 metadata.name, pre-resolved by the service layer outside the transaction via
// NameResolver and passed in as the names map; returns "" if missing.
//
// Pubkey: the creator's public key (additive field; clients resolve the current name from the pubkey, older clients
// ignore it).
type channelCreatedInfo struct {
	Username    string `json:"username"`
	ChannelName string `json:"channelName"`
	Pubkey      string `json:"pubkey"`
}

// channelNameChangedInfo is the info field of the channelNameChanged gray text.
// info field.
//
//   - Username: the operator's Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - ChannelName: the new channel name (the value persisted after UPDATE, passed in by the service).
//   - Pubkey: the operator's public key (additive field, older clients ignore it).
type channelNameChangedInfo struct {
	Username    string `json:"username"`
	ChannelName string `json:"channelName"`
	Pubkey      string `json:"pubkey"`
}

// channelDescChangedInfo is the info field of the channelDescChanged gray text.
// The gray-text Event table only contains username (the modified description is not part of the text; the
// client fetches the latest description by channelId).
//
//   - Username: the operator's Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - Pubkey: the operator's public key (additive field, older clients ignore it).
type channelDescChangedInfo struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey"`
}

// channelMuteAllInfo is the info field shared by channelMuteAllEnabled /
// channelMuteAllDisabled. Unlike the name/desc branches,
// the gray-text Event table defines an additional pubkey field for this branch.
//
//   - Username: the operator's Nostr kind:0 metadata.name (pre-resolved in names, "" if missing).
//   - Pubkey: the operator's (caller's) pubkey.
type channelMuteAllInfo struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey"`
}

// grayContent is the inner content JSON structure of a gray-text event.
type grayContent struct {
	Type string `json:"type"`
	Info any    `json:"info"`
}

// channelNotifier is the ChannelNotifier implementation of the Relay path.
//
// It holds a RelayPublisher rather than the concrete *gcrelay.Client, so that tests can later switch to the transport
// layer to observe nostr.Event literals (ita currently switches at the RelayPublisher layer).
//
// the gray-text username is pre-resolved by the service layer outside the transaction via NameResolver and then passed in via names
// map, so the notifier no longer holds a NameResolver (only the PublishSync IO remains inside the lock).
type channelNotifier struct {
	publisher RelayPublisher
}

// NewChannelNotifier constructs the channel domain's Relay path Notifier.
//
// In production, fx injects *github.com/MosaviOrg/Mosavi-Go-Common/relay.Client
// as the RelayPublisher; during ita tests fx.Decorate replaces the injected RelayPublisher
// with a spy that intercepts the nostr.Event argument of PublishSync.
func NewChannelNotifier(publisher RelayPublisher) ChannelNotifier {
	return &channelNotifier{publisher: publisher}
}

// NotifyChannelCreated builds the channelCreated gray-text event and calls PublishSync.
//
// A single event with p=channelID (gray text is sent per channel; clients subscribe via #p:[channelID]
// ). Delivered synchronously inside the business transaction (waits for >=1 relay ACK); on delivery failure it returns
// xerror.RelayPublishFailed to roll back the whole transaction; the event pubkey / id / sig are signed automatically
// by the publisher using SignKey.
func (n *channelNotifier) NotifyChannelCreated(apiCtx *apicontext.ApiContext, callerPubkey, channelID, channelName string, names map[string]string) error {
	content := grayContent{
		Type: contentTypeChannelCreated,
		Info: channelCreatedInfo{
			// username = the creator's kind:0 metadata.name (pre-resolved, left empty if missing).
			Username:    names[callerPubkey],
			ChannelName: channelName,
			Pubkey:      callerPubkey,
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.channelNotifier: marshal content: %w", err)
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
		// Pubkey / ID / Sig are signed automatically by the publisher using SignKey (gcrelay.Publish
		// signs unsigned events automatically).
	}

	if !n.publisher.PublishSync(apiCtx, event) {
		// Delivery to all relays failed / timed out: return an error to trigger a transaction rollback.
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyChannelCreated - Relay PublishSync delivery failed (caller=%s, channel=%s)", logmask.Pubkey(callerPubkey), channelID))
	}
	return nil
}

// NotifyChannelUpdated derives up to 3 kinds of gray-text events from flags and calls PublishSync
// (channelNameChanged / channelDescChanged / channelMuteAllEnabled / channelMuteAllDisabled).
//
// delivered synchronously inside the business transaction (waits for >=1 relay ACK); if any branch fails to deliver, it returns
// xerror.RelayPublishFailed to roll back the whole transaction.
//
// Branch semantics (corresponding to the gray-text Event table; see the ChannelUpdateFlags comment;
// username is pre-resolved from names, empty if missing):
//
//   - flags.NameChanged -> channelNameChanged gray text, new channelName value
//   - flags.DescriptionChanged -> channelDescChanged gray text
//   - flags.AllMutedChanged -> channelMuteAllEnabled / channelMuteAllDisabled gray text
//     (direction chosen by the new allMuted value)
//   - flags.AvatarChanged: no gray text is defined, **nothing is sent**
//
// Announcement changes are not handled here -- they go through NotifyAnnouncementPublished.
// pubkey/id/sig are signed automatically by the publisher using the service SignKey. When no flag is triggered,
// it returns nil directly (the service layer's minProperties:1 validation already blocks this; the check is kept defensively).
func (n *channelNotifier) NotifyChannelUpdated(apiCtx *apicontext.ApiContext, callerPubkey, channelID, channelName string, allMuted bool, flags ChannelUpdateFlags, names map[string]string) error {
	if !flags.NameChanged && !flags.DescriptionChanged && !flags.AllMutedChanged {
		// No Relay-derived branch (only AvatarChanged or all false): skip the whole round.
		return nil
	}

	// username = the operator's kind:0 metadata.name (same convention for the name/desc/muteAll branches; left empty if missing).
	operatorName := names[callerPubkey]

	// publish sends contentBytes as a single event with p=channelID; returns an error on delivery failure.
	publish := func(branchName string, contentBytes []byte) error {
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
			return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyChannelUpdated - %s PublishSync delivery failed (channel=%s)", branchName, channelID))
		}
		return nil
	}

	// Branch 1: channelNameChanged.
	if flags.NameChanged {
		content := grayContent{
			Type: contentTypeChannelNameChanged,
			Info: channelNameChangedInfo{
				Username:    operatorName,
				ChannelName: channelName,
				Pubkey:      callerPubkey,
			},
		}
		contentBytes, mErr := json.Marshal(content)
		if mErr != nil {
			return fmt.Errorf("relay.channelNotifier: marshal channelNameChanged content: %w", mErr)
		}
		if pErr := publish("channelNameChanged", contentBytes); pErr != nil {
			return pErr
		}
	}

	// Branch 2: channelDescChanged.
	if flags.DescriptionChanged {
		content := grayContent{
			Type: contentTypeChannelDescChanged,
			Info: channelDescChangedInfo{
				Username: operatorName,
				Pubkey:   callerPubkey,
			},
		}
		contentBytes, mErr := json.Marshal(content)
		if mErr != nil {
			return fmt.Errorf("relay.channelNotifier: marshal channelDescChanged content: %w", mErr)
		}
		if pErr := publish("channelDescChanged", contentBytes); pErr != nil {
			return pErr
		}
	}

	// Branch 3: channelMuteAllEnabled / channelMuteAllDisabled.
	// The direction is decided by the new allMuted value after the update.
	if flags.AllMutedChanged {
		muteType := contentTypeChannelMuteAllDisabled
		if allMuted {
			muteType = contentTypeChannelMuteAllEnabled
		}
		content := grayContent{
			Type: muteType,
			Info: channelMuteAllInfo{
				Username: operatorName,
				Pubkey:   callerPubkey,
			},
		}
		contentBytes, mErr := json.Marshal(content)
		if mErr != nil {
			return fmt.Errorf("relay.channelNotifier: marshal %s content: %w", muteType, mErr)
		}
		if pErr := publish(muteType, contentBytes); pErr != nil {
			return pErr
		}
	}

	return nil
}

// NotifyAnnouncementPublished sends, on the author's behalf, the "announcement changed" event pre-built by the client and signed with the author's own private key
// to the Relay (the "eventList exception": the server relays a client-signed event).
//
//   - The event is already signed by the author (pubkey/id/sig non-empty); go-common publishOne skips Sign when Sig != ""
//     and delivers directly; the service side does not re-sign or parse kind/tags/content (same convention as
//     the eventList passthrough of NotifyMembersInvited).
//   - The audience is contained in the event's own tags (["p", ...]) and addressed by the Relay; the server does not parse it.
//
// delivered synchronously inside the business transaction (PublishSync); on failure it returns xerror.RelayPublishFailed
// to trigger a rollback.
func (n *channelNotifier) NotifyAnnouncementPublished(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, event modelreq.NostrEvent) error {
	// Literal conversion modelreq.NostrEvent -> nostr.Event; tags type adaptation ([][]string -> nostr.Tags).
	tags := make(nostr.Tags, 0, len(event.Tags))
	for _, t := range event.Tags {
		tags = append(tags, nostr.Tag(t))
	}
	wireEvent := nostr.Event{
		ID:        event.ID,
		PubKey:    event.Pubkey,
		CreatedAt: nostr.Timestamp(event.CreatedAt),
		Kind:      event.Kind,
		Tags:      tags,
		Content:   event.Content,
		Sig:       event.Sig,
	}
	if !n.publisher.PublishSync(apiCtx, wireEvent) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyAnnouncementPublished - PublishSync delivery failed (caller=%s, channel=%s, event=%s)", logmask.Pubkey(callerPubkey), channelID, event.ID))
	}
	return nil
}

// channelOwnerTransferredInfo is the info field of the channelOwnerTransferred gray text.
//
//   - Username: the new channel owner's Nostr kind:0 metadata.name (pre-resolved in names by toPubkey, "" if missing).
//   - Pubkey: the new channel owner's public key (gray-text Event table, channelOwnerTransferred;
//     the client fetches the kind:0 metadata by this pubkey itself to resolve the name).
type channelOwnerTransferredInfo struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey"`
}

// NotifyOwnerTransferred is the implementation of the Relay gray-text push for the API-006 accept branch.
//
// A single event with p=channelID (gray text is sent per channel). Delivered inside the business transaction
// synchronously (waits for >=1 relay ACK); on failure it returns xerror.RelayPublishFailed to trigger a rollback.
//
// activeMemberPubkeys is no longer used for fan-out (a single channelID address); the
// parameter is kept for caller signature compatibility / for reuse if needed in the future.
func (n *channelNotifier) NotifyOwnerTransferred(
	apiCtx *apicontext.ApiContext,
	channelID, fromPubkey, toPubkey string,
	activeMemberPubkeys []string,
	names map[string]string,
) error {
	content := grayContent{
		Type: contentTypeChannelOwnerTransferred,
		Info: channelOwnerTransferredInfo{
			// username = the new channel owner's kind:0 metadata.name (pre-resolved, left empty if missing).
			Username: names[toPubkey],
			Pubkey:   toPubkey,
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.channelNotifier: marshal channelOwnerTransferred content: %w", err)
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
	}
	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyOwnerTransferred - Relay PublishSync delivery failed (channel=%s)", channelID))
	}
	_ = fromPubkey          // from_pubkey is not put on the wire; text variants are decided by the client from its own identity
	_ = activeMemberPubkeys // a single channelID address, no more per-member fan-out
	return nil
}

// channelDissolvedInfo is the info field of the channelDissolved gray text.
//
//   - Username: the operator's Nostr kind:0 metadata.name (pre-resolved in names by callerPubkey, "" if missing).
//   - Pubkey: the operator's public key (additive field, older clients ignore it).
type channelDissolvedInfo struct {
	Username string `json:"username"`
	Pubkey   string `json:"pubkey"`
}

// NotifyChannelDisbanded is the implementation of the Relay gray-text push after API-009 disbands a channel (channelDissolved).
//
// A single kind=4001 event with p=channelID (gray text is sent per channel). Delivered
// synchronously inside the business transaction (waits for >=1 relay ACK); on failure it returns xerror.RelayPublishFailed to trigger a rollback.
func (n *channelNotifier) NotifyChannelDisbanded(apiCtx *apicontext.ApiContext, callerPubkey, channelID string, names map[string]string) error {
	content := grayContent{
		Type: contentTypeChannelDissolved,
		Info: channelDissolvedInfo{
			// username = the operator's kind:0 metadata.name (pre-resolved, left empty if missing).
			Username: names[callerPubkey],
			Pubkey:   callerPubkey,
		},
	}
	contentBytes, err := json.Marshal(content)
	if err != nil {
		return fmt.Errorf("relay.channelNotifier: marshal channelDissolved content: %w", err)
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
	}
	if !n.publisher.PublishSync(apiCtx, event) {
		return xerror.WithCause(xerror.RelayPublishFailed, fmt.Errorf("NotifyChannelDisbanded - Relay PublishSync delivery failed (channel=%s)", channelID))
	}
	return nil
}
