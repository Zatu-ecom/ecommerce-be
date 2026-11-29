// Package sequence allocates seller-scoped display numbers (order numbers,
// shipment numbers) from Postgres counters.
//
// Counters live in the database, never in a cache: re-issuing a value after a
// cache flush would violate the unique index on the derived column. Allocation
// runs on db.DB(ctx), so it joins whatever transaction the caller owns and
// rolls back with it — a number is never consumed by a write that did not commit.
package sequence

import (
	"context"
	"fmt"
	"strconv"

	"ecommerce-be/common/db"
)

// Scope names one counter family per seller.
type Scope string

const (
	ScopeOrder    Scope = "order"
	ScopeShipment Scope = "shipment"
)

// seqDigits is the zero-padded width of the per-seller sequence segment.
const seqDigits = 6

// Next reserves n consecutive values for (sellerID, scope) and returns the
// FIRST value of the block. Callers format each value with Format.
//
// Gaps on rollback are expected and harmless: display numbers only need to be
// unique and monotonic, not contiguous.
func Next(ctx context.Context, sellerID uint, scope Scope, n int) (int64, error) {
	if sellerID == 0 {
		return 0, fmt.Errorf("sequence: seller id is required")
	}
	if n <= 0 {
		return 0, fmt.Errorf("sequence: block size must be positive, got %d", n)
	}

	var last int64
	err := db.DB(ctx).Raw(`
		INSERT INTO seller_sequence (seller_id, scope, last_value)
		VALUES (?, ?, ?)
		ON CONFLICT (seller_id, scope)
		DO UPDATE SET last_value = seller_sequence.last_value + EXCLUDED.last_value,
		              updated_at = NOW()
		RETURNING last_value`,
		sellerID, string(scope), n,
	).Scan(&last).Error
	if err != nil {
		return 0, fmt.Errorf("sequence: allocate %s for seller %d: %w", scope, sellerID, err)
	}

	return last - int64(n) + 1, nil
}

// Format renders prefix + sellerID + zero-padded sequence:
// Format("SHP", 1, 123) == "SHP1000123".
func Format(prefix string, sellerID uint, seq int64) string {
	return prefix + strconv.FormatUint(uint64(sellerID), 10) +
		fmt.Sprintf("%0*d", seqDigits, seq)
}
