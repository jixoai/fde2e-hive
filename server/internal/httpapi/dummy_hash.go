package httpapi

import (
	"sync"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
)

// dummyPasswordHash is verified when the username does not exist, so the
// unknown-account path spends the same argon2id time as the known-account
// path. The value itself is never reachable by a caller.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, err := auth.HashPassword("hive-login-timing-equalizer")
	if err != nil {
		return ""
	}
	return hash
})
