package log

import (
	"errors"
	"strings"
	"testing"

	"go.uber.org/fx/fxevent"
)

// fx events go through the service logger: wiring events at DEBUG, failures at ERROR with a sanitised error.
func TestFxLoggerLevelsAndSanitisedErrors(t *testing.T) {
	buf := capture(t, "info")
	l := FxLogger()
	l.LogEvent(&fxevent.Provided{ConstructorName: "infra.NewChannelClient()", OutputTypeNames: []string{"*infra.ChannelClient"}})
	l.LogEvent(&fxevent.Invoked{FunctionName: "server.Run()", Err: errors.New("connect postgres://" + "chuser:" + "pw-x9@10.9.8.7:5432/channel failed")})

	var fx []map[string]any
	for _, line := range buf.lines(t) {
		if m, _ := line["msg"].(string); strings.HasPrefix(m, "fx: ") {
			fx = append(fx, line)
		}
	}
	if len(fx) != 1 {
		t.Fatalf("want only the failure at info (wiring events are DEBUG), got %d: %v", len(fx), fx)
	}
	if fx[0]["level"] != "error" || fx[0]["msg"] != "fx: invoke failed" || fx[0]["function"] != "server.Run()" {
		t.Errorf("failure line = %v", fx[0])
	}
	if e, _ := fx[0]["error"].(string); e == "" || strings.Contains(e, "pw-x9") || strings.Contains(e, "10.9.8.7") {
		t.Errorf("error not sanitised: %q", e)
	}

	debug := capture(t, "debug")
	FxLogger().LogEvent(&fxevent.Provided{ConstructorName: "infra.NewChannelClient()", OutputTypeNames: []string{"*infra.ChannelClient"}})
	found := false
	for _, line := range debug.lines(t) {
		if line["msg"] == "fx: provided" && line["level"] == "debug" {
			found = true
		}
	}
	if !found {
		t.Errorf("wiring event missing at debug")
	}
}
