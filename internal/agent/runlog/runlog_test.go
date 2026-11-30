package runlog

import (
	"testing"
	"time"
)

func TestStorageContract(t *testing.T) {
	if got := Key("user-canvas", "message"); got != "user-canvas-message-logs" {
		t.Fatalf("key = %q", got)
	}
	if TTL != 30*time.Minute {
		t.Fatalf("TTL = %v", TTL)
	}
}
