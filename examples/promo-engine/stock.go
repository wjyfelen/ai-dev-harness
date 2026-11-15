package promo

import "sync"

// Stock is a limited quantity (coupons to issue, gifts to give, a budget in
// minor units) shared by many orders. Reserve and Release are idempotent per
// key, so a retried request neither takes twice nor gives back twice.
//
// This in-memory version shows the semantics; a real system needs the same
// guarantees from storage, e.g. a conditional decrement
// (UPDATE ... SET left = left - n WHERE left >= n) plus a unique key per
// reservation.
type Stock struct {
	mu    sync.Mutex
	left  int64
	taken map[string]int64
}

// NewStock creates a stock of n units.
func NewStock(n int64) *Stock { return &Stock{left: n, taken: map[string]int64{}} }

// Reserve takes n units for key. It returns false, taking nothing, when fewer
// than n are left: stock never goes negative (no overselling).
func (s *Stock) Reserve(key string, n int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, done := s.taken[key]; done {
		return true
	}
	if n <= 0 || s.left < n {
		return false
	}
	s.left -= n
	s.taken[key] = n
	return true
}

// Release gives back what key took, once.
func (s *Stock) Release(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := s.taken[key]; ok {
		s.left += n
		delete(s.taken, key)
	}
}

// Left reports the units still available.
func (s *Stock) Left() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.left
}
