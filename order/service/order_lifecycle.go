package service

import (
	"context"
	"strings"
	"time"

	"ecommerce-be/common/constants"
	"ecommerce-be/common/db"
	"ecommerce-be/common/sequence"
	inventoryEntity "ecommerce-be/inventory/entity"
	inventoryModel "ecommerce-be/inventory/model"
	"ecommerce-be/order/entity"
	orderError "ecommerce-be/order/error"
	"ecommerce-be/order/factory"
	"ecommerce-be/order/mapper"
	"ecommerce-be/order/model"
	orderUtils "ecommerce-be/order/utils"
	promotionModel "ecommerce-be/promotion/model"
)

const reservationExpiresInMinutes = 5

// CreateOrder executes checkout->order conversion.
//
// Steps:
//  1. Validate fulfillment and status preconditions.
//  2. Read enriched cart snapshot from cart service (items + promo breakdown).
//  3. Lock cart (active -> checkout).
//  4. In one transaction: create order graph, reserve inventory, convert cart, create fresh active cart.
//  5. If order status is confirmed, update reservation status to confirmed.
//  6. On failure, unlock cart back to active.
func (s *OrderServiceImpl) CreateOrder(
	ctx context.Context,
	userID, sellerID uint,
	req model.CreateOrderRequest,
) (*model.OrderResponse, error) {
	// Step 1-4: validate request + cart context and acquire checkout lock.
	createCtx, err := s.prepareCreateOrder(ctx, userID, sellerID, req)
	if err != nil {
		return nil, err
	}

	converted := false
	defer func() {
		if !converted {
			_ = s.cartSvc.UnlockCheckoutCart(
				context.Background(),
				createCtx.lockedCart.ID,
			)
		}
	}()

	// Step 5: run full order conversion transaction (all-or-nothing).
	resp, err := s.executeCreateOrderTransaction(ctx, userID, sellerID, req, createCtx)
	if err != nil {
		return nil, err
	}

	converted = true

	// Post-commit: orders born confirmed (COD) plan immediately. Planner
	// failures never fail creation (log-only inside).
	if resp.Status == entity.ORDER_STATUS_CONFIRMED {
		s.afterConfirmTrigger(ctx, resp.ID, &sellerID)
	}
	return resp, nil
}

// prepareCreateOrder validates request inputs and acquires a cart checkout lock.
func (s *OrderServiceImpl) prepareCreateOrder(
	ctx context.Context,
	userID, sellerID uint,
	req model.CreateOrderRequest,
) (*createOrderContext, error) {
	fulfillmentType, err := normalizeFulfillmentType(req.FulfillmentType)
	if err != nil {
		return nil, err
	}

	orderStatus, err := normalizeCreateOrderStatus(req.Status)
	if err != nil {
		return nil, err
	}

	cartSnapshot, err := s.cartSvc.GetUserCart(ctx, userID, sellerID)
	if err != nil {
		return nil, err
	}
	if len(cartSnapshot.Items) == 0 {
		return nil, orderError.ErrCartEmpty
	}

	lockedCart, err := s.cartSvc.LockActiveCartForCheckout(ctx, userID)
	if err != nil {
		return nil, err
	}

	shippingAddress, billingAddress, err := s.loadAndValidateAddresses(
		ctx,
		userID,
		req.ShippingAddressID,
		req.BillingAddressID,
	)
	if err != nil {
		_ = s.cartSvc.UnlockCheckoutCart(context.Background(), lockedCart.ID)
		return nil, err
	}

	return &createOrderContext{
		fulfillmentType: fulfillmentType,
		orderStatus:     orderStatus,
		cartSnapshot:    cartSnapshot,
		lockedCart:      lockedCart,
		shippingAddress: shippingAddress,
		billingAddress:  billingAddress,
	}, nil
}

