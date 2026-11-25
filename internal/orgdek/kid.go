package orgdek

import (
	"encoding/binary"

	"github.com/google/uuid"
)

// KeyIDUint32 maps a DEK key_id uuid to the uint32 stored in sealed blob headers.
func KeyIDUint32(id uuid.UUID) uint32 {
	b := id[:]
	return binary.BigEndian.Uint32(b[0:4]) ^ binary.BigEndian.Uint32(b[8:12])
}
