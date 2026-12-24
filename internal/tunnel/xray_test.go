package tunnel

import (
	"strings"
	"testing"
)

func TestSystemdXray(t *testing.T) {
	var calls []string
	run := func(args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("LoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\n"), nil
	}
	for _, r := range []XrayRequest{{Action: "stop"}, {Action: "restart"}, {Action: "restart ssh.service", Confirm: true}, {Action: "disable", Confirm: true}} {
		if _, err := controlXray(r, run); err == nil || len(calls) > 0 {
			t.Fatal("unexpected command")
		}
	}
	for _, action := range []string{"status", "start", "stop", "restart"} {
		calls = nil
		res, err := controlXray(XrayRequest{Action: action, Confirm: true}, run)
		if err != nil || res.Active != "active" || res.Sub != "running" || res.Enabled != "enabled" {
			t.Fatal(err, res)
		}
		if action == "status" {
			if len(calls) != 1 {
				t.Fatal(calls)
			}
		} else if len(calls) != 2 || calls[0] != "--no-ask-password "+action+" xray.service" {
			t.Fatal(calls)
		}
		if !strings.HasPrefix(calls[len(calls)-1], "show ") {
			t.Fatal(calls)
		}
	}
}
