package router

import "time"

const (
	transientCooldownBase = 15 * time.Second
	transientCooldownMax  = 5 * time.Minute
)

// rotationState tracks round-robin index and sticky healthy account per provider (modeled on OmniRoute's accountRotation.ts).
type rotationState struct {
	nextIdx       map[ProviderID]int
	lastHealthyID map[ProviderID]string
}

func newRotationState() *rotationState {
	return &rotationState{
		nextIdx:       make(map[ProviderID]int),
		lastHealthyID: make(map[ProviderID]string),
	}
}

func (r *rotationState) pick(provider ProviderID, accounts []*Account, sticky bool, exclude map[string]bool) *Account {
	var eligible []*Account
	now := time.Now().UnixMilli()
	for _, a := range accounts {
		if a.Provider != provider || !a.Enabled || exclude[a.ID] {
			continue
		}
		eligible = append(eligible, a)
	}
	if len(eligible) == 0 {
		return nil
	}

	// Sticky preference: reuse the last healthy account while it is not in cooldown.
	if sticky {
		lastID := r.lastHealthyID[provider]
		if lastID != "" {
			for _, a := range eligible {
				if a.ID == lastID && a.CooldownUntilMs <= now {
					return a
				}
			}
		}
	}

	start := r.nextIdx[provider] % len(eligible)
	// First pass: pick the first ready (non-cooled-down) account.
	for i := 0; i < len(eligible); i++ {
		idx := (start + i) % len(eligible)
		if eligible[idx].CooldownUntilMs <= now {
			r.nextIdx[provider] = (idx + 1) % len(eligible)
			if sticky {
				r.lastHealthyID[provider] = eligible[idx].ID
			}
			return eligible[idx]
		}
	}

	// Fallback: all eligible accounts are in cooldown; pick the one expiring soonest.
	best := eligible[start]
	for _, a := range eligible {
		if a.CooldownUntilMs < best.CooldownUntilMs {
			best = a
		}
	}
	r.nextIdx[provider] = (start + 1) % len(eligible)
	return best
}

func (r *rotationState) markSuccess(a *Account, sticky bool) {
	a.ConsecutiveFails = 0
	a.CooldownUntilMs = 0
	a.LastError = ""
	a.LastOKAt = time.Now().UnixMilli()
	a.TotalRequests++
	if sticky {
		r.lastHealthyID[a.Provider] = a.ID
	}
}

func (r *rotationState) markFailure(a *Account, errMsg string, statusCode int) {
	a.ConsecutiveFails++
	a.LastError = errMsg
	if r.lastHealthyID[a.Provider] == a.ID {
		delete(r.lastHealthyID, a.Provider)
	}

	// Exponential backoff cooldown on rate limits or transient upstream errors.
	mult := 1 << uint(minInt(a.ConsecutiveFails-1, 5))
	cd := transientCooldownBase * time.Duration(mult)
	if statusCode == 401 || statusCode == 403 {
		// Longer cooldown for auth errors so healthy accounts are preferred.
		cd = 2 * time.Minute
	}
	if cd > transientCooldownMax {
		cd = transientCooldownMax
	}
	a.CooldownUntilMs = time.Now().Add(cd).UnixMilli()
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
