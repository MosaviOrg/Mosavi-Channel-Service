package model

import (
	"net"
	"os"
	"testing"

	"github.com/spf13/viper"
)

// The example configuration must listen on loopback only: the service trusts the Pubkey header and /internal/v1 has no
// authentication, so whoever can reach the port can act as any user and change the system configuration. Exposing it
// is a deliberate step (README).
func TestExampleConfigListensOnLoopback(t *testing.T) {
	f, err := os.Open("../../env.toml.example")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	v := viper.New()
	v.SetConfigType("toml")
	if err := v.ReadConfig(f); err != nil {
		t.Fatal(err)
	}
	addr := v.GetString("basic.HttpAddress")
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatalf("HttpAddress %q: %v", addr, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		t.Fatalf("the example HttpAddress %q must be a loopback address", addr)
	}
}
