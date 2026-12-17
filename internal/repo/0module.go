package repo

import "go.uber.org/fx"

// Module is the assembly entry of the repo layer.
//
// Business file organization convention (following the Mosavi-Group-Service repo pattern of splitting multiple files by business domain):
//   - The existing channel.go only carries CRUD of the channel main table
//   - Later, split by the business corresponding to the 13 entities in internal/model/gorm/:
//     channel_member.go / channel_member_trait.go / channel_announcement.go /
//     channel_blacklist.go / channel_hidden_identity.go / channel_invite_link.go /
//     channel_message.go / channel_notification.go / channel_notification_read_status.go /
//     channel_report.go / channel_transfer.go / user_preference.go
func Module() fx.Option {
	return fx.Module("repo", fx.Provide(
		NewChannelSubscription,
		NewChannel,
		NewMemberRepository,          // M domain: join/invite/remove/admins
		NewMemberQueryRepository,     // F domain: memberList/contacts/alias
		NewSearchRepository,          // aggregate search (API-025/038)
		NewPreferenceRepository,      // B domain: preferences/myChannels
		NewChannelTransferRepository, // channel transfer: channel_transfers (API-005 / API-006)
		NewNotificationRepository,    // N domain: channel_notifications (API-021 / API-022)
		NewInviteLinkRepository,      // invite code expiry / auto code rotation (hemostasis fix)
	))
}
