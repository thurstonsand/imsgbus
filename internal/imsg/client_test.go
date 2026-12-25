package imsg

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

func TestRetryUnsafeOnlyForSendsThatMayHaveGoneOut(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"rewritten GUID", &Error{Code: -32001, Message: "Delivery outcome unknown", Data: json.RawMessage(
			`{"retry_safe":false,"disposition":"may_have_completed","transport":"bridge_v2","operation":"send-message","detail":"Do not retry this attempt."}`)}, true},
		{"wrapped", fmt.Errorf("send: %w", &Error{Code: -32001, Data: json.RawMessage(`{"retry_safe":false}`)}), true},
		{"refused before dispatch", &Error{Code: -32603, Message: "Delivery failed before dispatch", Data: json.RawMessage(
			`{"retry_safe":true,"disposition":"not_started"}`)}, false},
		{"no delivery data", &Error{Code: -32602, Message: "Invalid params", Data: json.RawMessage(`"chat_guid is required"`)}, false},
		{"no data", &Error{Code: -32603, Message: "Internal error"}, false},
		{"refused behind a stuck change", &Error{Code: -32004, Message: "Mutation lane blocked", Data: json.RawMessage(
			`{"retry_safe":false,"disposition":"still_in_flight","operation":"typing"}`)}, false},
		{"not imsg", errors.New("broken pipe"), false},
		{"none", nil, false},
	} {
		if got := RetryUnsafe(tc.err); got != tc.want {
			t.Errorf("%s: RetryUnsafe = %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestStillInFlightStopsTheChild(t *testing.T) {
	script := filepath.Join(t.TempDir(), "imsg")
	reply := func(data string) string {
		return `read line; id=$(printf '%s' "$line" | sed 's/.*"id":\([0-9]*\).*/\1/'); ` +
			`echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"error\":{\"code\":-32001,\"message\":\"Delivery outcome unknown\",\"data\":` + data + `}}"`
	}
	body := "#!/bin/sh\n" +
		reply(`{\"disposition\":\"may_have_completed\",\"retry_safe\":false}`) + "\n" +
		reply(`{\"disposition\":\"still_in_flight\",\"retry_safe\":false,\"operation\":\"typing\"}`) + "\n" +
		"exec sleep 60\n"
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil { //nolint:gosec // the fake child must be executable
		t.Fatal(err)
	}
	c, err := Start(zerolog.Nop(), script, func(string, json.RawMessage) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.cmd.Process.Kill() })

	if err := c.Call(t.Context(), "send", nil, nil); err == nil {
		t.Fatal("first call succeeded; want its delivery error")
	}
	select {
	case <-c.Exited():
		t.Fatal("child stopped after a send that may have completed")
	case <-time.After(200 * time.Millisecond):
	}

	if err := c.Call(t.Context(), "typing", nil, nil); err == nil {
		t.Fatal("second call succeeded; want its delivery error")
	}
	select {
	case <-c.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("child still runs after imsg reported a change still in flight")
	}
}
