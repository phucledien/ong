// Package ids generates opaque, time-ordered identifiers: a short prefix and
// a UUIDv7 in lowercase hex, for example "sw_0193b7c4...".
package ids

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"time"
)

// Generator implements ports.IDGenerator with UUIDv7 values.
type Generator struct{}

// NewID returns prefix + "_" + 32 hex characters.
func (Generator) NewID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("ids: crypto/rand failed: " + err.Error()) // unrecoverable platform failure
	}
	ms := uint64(time.Now().UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[0:6], ts[2:8])
	b[6] = (b[6] & 0x0f) | 0x70 // version 7
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 9562 variant
	return prefix + "_" + hex.EncodeToString(b[:])
}

// SystemClock implements ports.Clock with the wall clock in UTC.
type SystemClock struct{}

// Now returns the current UTC time truncated to microseconds, the precision
// PostgreSQL stores, so round-tripped values compare equal.
func (SystemClock) Now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
