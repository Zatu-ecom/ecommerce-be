package db

import (
	"context"

	"gorm.io/gorm"
)

// txKey is the context key for storing transaction
type txKey struct{}

// DB returns transaction if in transaction, otherwise connection pool
// Use this in all repository methods to get the correct *gorm.DB
// Automatically passes context to GORM for logging with correlationId, sellerId, userId
//
// Example:
//
//	func (r *ProductRepository) Create(ctx context.Context, product *entity.Product) error {
//	    return db.DB(ctx).Create(product).Error
//	}
func DB(ctx context.Context) *gorm.DB {
	if tx, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return tx.WithContext(ctx)
	}
	return GetDB().WithContext(ctx)
}

// IsInTransaction checks if the context is currently in a transaction
func IsInTransaction(ctx context.Context) bool {
	_, ok := ctx.Value(txKey{}).(*gorm.DB)
	return ok
}

// WithTransaction executes fn within a database transaction
// The transaction is stored in context and can be retrieved via db.DB(ctx)
// Supports nested calls - if already in a transaction, reuses the existing one
//
// Use this from services that own a unit of work AND from repositories that need
// several statements to be atomic: it is safe in both cases, because an ambient
// transaction is always reused rather than nested.
//
// Do NOT hand-roll *gorm.DB.Begin()/Commit()/Rollback(). DB(ctx) returns the
// ambient transaction when one exists, and calling Begin() on that handle fails
// with gorm.ErrInvalidTransaction because its ConnPool is already a *sql.Tx
// rather than a begin-able pool.
//
// Example:
//
//	err := db.WithTransaction(ctx, func(ctx context.Context) error {
//	    if err := s.orderRepo.Create(ctx, order); err != nil {
//	        return err // Rollback
//	    }
//	    if err := s.inventoryService.Reserve(ctx, items); err != nil {
//	        return err // Rollback
//	    }
//	    return nil // Commit
//	})
func WithTransaction(ctx context.Context, fn func(ctx context.Context) error) error {
	// Check if already in transaction (nested call)
	if _, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return fn(ctx) // Reuse existing transaction
	}

	// Start new transaction
	return GetDB().Transaction(func(tx *gorm.DB) error {
		txCtx := context.WithValue(ctx, txKey{}, tx)
		return fn(txCtx)
	})
}

// WithTransactionResult executes fn within a transaction and returns a result
// Use when you need to return a value from the transaction
//
// Example:
//
//	order, err := db.WithTransactionResult(ctx, func(ctx context.Context) (*entity.Order, error) {
//	    order := &entity.Order{...}
//	    if err := s.orderRepo.Create(ctx, order); err != nil {
//	        return nil, err
//	    }
//	    return order, nil
//	})
func WithTransactionResult[T any](
	ctx context.Context,
	fn func(ctx context.Context) (T, error),
) (T, error) {
	var result T

	// Check if already in transaction (nested call)
	if _, ok := ctx.Value(txKey{}).(*gorm.DB); ok {
		return fn(ctx)
	}

	// Start new transaction
	err := GetDB().Transaction(func(tx *gorm.DB) error {
		txCtx := context.WithValue(ctx, txKey{}, tx)
		var fnErr error
		result, fnErr = fn(txCtx)
		return fnErr
	})

	return result, err
}
