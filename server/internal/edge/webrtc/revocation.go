package webrtc

import (
	"context"
	"time"
)

// DefaultRevocationInterval bounds how long a revoked credential or banned
// account can keep an existing allocation alive. New Allocate/Refresh requests
// are rejected immediately by the AuthHandler once its cache entry is
// invalidated; the watcher is what invalidates it without a control-plane
// callback (dataplane and API are separate processes).
const DefaultRevocationInterval = 5 * time.Second

// StartRevocationWatcher runs the periodic credential/account reconciler until
// ctx is cancelled or the server closes.
func (s *TURNServer) StartRevocationWatcher(ctx context.Context) {
	if s == nil || s.resolver == nil || s.registry == nil || s.auth == nil {
		return
	}
	interval := s.revocationInterval
	if interval <= 0 {
		interval = DefaultRevocationInterval
	}
	watchCtx, cancel := context.WithCancel(ctx)
	s.watchCancel = cancel

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-watchCtx.Done():
				return
			case <-ticker.C:
				checkCtx, checkCancel := context.WithTimeout(watchCtx, interval)
				if err := s.CheckRevocations(checkCtx); err != nil && s.logger != nil {
					s.logger.Warn("TURN revocation check failed", "error", err)
				}
				checkCancel()
			}
		}
	}()
}

// CheckRevocations reconciles live allocations with the persisted credential
// and account state. It is exported so tests and operators can force a pass.
//
// Conservatism: if any username backing an account's live allocations is
// revoked, expired, missing, or its account is not active, every allocation
// for that account is closed. The product allows one active credential per
// account, so this cannot affect unrelated valid credentials.
func (s *TURNServer) CheckRevocations(ctx context.Context) error {
	if s == nil || s.resolver == nil || s.registry == nil || s.auth == nil {
		return nil
	}
	// Union of accounts with live allocations and accounts with cached auth
	// decisions. The latter matters after all allocations closed: a positive
	// cache entry must not let a revoked credential allocate again just because
	// no live allocation kept the account in the registry.
	accountUsernames := make(map[string]map[string]struct{})
	add := func(accountID, username string) {
		if accountID == "" || username == "" {
			return
		}
		set, ok := accountUsernames[accountID]
		if !ok {
			set = make(map[string]struct{})
			accountUsernames[accountID] = set
		}
		set[username] = struct{}{}
	}
	for _, accountID := range s.registry.Accounts() {
		for _, username := range s.registry.Usernames(accountID) {
			add(accountID, username)
		}
	}
	for _, entry := range s.auth.CachedEntries() {
		add(entry.AccountID, entry.Username)
	}
	if len(accountUsernames) == 0 {
		return nil
	}

	usernames := make([]string, 0, len(accountUsernames))
	for _, set := range accountUsernames {
		for username := range set {
			usernames = append(usernames, username)
		}
	}
	states, err := s.resolver.ResolveTurnAccountStates(ctx, usernames)
	if err != nil {
		return err
	}

	for accountID, accountSet := range accountUsernames {
		closeAllocations := false
		for username := range accountSet {
			state, ok := states[username]
			if !ok || !state.Found || state.Revoked || state.Expired ||
				state.AccountStatus != AccountStatusActive || state.BandwidthKbps <= 0 {
				closeAllocations = true
				s.auth.InvalidateUsername(username)
				if s.logger != nil {
					s.logger.Info("TURN credential revoke",
						"account", accountID,
						"username", username,
						"reason", authStateReason(state, ok))
				}
				continue
			}
			s.registry.SetBandwidth(accountID, state.BandwidthKbps)
		}
		if closeAllocations {
			s.auth.InvalidateAccount(accountID)
			closed := s.registry.CloseAccount(accountID)
			if s.logger != nil && closed > 0 {
				s.logger.Info("TURN allocations closed", "account", accountID, "count", closed)
			}
		}
	}
	return nil
}

func authStateReason(state TurnAccountState, found bool) string {
	switch {
	case !found || !state.Found:
		return DenyMissingCredential
	case state.Revoked:
		return DenyRevoked
	case state.Expired:
		return DenyExpired
	case state.AccountStatus != AccountStatusActive:
		return DenyAccountBanned
	case state.BandwidthKbps <= 0:
		return DenyBandwidthZero
	default:
		return ""
	}
}