// executeCreateOrderTransaction persists order snapshots, handles reservation state,
// converts the cart, and returns a hydrated order response.
func (s *OrderServiceImpl) executeCreateOrderTransaction(
	ctx context.Context,
	userID, sellerID uint,
	req model.CreateOrderRequest,
	createCtx *createOrderContext,
) (*model.OrderResponse, error) {
	return db.WithTransactionResult(
		ctx,
		func(txCtx context.Context) (*model.OrderResponse, error) {
			order, err := s.persistOrderSnapshotGraph(txCtx, userID, sellerID, req, createCtx)
			if err != nil {
				return nil, err
			}

			if err := s.handleCreateOrderReservation(txCtx, sellerID,
				order.ID, createCtx); err != nil {
				return nil, err
			}

			if err := s.cartSvc.MarkCartConverted(txCtx, createCtx.lockedCart.ID,
				order.ID, userID); err != nil {
				return nil, err
			}

			return s.loadCreateOrderResponse(txCtx, order.ID, sellerID)
		},
	)
}

// persistOrderSnapshotGraph writes root order row plus all immutable snapshot tables.
func (s *OrderServiceImpl) persistOrderSnapshotGraph(
	txCtx context.Context,
	userID, sellerID uint,
	req model.CreateOrderRequest,
	createCtx *createOrderContext,
) (*entity.Order, error) {
	now := time.Now().UTC()
	order, err := s.buildCreateOrderEntity(txCtx, userID, sellerID, req, createCtx, now)
	if err != nil {
		return nil, err
	}
	if err := s.orderRepo.CreateOrder(txCtx, order); err != nil {
		return nil, err
	}

	orderItems := factory.BuildOrderItemsFromCartSnapshot(order.ID, createCtx.cartSnapshot)
	if err := s.orderRepo.CreateOrderItems(txCtx, orderItems); err != nil {
		return nil, err
	}

	orderAddresses := factory.BuildOrderAddressesFromUserAddresses(
		order.ID,
		createCtx.shippingAddress,
		createCtx.billingAddress,
	)
	if err := s.orderRepo.CreateOrderAddresses(txCtx, orderAddresses); err != nil {
		return nil, err
	}

	orderPromotions := factory.BuildOrderAppliedPromotionsFromCartSnapshot(
		order.ID,
		createCtx.cartSnapshot,
	)
	if err := s.orderRepo.CreateOrderAppliedPromotions(txCtx, orderPromotions); err != nil {
		return nil, err
	}

	orderCoupons := factory.BuildOrderAppliedCouponsFromCartSnapshot(
		order.ID,
		createCtx.cartSnapshot,
	)
	if err := s.orderRepo.CreateOrderAppliedCoupons(txCtx, orderCoupons); err != nil {
		return nil, err
	}

	appliedCouponIDs := make([]uint, 0, len(createCtx.cartSnapshot.AppliedCoupons))
	for _, c := range createCtx.cartSnapshot.AppliedCoupons {
		appliedCouponIDs = append(appliedCouponIDs, c.DiscountCodeID)
	}
	if err := s.cartSvc.RevalidateCouponsForCheckout(
		txCtx,
		userID,
		sellerID,
		createCtx.lockedCart.ID,
		appliedCouponIDs,
	); err != nil {
		return nil, err
	}

	if err := s.recordCouponUsagesFromCart(txCtx, order.ID, userID, createCtx.cartSnapshot); err != nil {
		return nil, err
	}

	itemPromotions := factory.BuildOrderItemAppliedPromotionsFromCartSnapshot(
		order.ID,
		createCtx.cartSnapshot,
		orderItems,
	)
	if err := s.orderRepo.CreateOrderItemAppliedPromotions(txCtx, itemPromotions); err != nil {
		return nil, err
	}

	if err := s.orderHistoryRepo.CreateHistoryEntry(
		txCtx,
		mapper.BuildOrderCreatedHistory(
			order.ID,
			userID,
			constants.CUSTOMER_ROLE_NAME,
			createCtx.orderStatus.String(),
		),
	); err != nil {
		return nil, err
	}

	return order, nil
}

