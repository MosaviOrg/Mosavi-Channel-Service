package app

import (
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/controller"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/server"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"go.uber.org/fx"
)

// NewServer constructs the fx App of the HTTP server process.
func NewServer(additionalOpts ...fx.Option) *fx.App {
	envConfig := model.NewEnv()
	baseOpts := []fx.Option{
		fx.WithLogger(log.FxLogger), // fx events at DEBUG (failures ERROR) through the service logger
		fx.Supply(envConfig),
		infra.Module(),
		repo.Module(),
		service.Module(),
		infra.SwitchboardRuntimeModule(), // receive peer pushes: register for and consume the service stream
		infra.RelayRuntimeModule(),       // graceful shutdown of Nostr Relay outbound publish
		infra.I18nRuntimeModule(),        // go-common i18n multilingual text fetching + response choke-point injection
		server.Module(),
		controller.Module(),
	}
	return fx.New(append(baseOpts, additionalOpts...)...)
}

// NewCron constructs the fx App of the cron job process variant (companion of cmd/cron).
//
// Differences from NewServer:
//   - does not wire server.Module / controller.Module
//     -> no gin engine is created, no HTTP routes are registered
//   - does not wire infra.SwitchboardRuntimeModule
//     -> does not start the Switchboard Run loop (a cron task does not consume the service stream);
//     but switchboard.Client + *pkgsw.Pusher are still constructed by infra.Module,
//     so a cron job can call Pusher.Push / PushToOne directly to push to peers
//   - the infra / repo / service layers are wired as usual
func NewCron(additionalOpts ...fx.Option) *fx.App {
	envConfig := model.NewEnv()
	baseOpts := []fx.Option{
		fx.WithLogger(log.FxLogger), // fx events at DEBUG (failures ERROR) through the service logger
		fx.Supply(envConfig),
		infra.Module(),
		repo.Module(),
		service.Module(),
	}
	return fx.New(append(baseOpts, additionalOpts...)...)
}
