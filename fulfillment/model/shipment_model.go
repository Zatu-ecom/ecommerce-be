package model

import (
	"strings"
	"time"

	"ecommerce-be/common/filegateway"
	commonModel "ecommerce-be/common/model"
	"ecommerce-be/fulfillment/entity"
)

// ─── Shipment DTOs (api-contracts.md §§1–2, 4) ───────────────────────────────
// Times serialize RFC3339 (encoding/json default for time.Time). Ids are
// numbers. pickupLocationId/deliveryAddressId stay ids; the client loads
// addresses from the order API.

// CreateShipmentRequest is a manual draft for lines the planner did not cover.
type CreateShipmentRequest struct {
	OrderID          uint                  `json:"orderId" binding:"required"`
	PickupLocationID uint                  `json:"pickupLocationId" binding:"required"`
	Items            []ShipmentItemRequest `json:"items" binding:"required,min=1,dive"`
	WeightGrams      *int                  `json:"weightGrams" binding:"omitempty,gt=0"`
	LengthCm         *float64              `json:"lengthCm" binding:"omitempty,gt=0"`
	BreadthCm        *float64              `json:"breadthCm" binding:"omitempty,gt=0"`
	HeightCm         *float64              `json:"heightCm" binding:"omitempty,gt=0"`
}

// ShipmentItemRequest is one order line packed into the draft.
type ShipmentItemRequest struct {
	OrderItemID uint `json:"orderItemId" binding:"required"`
	Quantity    int  `json:"quantity" binding:"required,gt=0"`
}

// UpdateShipmentRequest patches draft measurements. At least one field is
// required (enforced in the service: struct tags cannot express it).
type UpdateShipmentRequest struct {
	WeightGrams *int     `json:"weightGrams" binding:"omitempty,gt=0"`
	LengthCm    *float64 `json:"lengthCm" binding:"omitempty,gt=0"`
	BreadthCm   *float64 `json:"breadthCm" binding:"omitempty,gt=0"`
	HeightCm    *float64 `json:"heightCm" binding:"omitempty,gt=0"`
}

// IsEmpty reports whether no field was sent.
func (r UpdateShipmentRequest) IsEmpty() bool {
	return r.WeightGrams == nil && r.LengthCm == nil &&
		r.BreadthCm == nil && r.HeightCm == nil
}

// ShipmentItemResponse is one box line. Names, SKU and prices come from the
// immutable order_item snapshot (what the buyer actually bought), so a renamed
// or deleted product never rewrites history. Image resolves the snapshot file
// reference to a usable URL at read time.
type ShipmentItemResponse struct {
	OrderItemID uint                           `json:"orderItemId"`
	ProductID   *uint                          `json:"productId"`
	VariantID   *uint                          `json:"variantId"`
	ProductName string                         `json:"productName"`
	VariantName *string                        `json:"variantName,omitempty"`
	SKU         *string                        `json:"sku,omitempty"`
	Image       *filegateway.FileAssetResponse `json:"image,omitempty"`
	Quantity    int                            `json:"quantity"`
	UnitPrice   commonModel.Money              `json:"unitPrice"`
	LineTotal   commonModel.Money              `json:"lineTotal"`
	Attributes  map[string]any                 `json:"attributes,omitempty"`
}

// ShipmentAddressResponse is a full postal address: the delivery snapshot or a
// warehouse. Ids stay for compatibility; the object is display data.
type ShipmentAddressResponse struct {
	ID        uint     `json:"id,omitempty"`
	Type      string   `json:"type,omitempty"`
	Address   string   `json:"address"`
	Landmark  string   `json:"landmark,omitempty"`
	City      string   `json:"city"`
	State     string   `json:"state"`
	ZipCode   string   `json:"zipCode"`
	CountryID uint     `json:"countryId"`
	Latitude  *float64 `json:"latitude,omitempty"`
	Longitude *float64 `json:"longitude,omitempty"`
}

// ShipmentPickupLocationResponse is the warehouse a box ships from.
type ShipmentPickupLocationResponse struct {
	ID       uint                    `json:"id"`
	Name     string                  `json:"name"`
	Type     string                  `json:"type"`
	IsActive bool                    `json:"isActive"`
	Address  ShipmentAddressResponse `json:"address"`
}