func (s *OrderServiceImpl) recordCouponUsagesFromCart(
	txCtx context.Context,
	orderID, userID uint,
	cart *model.CartResponse,
) error {
	if s.couponApplySvc == nil || cart == nil || len(cart.AppliedCoupons) == 0 {
		return nil
	}
	original := cart.Summary.AfterDiscount.AmountCents + cart.Summary.CouponDiscount.AmountCents
	records := make([]promotionModel.CouponUsageRecord, 0, len(cart.AppliedCoupons))
	for _, c := range cart.AppliedCoupons {
		records = append(records, promotionModel.CouponUsageRecord{
			DiscountCodeID:      c.DiscountCodeID,
			DiscountAmountCents: c.Discount.AmountCents + c.ShippingDiscount.AmountCents,
			OriginalAmountCents: original,
		})
	}
	return s.couponApplySvc.RecordCouponUsages(txCtx, orderID, userID, records)
}

// buildCreateOrderEntity maps request/cart snapshot totals into the persisted order row.
// The order number is allocated from the seller's sequence on ctx, which is the
// creation transaction: the counter bump rolls back with a failed insert.
func (s *OrderServiceImpl) buildCreateOrderEntity(
	ctx context.Context,
	userID, sellerID uint,
	req model.CreateOrderRequest,
	createCtx *createOrderContext,
	now time.Time,
) (*entity.Order, error) {
	seq, err := sequence.Next(ctx, sellerID, sequence.ScopeOrder, 1)
	if err != nil {
		return nil, err
	}
	shippingCents := int64(0)
	if createCtx.cartSnapshot.Summary.Shipping != nil {
		shippingCents = createCtx.cartSnapshot.Summary.Shipping.AmountCents
	}
	return mapper.BuildOrderEntity(
		userID,
		sellerID,
		orderUtils.FormatOrderNumber(sellerID, seq),
		createCtx.fulfillmentType,
		createCtx.orderStatus,
		req.Metadata,
		createCtx.cartSnapshot.Summary.Subtotal.AmountCents,
		createCtx.cartSnapshot.Summary.TotalDiscount.AmountCents,
		shippingCents,
		createCtx.cartSnapshot.Summary.Tax.AmountCents,
		createCtx.cartSnapshot.Summary.Total.AmountCents,
		now,
	), nil
}

// handleCreateOrderReservation creates reservation for reservable statuses and
// confirms it immediately when order is directly created as confirmed.
func (s *OrderServiceImpl) handleCreateOrderReservation(
	txCtx context.Context,
	sellerID, orderID uint,
	createCtx *createOrderContext,
) error {
	if !shouldReserveInventoryOnCreate(createCtx.orderStatus) {
		return nil
	}

	if _, err := s.inventoryReserveSvc.CreateReservation(txCtx, sellerID,
		inventoryModel.ReservationRequest{
			ReferenceId:      orderID,
			ExpiresInMinutes: reservationExpiresInMinutes,
			Items:            buildReservationItems(createCtx.cartSnapshot.Items),
		}); err != nil {
		return err
	}

	if createCtx.orderStatus == entity.ORDER_STATUS_CONFIRMED {
		return s.inventoryReserveSvc.UpdateReservationStatus(
			txCtx,
			sellerID,
			inventoryModel.UpdateReservationStatusRequest{
				ReferenceId: orderID,
				Status:      inventoryEntity.ResConfirmed,
			},
		)
	}
	return nil
}

// loadCreateOrderResponse reads order with associations and maps it to API response.
func (s *OrderServiceImpl) loadCreateOrderResponse(
	txCtx context.Context,
	orderID uint,
	sellerID uint,
) (*model.OrderResponse, error) {
	freshOrder, err := s.orderRepo.FindOrderByID(txCtx, orderID)
	if err != nil {
		return nil, err
	}
	if freshOrder == nil {
		return nil, orderError.ErrOrderNotFound
	}
	ccy, err := s.orderCurrency(txCtx, sellerID)
	if err != nil {
		return nil, err
	}
	return factory.BuildOrderResponseFromEntity(freshOrder, nil, ccy), nil
}

