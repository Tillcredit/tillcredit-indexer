package db

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// SchemaFor names the Postgres schema for one set of contracts. Lot ids restart at 1 on every
// deployment, so each deployment keeps its own tables and cursor. Pointing the indexer at new
// contracts starts clean and leaves the old deployment's data untouched.
func SchemaFor(contractIDs []string) string {
	sum := sha256.Sum256([]byte(strings.Join(contractIDs, ",")))
	return "tc_" + hex.EncodeToString(sum[:6])
}