// ShipmentResponseContext carries the per-order/per-warehouse lookups the
// shipment row itself does not own. Callers resolve each one page-scoped and
// leave it zero/nil when the lookup failed: display data never fails a read.
type ShipmentResponseContext struct {
	CurrencyCode    string
	OrderNumber     string
	DeliveryAddress *FulfillmentAddressView
	PickupLocation  *LocationSnapshotView
	// OrderItems maps orderItemId → order snapshot detail for this box's lines.
	OrderItems map[uint]FulfillmentOrderItemView
	// Media resolves an image file id to a URL; nil disables enrichment.
	Media map[string]*filegateway.FileAssetResponse
}

// ShipmentResponse is the full box shape (detail, plan, book responses).
// List rows reuse it WITH items and WITHOUT events/ndr (items are tiny and
// save clients N+1 detail calls; events/ndr stay detail-only).
type ShipmentResponse struct {
	ID                 uint                            `json:"id"`
	ShipmentNumber     string                          `json:"shipmentNumber"`
	OrderID            uint                            `json:"orderId"`
	OrderNumber        string                          `json:"orderNumber"`
	SellerID           uint                            `json:"sellerId"`
	Status             string                          `json:"status"`
	ProviderCode       *string                         `json:"providerCode"`
	AWB                *string                         `json:"awb"`
	CourierName        *string                         `json:"courierName"`
	ServiceCode        *string                         `json:"serviceCode"`
	PickupLocationID   *uint                           `json:"pickupLocationId"`
	PickupLocation     *ShipmentPickupLocationResponse `json:"pickupLocation,omitempty"`
	DeliveryAddressID  *uint                           `json:"deliveryAddressId"`
	DeliveryAddress    *ShipmentAddressResponse        `json:"deliveryAddress,omitempty"`
	WeightGrams        *int                            `json:"weightGrams"`
	LengthCm           *float64                        `json:"lengthCm"`
	BreadthCm          *float64                        `json:"breadthCm"`
	HeightCm           *float64                        `json:"heightCm"`
	COD                commonModel.Money               `json:"cod"`
	Rate               *commonModel.Money              `json:"rate"`
	Insured            bool                            `json:"insured"`
	ETD                *time.Time                      `json:"etd"`
	ShippedAt          *time.Time                      `json:"shippedAt"`
	DeliveredAt        *time.Time                      `json:"deliveredAt"`
	CancelledAt        *time.Time                      `json:"cancelledAt"`
	LastSyncedAt       *time.Time                      `json:"lastSyncedAt"`
	ReturnOfShipmentID *uint                           `json:"returnOfShipmentId"`
	BookRequestedAt    *time.Time                      `json:"bookRequestedAt"`
	BookAttempts       int                             `json:"bookAttempts"`
	Items              []ShipmentItemResponse          `json:"items,omitempty"`
	Events             []ShipmentEventResponse         `json:"events,omitempty"`
	NDR                *NDRRoundResponse               `json:"ndr,omitempty"`
	CreatedAt          time.Time                       `json:"createdAt"`
	UpdatedAt          time.Time                       `json:"updatedAt"`
}

