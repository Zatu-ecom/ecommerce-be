package fulfillment_test

import (
	"fmt"
	"net/http"
	"regexp"

	"ecommerce-be/test/integration/helpers"

	"github.com/stretchr/testify/require"
)

// ─── Display numbers: shipment + order numbers on a planned box ─────────────
// Scenario: auto-planned draft carries a seller-scoped shipment number and the
// real order number next to the ids. Ids stay the keys; numbers are display.
func (s *FulfillmentSuite) TestDisplay_ShipmentAndOrderNumbers() {
	t := s.T()
	orderID := s.placeAndConfirmOrder(2, 1)

	shipments := s.listShipments(orderID)
	require.Len(t, shipments, 1)
	box := shipments[0].(map[string]any)

	shipmentNumber, ok := box["shipmentNumber"].(string)
	require.True(t, ok, "shipmentNumber must be present")
	require.Regexp(t, regexp.MustCompile(`^SHP\d+[0-9]{6}$`), shipmentNumber)
	// The seller segment is the owning seller's id.
	sellerID := box["sellerId"].(float64)
	require.Contains(t, shipmentNumber, fmt.Sprintf("SHP%d", int(sellerID)),
		"seller segment must be the owning seller: %s", shipmentNumber)

	orderNumber, ok := box["orderNumber"].(string)
	require.True(t, ok, "orderNumber must be present")
	require.Regexp(t, regexp.MustCompile(`^ORD\d+[0-9]{6}$`), orderNumber)
	require.Contains(t, orderNumber, fmt.Sprintf("ORD%d", int(sellerID)),
		"order number must carry the seller segment: %s", orderNumber)

	// The number must match the order it came from.
	w := s.customerClient.Get(t, fmt.Sprintf("/api/order/%d", orderID))
	orderResp := helpers.AssertSuccessResponse(t, w, http.StatusOK)
	require.Equal(t, orderResp["data"].(map[string]any)["orderNumber"], orderNumber)

	// Ids are still present and are the route keys.
	require.NotZero(t, box["id"])
	require.Equal(t, float64(orderID), box["orderId"])
}

// ─── Display numbers: distinct per box, per seller ──────────────────────────
// Scenario: two boxes in one seller never share a shipment number.
func (s *FulfillmentSuite) TestDisplay_ShipmentNumbersAreDistinct() {
	t := s.T()
	first := s.listShipments(s.placeAndConfirmOrder(2, 1))[0].(map[string]any)["shipmentNumber"]
	second := s.listShipments(s.placeAndConfirmOrder(2, 1))[0].(map[string]any)["shipmentNumber"]

	require.NotEqual(t, first, second, "each box gets its own number")
}

// ─── Expanded shapes: delivery address, pickup warehouse, item details ──────
// Scenario: a list row renders without extra client calls: full delivery
// address, the pickup warehouse with its address, and line items carrying the
// order-snapshot product details.
func (s *FulfillmentSuite) TestDisplay_ExpandedAddressAndItemDetails() {
	t := s.T()
	orderID := s.placeAndConfirmOrder(2, 2)

	shipments := s.listShipments(orderID)
	require.Len(t, shipments, 1)
	box := shipments[0].(map[string]any)

	// Delivery address object, not just the id.
	delivery, ok := box["deliveryAddress"].(map[string]any)
	require.True(t, ok, "deliveryAddress object must be present")
	require.NotEmpty(t, delivery["address"])
	require.NotEmpty(t, delivery["city"])
	require.NotEmpty(t, delivery["state"])
	require.NotEmpty(t, delivery["zipCode"])
	require.NotZero(t, delivery["countryId"])
	// The id remains for filters/patches.
	require.Equal(t, box["deliveryAddressId"], delivery["id"])

	// Pickup warehouse with its own address.
	pickup, ok := box["pickupLocation"].(map[string]any)
	require.True(t, ok, "pickupLocation object must be present")
	require.NotEmpty(t, pickup["name"])
	require.NotEmpty(t, pickup["type"])
	require.Equal(t, box["pickupLocationId"], pickup["id"])
	pickupAddr, ok := pickup["address"].(map[string]any)
	require.True(t, ok, "pickup address must be present")
	require.NotEmpty(t, pickupAddr["zipCode"])

	// Line items carry the order snapshot, not just ids + quantity.
	items, ok := box["items"].([]any)
	require.True(t, ok && len(items) == 1)
	line := items[0].(map[string]any)
	require.NotZero(t, line["orderItemId"])
	require.NotEmpty(t, line["productName"])
	require.NotNil(t, line["productId"])
	require.NotNil(t, line["variantId"])
	require.Equal(t, float64(2), line["quantity"])

	unitPrice, ok := line["unitPrice"].(map[string]any)
	require.True(t, ok, "unitPrice money object")
	lineTotal, ok := line["lineTotal"].(map[string]any)
	require.True(t, ok, "lineTotal money object")
	require.Equal(t,
		unitPrice["amountCents"].(float64)*line["quantity"].(float64),
		lineTotal["amountCents"].(float64),
		"lineTotal is unitPrice x quantity",
	)
}

// ─── Snapshot immutability: renaming a product does not rewrite a box ───────
// Scenario: change the product name after the order exists; the shipment line
// keeps the name the buyer actually bought.
func (s *FulfillmentSuite) TestDisplay_ItemDetailsUseOrderSnapshot() {
	t := s.T()
	orderID := s.placeAndConfirmOrder(2, 1)

	before := s.listShipments(orderID)[0].(map[string]any)["items"].([]any)[0].(map[string]any)
	originalName := before["productName"].(string)
	require.NotEmpty(t, originalName)

	w := s.johnClient().Put(t, "/api/product/1", map[string]any{
		"name": "Renamed After The Order",
	})
	require.Less(t, w.Code, 500, "product rename must not error: %s", w.Body.String())

	after := s.listShipments(orderID)[0].(map[string]any)["items"].([]any)[0].(map[string]any)
	require.Equal(t, originalName, after["productName"],
		"shipment lines must show what was bought, not the live catalog")
}
