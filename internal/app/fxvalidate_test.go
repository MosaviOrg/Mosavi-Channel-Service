package app

import (
	"testing"

	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/controller"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/infra"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/repo"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/server"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/service"
	"go.uber.org/fx"
)

// TestFxGraphValidate only validates that the DI dependency graph is type-complete (does not run constructors / connect to a DB).
func TestFxGraphValidate(t *testing.T) {
	err := fx.ValidateApp(
		fx.Supply(model.Env{}),
		infra.Module(),
		repo.Module(),
		service.Module(),
		server.Module(),
		controller.Module(),
	)
	if err != nil {
		t.Fatalf("fx dependency graph is incomplete: %v", err)
	}
}
