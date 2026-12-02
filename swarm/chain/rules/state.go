// Package rules defines the transition function compiled by both Go and Gno.
package rules

import "strconv"

type Attempt struct {
	Owner  string
	Until  int64
	Digest string
}

type Action struct {
	Attempts []Attempt
	Accepted int
}

// Fingerprint recognizes a lowercase SHA-256 digest.
func Fingerprint(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (a *Action) Reserve(owner string, now, ttl int64) string {
	n := len(a.Attempts)
	if a.Accepted != 0 {
		return "done"
	}
	if n > 0 && now < a.Attempts[n-1].Until {
		if a.Attempts[n-1].Owner == owner {
			return "held"
		}
		return "busy"
	}
	a.Attempts = append(a.Attempts, Attempt{Owner: owner, Until: now + ttl})
	return "granted"
}

func (a *Action) Submit(owner string, epoch int, digest string, now int64) string {
	if !Fingerprint(digest) || epoch < 1 || epoch > len(a.Attempts) {
		return "invalid"
	}
	attempt := &a.Attempts[epoch-1]
	if attempt.Owner != owner {
		return "denied"
	}
	if attempt.Digest != "" {
		if attempt.Digest != digest {
			return "conflict"
		}
		if a.Accepted == epoch {
			return "accepted"
		}
		return "late"
	}
	attempt.Digest = digest
	if epoch != len(a.Attempts) || now >= attempt.Until || a.Accepted != 0 {
		return "late"
	}
	a.Accepted = epoch
	return "accepted"
}

// View is deliberately small. The epoch is each attempt's one-based position.
// A receipt is canonical only when its position equals Accepted.
func (a *Action) View() string {
	view := strconv.Itoa(a.Accepted)
	for _, v := range a.Attempts {
		view += "|" + v.Owner + "," + strconv.FormatInt(v.Until, 10) + "," + v.Digest
	}
	return view
}
