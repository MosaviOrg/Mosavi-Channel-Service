package controller

import "go.uber.org/fx"

// Module is the wiring entry of the controller layer.
//
// Business file organization convention (following Mosavi-Group-Service, grouped by business domain):
//   - member management                -> channel_member*.go
//   - permission control               -> channel_mute.go / channel_hidden_identity.go
//   - channel lifecycle                -> channel.go / channel_invite_link.go / channel_transfer.go / channel_settings.go
//   - notifications / reports          -> channel_notification.go / channel_report.go
//   - user features                    -> channel_search.go / channel_member_list.go / channel_contacts.go / channel_member_alias.go
//   - basics                           -> my_channels.go / my_preferences.go
//
// Currently only createChannel / updateChannel are implemented as placeholders in channel.go; add the rest per the table above when the business goes live.
func Module() fx.Option {
	return fx.Module("controller",
		fx.Invoke(
			RegisterChannel,
			RegisterChannelSubscription,
			RegisterMember,         // domain M: join/invite/remove/admins
			RegisterMemberQuery,    // domain F: memberList/contacts/alias
			RegisterSearch,         // aggregated search (API-025/038)
			RegisterPreference,     // domain B: preferences/myChannels
			RegisterLink,           // link preview: previewByLinkCode (cross-service)
			RegisterNotification,   // domain N: API-021 channelNoticeList + API-022 deleteChannelNotices
			RegisterSendPermission, // internal API: channel message send check (ws-gateway L1)
			RegisterSystemConfig,   // internal API: CMS channel configuration management + job triggering (S2S-006/007/008)
		),
	)
}
