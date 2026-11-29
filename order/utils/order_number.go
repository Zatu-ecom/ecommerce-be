package utils

import "ecommerce-be/common/sequence"

// FormatOrderNumber renders the seller-facing order number:
// FormatOrderNumber(1, 42) == "ORD1000042".
//
// The sequence value comes from sequence.Next inside the order-creation
// transaction, so the number and the row commit together.
func FormatOrderNumber(sellerID uint, seq int64) string {
	return sequence.Format("ORD", sellerID, seq)
}
