package order

import (
	"crypto/rand"
	"fmt"
)

// NewID makes a random UUID, version 4. Order IDs and retry keys are both
// made this way, so neither can be guessed from another one (A5).
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("no randomness: " + err.Error())
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // the standard variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