// UpdateOrderStatus validates transition and applies inventory/cart side effects atomically.
func (s *OrderServiceImpl) UpdateOrderStatus(
	ctx context.Context,
	sellerID uint,
	orderID uint,
	req model.UpdateOrderStatusRequest,
) (*model.UpdateStatusResponse, error) {
	order, err := s.orderRepo.FindOrderByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	target, err := s.validateUpdateOrderStatusInput(order, sellerID, req)
	if err != nil {
		return nil, err
	}

	prev := order.Status
	now := time.Now().UTC()
	err = db.WithTransaction(ctx, func(txCtx context.Context) error {
		return s.applyUpdateOrderStatusTx(txCtx, order, sellerID,
			prev, target, now, req)
	})
	if err != nil {
		return nil, err
	}

	// Post-commit: any path landing on CONFIRMED (seller patch, admin)
	// plans fulfillment. Idempotent: covered orders return the live set.
	if confirmedTarget(target) {
		s.afterConfirmTrigger(ctx, order.ID, &sellerID)
	}

	return &model.UpdateStatusResponse{
		ID:             order.ID,
		OrderNumber:    order.OrderNumber,
		PreviousStatus: prev,
		Status:         target,
		TransactionID:  req.TransactionID,
		UpdatedAt:      now,
	}, nil
}

// validateUpdateOrderStatusInput verifies seller access, transition validity, and required fields.
func (s *OrderServiceImpl) validateUpdateOrderStatusInput(
	order *entity.Order,
	sellerID uint,
	req model.UpdateOrderStatusRequest,
) (entity.OrderStatus, error) {
	if order == nil || order.SellerID == nil || *order.SellerID != sellerID {
		return "", orderError.ErrOrderNotFound
	}

	target := normalizeOrderStatus(req.Status)
	if !target.IsValid() {
		return "", orderError.ErrInvalidOrderStatus
	}
	if !orderUtils.IsValidTransition(order.Status, target) {
		return "", orderError.ErrInvalidStatusTransition(
			order.Status.String(), target.String())
	}

	required := orderUtils.RequiredFieldsForTransition(order.Status, target)
	for _, field := range required {
		switch field {
		case "transactionId":
			if req.TransactionID == nil || strings.TrimSpace(*req.TransactionID) == "" {
				return "", orderError.ErrTransactionIDRequired
			}
		case "failureReason":
			if req.FailureReason == nil || strings.TrimSpace(*req.FailureReason) == "" {
				return "", orderError.ErrFailureReasonRequired
			}
		}
	}
	return target, nil
}

// applyUpdateOrderStatusTx applies order status updates and all dependent side effects in one transaction.
func (s *OrderServiceImpl) applyUpdateOrderStatusTx(
	txCtx context.Context,
	order *entity.Order,
	sellerID uint,
	prev, target entity.OrderStatus,
	now time.Time,
	req model.UpdateOrderStatusRequest,
) error {
	if err := s.orderRepo.UpdateOrderStatus(txCtx, order.ID, target); err != nil {
		return err
	}
	if target == entity.ORDER_STATUS_CONFIRMED {
		if err := s.orderRepo.UpdateOrderPaidAt(txCtx, order.ID, now); err != nil {
			return err
		}
	}
	if req.TransactionID != nil && strings.TrimSpace(*req.TransactionID) != "" {
		if err := s.orderRepo.UpdateOrderTransactionID(
			txCtx,
			order.ID,
			strings.TrimSpace(*req.TransactionID),
		); err != nil {
			return err
		}
	}
	if err := s.updateReservationForOrderStatus(txCtx, sellerID,
		order.ID, target); err != nil {
		return err
	}
	if target == entity.ORDER_STATUS_FAILED {
		if err := s.reactivateCartForOrder(txCtx, order.ID); err != nil {
			return err
		}
	}
	return s.createSellerStatusHistoryEntry(
		txCtx,
		order.ID,
		sellerID,
		prev,
		target,
		req,
	)
}

