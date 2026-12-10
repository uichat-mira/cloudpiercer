package gateway

import (
	"encoding/json"
	"testing"
)

func TestExplicitRouteArgs(t *testing.T) {
	for _, raw := range []string{
		`{}`, `null`, `[]`, `{"device_id":"a","device_id":"b"}`, `{"device_id":"a","other":"b"}`, `{"device_id":"a"}{}`,
	} {
		if _, err := decodeRouteArgs(json.RawMessage(raw), "device_id"); err == nil {
			t.Errorf("accepted ambiguous or malformed %s", raw)
		}
	}
	if args, err := decodeRouteArgs(json.RawMessage(`{"device_id":"a"}`), "device_id"); err != nil || string(args["device_id"]) != "\"a\"" {
		t.Fatalf("valid route rejected: %v %v", args, err)
	}
}
