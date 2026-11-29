package order_test

import (
	"regexp"
	"testing"

	orderUtils "ecommerce-be/order/utils"
)

func TestOrderNumberUtilFormat(t *testing.T) {
	orderNumber := orderUtils.FormatOrderNumber(1, 42)

	if orderNumber != "ORD1000042" {
		t.Fatalf("order number format mismatch: %s", orderNumber)
	}
}

func TestOrderNumberUtilFormatShape(t *testing.T) {
	pattern := regexp.MustCompile(`^ORD\d+[0-9]{6}$`)
	for _, seller := range []uint{1, 9, 42} {
		orderNumber := orderUtils.FormatOrderNumber(seller, 7)
		if !pattern.MatchString(orderNumber) {
			t.Fatalf("order number format mismatch for seller %d: %s", seller, orderNumber)
		}
	}
}

func TestOrderNumberUtilSellerSegmentDistinct(t *testing.T) {
	sellerOne := orderUtils.FormatOrderNumber(1, 1)
	sellerTwo := orderUtils.FormatOrderNumber(2, 1)

	if sellerOne == sellerTwo {
		t.Fatalf("distinct sellers must not share a number: %s", sellerOne)
	}
}
