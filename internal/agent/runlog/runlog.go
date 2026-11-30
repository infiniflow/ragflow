package runlog

import "time"

// TTL is the retention period for execution timelines.
const TTL = 30 * time.Minute

// Key identifies an execution timeline shared by agent and preview consumers.
func Key(canvasID, messageID string) string {
	return canvasID + "-" + messageID + "-logs"
}
