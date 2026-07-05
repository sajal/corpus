package core

import (
	"encoding/json"
	"time"
)

// Record is the single unit of storage. ts, id and data are the only fields
// the core understands; the shape of data is owned by the source.
type Record struct {
	// TS is the event time. Always stored as UTC.
	TS time.Time `json:"ts"`
	// ID is a stable identifier used for dedup on read, making re-ingest
	// idempotent. Records with an empty ID are never deduped.
	ID string `json:"id,omitempty"`
	// Data is the source-owned payload.
	Data json.RawMessage `json:"data"`
}
