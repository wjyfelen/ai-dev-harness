// Package promo is a small reference implementation of common e-commerce
// promotions: coupons, free gifts (gift), discounted add-on purchases
// (addon) and bundles (combo).
//
// It exists so that the example knowledge base under knowledge/ has real code
// to anchor to: every OFFICIAL entry cites functions in this package, and the
// knowledge-anchor-check CI gate turns red when a cited function is renamed or
// removed without the entry being updated.
//
// Money is held in minor units (cents) as int64 to avoid floating-point error.
// Storage, concurrency across processes and payment are out of scope; where a
// real system would need a database guarantee the comment says so.
package promo
