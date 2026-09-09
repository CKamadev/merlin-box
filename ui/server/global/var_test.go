package global

import (
	"strings"
	"testing"
)

func TestServiceLogIsBoundedAndBroadcastsIncrementalOutput(t *testing.T) {
	SetServiceLog("")
	defer SetServiceLog("")

	ch := LogHub.Subscribe()
	defer LogHub.Unsubscribe(ch)

	line := "日志行\n"
	AppendServiceLog(line)
	select {
	case got := <-ch:
		if got != line {
			t.Fatalf("broadcast = %q, want %q", got, line)
		}
	default:
		t.Fatal("expected incremental log broadcast")
	}

	SetServiceLog(strings.Repeat("x", maxServiceLogBytes+1024))
	if got := GetServiceLog(); len(got) > maxServiceLogBytes {
		t.Fatalf("service log length = %d, want <= %d", len(got), maxServiceLogBytes)
	}
}