// updateReservationForOrderStatus maps order status transition to reservation side effects.
func (s *OrderServiceImpl) updateReservationForOrderStatus(
	txCtx context.Context,
	sellerID, orderID uint,
	target entity.OrderStatus,
) error {
	resStatus := mapOrderStatusToReservationStatus(target)
	if resStatus == "" {
		return nil
	}
	return s.inventoryReserveSvc.UpdateReservationStatus(
		txCtx,
		sellerID,
		inventoryModel.UpdateReservationStatusRequest{
			ReferenceId: orderID,
			Status:      resStatus,
		},
	)
}

// createSellerStatusHistoryEntry appends order_history audit row for seller-driven transitions.
func (s *OrderServiceImpl) createSellerStatusHistoryEntry(
	txCtx context.Context,
	orderID, sellerID uint,
	prev, target entity.OrderStatus,
	req model.UpdateOrderStatusRequest,
) error {
	note := req.Note
	if req.FailureReason != nil && target == entity.ORDER_STATUS_FAILED {
		note = req.FailureReason
	}
	return s.orderHistoryRepo.CreateHistoryEntry(
		txCtx,
		mapper.BuildOrderTransitionHistory(
			orderID,
			prev,
			target,
			sellerID,
			constants.SELLER_ROLE_NAME,
			req.TransactionID,
			req.FailureReason,
			note,
			req.Metadata,
		),
	)
}

// AttachTransactionID links our internal payment transaction id to the order.
func (s *OrderServiceImpl) AttachTransactionID(
	ctx context.Context,
	orderID, sellerID uint,
	transactionID string,
) error {
	order, err := s.orderRepo.FindOrderByID(ctx, orderID)
	if err != nil {
		return err
	}
	if order == nil || order.SellerID == nil || *order.SellerID != sellerID {
		return orderError.ErrOrderNotFound
	}
	return s.orderRepo.UpdateOrderTransactionID(ctx, orderID, transactionID)
}

// ConfirmPaymentByTransactionID marks a pending order confirmed once its payment is captured.
func (s *OrderServiceImpl) ConfirmPaymentByTransactionID(
	ctx context.Context,
	transactionID string,
) error {
	order, err := s.orderRepo.FindOrderByTransactionID(ctx, transactionID)
	if err != nil {
		return err
	}
	if order == nil {
		return nil
	}
	if order.Status != entity.ORDER_STATUS_PENDING {
		// Not pending (already confirmed/failed) — no-op so late webhooks don't regress.
		return nil
	}

	now := time.Now().UTC()
	if err := db.WithTransaction(ctx, func(txCtx context.Context) error {
		prev := order.Status
		target := entity.ORDER_STATUS_CONFIRMED
		txID := transactionID
		req := model.UpdateOrderStatusRequest{
			Status:        target,
			TransactionID: &txID,
		}
		return s.applyUpdateOrderStatusTx(txCtx, order, *order.SellerID,
			prev, target, now, req)
	}); err != nil {
		return err
	}

	// Post-commit: payment capture confirms the order and plans fulfillment.
	s.afterConfirmTrigger(ctx, order.ID, order.SellerID)
	return nil
}

// FailPaymentByTransactionID marks a pending order failed when its payment fails.
func (s *OrderServiceImpl) FailPaymentByTransactionID(
	ctx context.Context,
	transactionID, reason string,
) error {
	order, err := s.orderRepo.FindOrderByTransactionID(ctx, transactionID)
	if err != nil {
		return err
	}
	if order == nil {
		return nil
	}
	if order.Status != entity.ORDER_STATUS_PENDING {
		return nil
	}

	now := time.Now().UTC()
	return db.WithTransaction(ctx, func(txCtx context.Context) error {
		prev := order.Status
		target := entity.ORDER_STATUS_FAILED
		failureReason := reason
		req := model.UpdateOrderStatusRequest{
			Status:        target,
			FailureReason: &failureReason,
		}
		return s.applyUpdateOrderStatusTx(txCtx, order, *order.SellerID,
			prev, target, now, req)
	})
}

