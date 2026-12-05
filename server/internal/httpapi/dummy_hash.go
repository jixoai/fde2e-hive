package httpapi

import (
	"sync"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
)

// dummyPasswordHash is verified when the username does not exist, so the
// unknown-account path spends the same argon2id time as the known-account
// path. The value itself is never reachable by a caller.
//
// Audit exception (change fix-hive-argon2-gate task 1.1): this HashPassword
// runs once, lazily, from a single-threaded package scope before any request
// can race it. It is the only argon2 call outside api.hashPassword /
// api.verifyPassword; every request path acquires the shared slot, including
// verifyDummyPassword, so this value never adds concurrent argon2 memory.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, err := auth.HashPassword("hive-login-timing-equalizer")
	if err != nil {
		return ""
	}
	return hash
})
