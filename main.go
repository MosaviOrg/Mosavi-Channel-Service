package main

import (
	"flag"

	"github.com/MosaviOrg/Mosavi-Channel-Service/cmd/cron"
	"github.com/MosaviOrg/Mosavi-Channel-Service/cmd/server"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/model"
	"github.com/MosaviOrg/Mosavi-Channel-Service/internal/pkg/log"
)

// @title Mosavi Channel Service API
// @version 1.0
// @description Mosavi Channel Service API documentation
// @termsOfService http://swagger.io/terms/
// @contact.name API Support
// @contact.email dev@example.com
// @license.name AGPL-3.0
// @license.url https://www.gnu.org/licenses/agpl-3.0.html
// @BasePath /
// @schemes http https
func main() {
	// mode=server (default): start the HTTP service; long-running process
	// mode=cron: run the one-off background task specified by --job, then exit
	//            (invoked by an external scheduler / task runner,
	//             see the ARCHITECTURE.md "no built-in scheduler" decision)
	mode := flag.String("mode", "server", "run mode: server | cron")
	job := flag.String("job", "", "name of the job to run in cron mode (e.g. heartbeat)")
	flag.Parse()

	envConfig := model.NewEnv()
	// Rebuild the logger at the target level right after the configuration is read, so that startup logs are not drowned out by the default info level.
	log.InitLogger(envConfig.Basic.LogLevel)

	switch *mode {
	case "server":
		server.Run()
	case "cron":
		cron.Run(*job)
	default:
		log.Fatalf("unknown mode: %s (expected: server | cron)", *mode)
	}
}