// CancelOrder performs customer-initiated cancellation with reservation release.
func (s *OrderServiceImpl) CancelOrder(
	ctx context.Context,
	userID uint,
	orderID uint,
	req model.CancelOrderRequest,
) (*model.UpdateStatusResponse, error) {
	order, err := s.orderRepo.FindOrderByID(ctx, orderID)
	if err != nil {
		return nil, err
	}
	if err := s.validateCancelOrderInput(order, userID); err != nil {
		return nil, err
	}

	prev := order.Status
	now := time.Now().UTC()
	err = db.WithTransaction(ctx, func(txCtx context.Context) error {
		return s.applyCancelOrderTx(txCtx, order, userID, prev, req)
	})
	if err != nil {
		return nil, err
	}

	return &model.UpdateStatusResponse{
		ID:             order.ID,
		OrderNumber:    order.OrderNumber,
		PreviousStatus: prev,
		Status:         entity.ORDER_STATUS_CANCELLED,
		UpdatedAt:      now,
	}, nil
}

// validateCancelOrderInput ensures customer ownership and cancellable state.
func (s *OrderServiceImpl) validateCancelOrderInput(
	order *entity.Order,
	userID uint,
) error {
	if order == nil || order.UserID != userID {
		return orderError.ErrOrderNotFound
	}
	if order.Status != entity.ORDER_STATUS_PENDING &&
		order.Status != entity.ORDER_STATUS_CONFIRMED {
		return orderError.ErrOrderNotCancellable
	}
	return nil
}

// applyCancelOrderTx applies cancellation updates, reservation release, and audit history.
func (s *OrderServiceImpl) applyCancelOrderTx(
	txCtx context.Context,
	order *entity.Order,
	userID uint,
	prev entity.OrderStatus,
	req model.CancelOrderRequest,
) error {
	if err := s.orderRepo.UpdateOrderStatus(
		txCtx,
		order.ID,
		entity.ORDER_STATUS_CANCELLED,
	); err != nil {
		return err
	}

	orderSellerID := uint(0)
	if order.SellerID != nil {
		orderSellerID = *order.SellerID
	}
	if err := s.inventoryReserveSvc.UpdateReservationStatus(txCtx, orderSellerID,
		inventoryModel.UpdateReservationStatusRequest{
			ReferenceId: order.ID,
			Status:      inventoryEntity.ResCancelled,
		}); err != nil {
		return err
	}

	if prev == entity.ORDER_STATUS_PENDING {
		if err := s.reactivateCartForOrder(txCtx, order.ID); err != nil {
			return err
		}
	}

	return s.orderHistoryRepo.CreateHistoryEntry(
		txCtx,
		mapper.BuildOrderTransitionHistory(
			order.ID,
			prev,
			entity.ORDER_STATUS_CANCELLED,
			userID,
			constants.CUSTOMER_ROLE_NAME,
			nil,
			nil,
			req.Reason,
			nil,
		),
	)
}

func buildReservationItems(
	cartItems []model.CartItemWithPricingResponse,
) []inventoryModel.ReservationItem {
	result := make([]inventoryModel.ReservationItem, 0, len(cartItems))
	for _, item := range cartItems {
		result = append(result, inventoryModel.ReservationItem{
			VariantID:        item.VariantID,
			ReservedQuantity: uint(item.Quantity),
		})
	}
	return result
}

func shouldReserveInventoryOnCreate(status entity.OrderStatus) bool {
	return status == entity.ORDER_STATUS_PENDING ||
		status == entity.ORDER_STATUS_CONFIRMED
}

func mapOrderStatusToReservationStatus(
	status entity.OrderStatus,
) inventoryEntity.ReservationStatus {
	switch status {
	case entity.ORDER_STATUS_CONFIRMED:
		return inventoryEntity.ResConfirmed
	case entity.ORDER_STATUS_FAILED, entity.ORDER_STATUS_CANCELLED:
		return inventoryEntity.ResCancelled
	case entity.ORDER_STATUS_COMPLETED:
		return inventoryEntity.ResFulfilled
	default:
		return ""
	}
}

func (s *OrderServiceImpl) reactivateCartForOrder(
	ctx context.Context,
	orderID uint,
) error {
	return s.cartSvc.ReactivateCartByOrderID(ctx, orderID)
}
