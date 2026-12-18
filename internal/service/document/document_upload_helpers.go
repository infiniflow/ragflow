package document

import (
	"encoding/hex"

	"github.com/zeebo/xxh3"
)

// contentHashHex returns the lowercase hex-encoded 128-bit XXH3 hash of blob.
func contentHashHex(blob []byte) string {
	sum := xxh3.Hash128(blob).Bytes()
	return hex.EncodeToString(sum[:])
}