// ShipmentEventResponse is one ledger row (seller-visible subset).
// Failure fields omit when empty so customer shapes carry no trace of them.
type ShipmentEventResponse struct {
	EventType      string    `json:"eventType"`
	FromStatus     *string   `json:"fromStatus,omitempty"`
	ToStatus       string    `json:"toStatus"`
	ProviderEvent  *string   `json:"providerEvent,omitempty"`
	Source         string    `json:"source"`
	FailureCode    *string   `json:"failureCode,omitempty"`
	FailureMessage *string   `json:"failureMessage,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
}

// NDRRoundResponse is the open NDR round, if any.
type NDRRoundResponse struct {
	AttemptNo   int        `json:"attemptNo"`
	NDRStatus   string     `json:"ndrStatus"`
	Reason      *string    `json:"reason"`
	ActionTaken *string    `json:"actionTaken"`
	ActedAt     *time.Time `json:"actedAt"`
	CreatedAt   time.Time  `json:"createdAt"`
}

// BookFailure is one per-draft failure inside a batch book response.
type BookFailure struct {
	ShipmentID uint   `json:"shipmentId"`
	Code       string `json:"code"`
	Message    string `json:"message"`
}

// NDRActionRequest answers the open NDR round: reattempt or convert to RTO.
type NDRActionRequest struct {
	Action      string `json:"action" binding:"required,oneof=reattempt rto"`
	AddressNote string `json:"addressNote" binding:"max=2000"`
}

// ReturnRequest creates a return box for a delivered original.
type ReturnRequest struct {
	Reason string                `json:"reason" binding:"required,max=2000"`
	Items  []ShipmentItemRequest `json:"items" binding:"required,min=1,dive"`
}

// PlanResult is the planner outcome. CreatedNew distinguishes 201 (new
// drafts) from 200 (already covered) for the plan endpoint.
type PlanResult struct {
	ShipmentIDs []uint
	CreatedNew  bool
}

// CurrencyFor resolves display currency metadata for an ISO code. Unknown
// codes fall back to a code-prefixed 2-decimal rendering (never blocks).
func CurrencyFor(code string) commonModel.CurrencyInfo {
	switch strings.ToUpper(strings.TrimSpace(code)) {
	case "", "INR":
		return commonModel.CurrencyInfo{Code: "INR", Symbol: "₹", DecimalDigits: 2}
	case "USD":
		return commonModel.CurrencyInfo{Code: "USD", Symbol: "$", DecimalDigits: 2}
	default:
		upper := strings.ToUpper(strings.TrimSpace(code))
		return commonModel.CurrencyInfo{Code: upper, Symbol: upper + " ", DecimalDigits: 2}
	}
}

// Money builds the shared Money object for a cents amount.
func Money(cents int64, currencyCode string) commonModel.Money {
	return commonModel.NewMoney(cents, CurrencyFor(currencyCode))
}

// MajorAmount renders integer minor units as provider-facing major units
// using the order currency (never hardcoded /100 — supports JPY 0dp, BHD 3dp).
func MajorAmount(cents int64, currencyCode string) float64 {
	return commonModel.FromCents(cents, CurrencyFor(currencyCode))
}

// MinorFromMajor converts a provider-quoted major amount to storage minor
// units. Excess precision is rejected; callers fall back to rounded value
// only when the provider sends noisy floats (rates path).
func MinorFromMajor(major float64, currencyCode string) (int64, error) {
	return CurrencyFor(currencyCode).ToCents(major)
}

// ToShipmentResponse maps a shipment + its items to the API shape. Everything
// not owned by the shipment row travels in ctx (order number, delivery
// address, pickup warehouse, line snapshots, media). Missing ctx entries
// degrade to absent fields rather than failing the read.
func ToShipmentResponse(
	shipment *entity.FulfillmentShipment,
	items []entity.FulfillmentShipmentItem,
	ctx ShipmentResponseContext,
) ShipmentResponse {
	resp := ShipmentResponse{
		ID:                 shipment.ID,
		ShipmentNumber:     shipment.ShipmentNumber,
		OrderID:            shipment.OrderID,
		OrderNumber:        ctx.OrderNumber,
		SellerID:           shipment.SellerID,
		Status:             shipment.Status.String(),
		ProviderCode:       shipment.ProviderCode,
		AWB:                shipment.AWB,
		CourierName:        shipment.CourierName,
		ServiceCode:        shipment.ServiceCode,
		PickupLocationID:   shipment.PickupLocationID,
		DeliveryAddressID:  shipment.DeliveryAddressID,
		WeightGrams:        shipment.WeightGrams,
		LengthCm:           shipment.LengthCm,
		BreadthCm:          shipment.BreadthCm,
		HeightCm:           shipment.HeightCm,
		COD:                Money(shipment.CodCents, ctx.CurrencyCode),
		Insured:            shipment.Insured,
		ETD:                shipment.ETD,
		ShippedAt:          shipment.ShippedAt,
		DeliveredAt:        shipment.DeliveredAt,
		CancelledAt:        shipment.CancelledAt,
		LastSyncedAt:       shipment.LastSyncedAt,
		ReturnOfShipmentID: shipment.ReturnOfShipmentID,
		BookRequestedAt:    shipment.BookRequestedAt,
		BookAttempts:       shipment.BookAttempts,
		CreatedAt:          shipment.CreatedAt,
		UpdatedAt:          shipment.UpdatedAt,
	}
	if shipment.RateCents != nil {
		rate := Money(*shipment.RateCents, ctx.CurrencyCode)
		resp.Rate = &rate
	}
	if ctx.DeliveryAddress != nil {
		addr := ToShipmentAddressResponse(ctx.DeliveryAddress)
		resp.DeliveryAddress = &addr
	}
	if ctx.PickupLocation != nil {
		loc := ToShipmentPickupLocationResponse(ctx.PickupLocation)
		resp.PickupLocation = &loc
	}
	resp.Items = make([]ShipmentItemResponse, 0, len(items))
	for _, item := range items {
		line := ShipmentItemResponse{
			OrderItemID: item.OrderItemID,
			Quantity:    item.Quantity,
			UnitPrice:   Money(0, ctx.CurrencyCode),
			LineTotal:   Money(0, ctx.CurrencyCode),
		}
		if detail, ok := ctx.OrderItems[item.OrderItemID]; ok {
			line.ProductID = detail.ProductID
			line.VariantID = detail.VariantID
			line.ProductName = detail.ProductName
			line.VariantName = detail.VariantName
			if detail.SKU != "" {
				sku := detail.SKU
				line.SKU = &sku
			}
			line.UnitPrice = Money(detail.UnitPriceCents, ctx.CurrencyCode)
			line.LineTotal = Money(int64(item.Quantity)*detail.UnitPriceCents, ctx.CurrencyCode)
			if len(detail.Attributes) > 0 {
				line.Attributes = map[string]any(detail.Attributes)
			}
			if detail.ImageFileID != nil {
				line.Image = ctx.Media[*detail.ImageFileID]
			}
			// Fall back to the stripped snapshot path when the file reference
			// no longer resolves (deleted asset).
			if line.Image == nil && detail.ImageURL != nil && *detail.ImageURL != "" {
				line.Image = &filegateway.FileAssetResponse{URL: *detail.ImageURL}
			}
		}
		resp.Items = append(resp.Items, line)
	}
	return resp
}

// ToShipmentAddressResponse maps the in-memory address view to the API shape.
func ToShipmentAddressResponse(addr *FulfillmentAddressView) ShipmentAddressResponse {
	if addr == nil {
		return ShipmentAddressResponse{}
	}
	return ShipmentAddressResponse{
		ID:        addr.ID,
		Type:      addr.Type,
		Address:   addr.Address,
		Landmark:  addr.Landmark,
		City:      addr.City,
		State:     addr.State,
		ZipCode:   addr.ZipCode,
		CountryID: addr.CountryID,
		Latitude:  addr.Latitude,
		Longitude: addr.Longitude,
	}
}

// ToShipmentPickupLocationResponse maps the warehouse view to the API shape.
func ToShipmentPickupLocationResponse(loc *LocationSnapshotView) ShipmentPickupLocationResponse {
	if loc == nil {
		return ShipmentPickupLocationResponse{}
	}
	return ShipmentPickupLocationResponse{
		ID:       loc.ID,
		Name:     loc.Name,
		Type:     loc.Type,
		IsActive: loc.IsActive,
		Address:  ToShipmentAddressResponse(&loc.Address),
	}
}

// ToShipmentEventResponse maps a ledger row to the seller-visible subset.
func ToShipmentEventResponse(event entity.FulfillmentShipmentEvent) ShipmentEventResponse {
	return ShipmentEventResponse{
		EventType:      event.EventType,
		FromStatus:     event.FromStatus,
		ToStatus:       event.ToStatus,
		ProviderEvent:  event.ProviderEvent,
		Source:         event.Source,
		FailureCode:    event.FailureCode,
		FailureMessage: event.FailureMessage,
		CreatedAt:      event.CreatedAt,
	}
}

// ToNDRRoundResponse maps the open NDR round (nil when none).
func ToNDRRoundResponse(round *entity.FulfillmentNDR) *NDRRoundResponse {
	if round == nil {
		return nil
	}
	return &NDRRoundResponse{
		AttemptNo:   round.AttemptNo,
		NDRStatus:   round.NDRStatus,
		Reason:      round.Reason,
		ActionTaken: round.ActionTaken,
		ActedAt:     round.ActedAt,
		CreatedAt:   round.CreatedAt,
	}
}
