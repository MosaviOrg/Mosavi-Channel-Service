package infra

import (
	"go.uber.org/fx"

	pkgeventdeleter "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/eventdeleter"
	pkgprofile "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/profile"
	pkgpush "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/push"
	pkgsw "github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/switchboard"
)

func Module() fx.Option {
	return fx.Module("infra",
		fx.Provide(
			NewChannelClient,
			NewSubscriptionBus,
			NewI18nClient, // go-common i18n multilingual text client (BaseUrl not configured = disabled)
			NewSwitchboardClient,
			pkgsw.NewPusher,           // Switchboard outbound push transport facade
			NewRelayClient,            // Nostr Relay outbound publish client (go-common relay.Client)
			pkgpush.NewClient,         // mobile push outbound HTTP client (push server)
			pkgprofile.NewClient,      // user profile outbound HTTP client (Mosavi-Api-Service internal profile interface; grey-text username resolution)
			pkgeventdeleter.NewClient, // ban-triggered message cleanup outbound HTTP client (Mosavi-Api-Service POST /internal/v1/events/deletions; delete messages + kind5)
		),
	)
}
