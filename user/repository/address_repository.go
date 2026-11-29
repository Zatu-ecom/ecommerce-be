package repository

import (
	"context"
	"errors"

	"ecommerce-be/common/db"
	"ecommerce-be/user/entity"
	"ecommerce-be/user/utils/constant"

	"gorm.io/gorm"
)

// AddressRepository defines the interface for address data operations
type AddressRepository interface {
	// Address CRUD operations
	Create(ctx context.Context, address *entity.Address) error
	FindByID(ctx context.Context, id uint, userID uint) (*entity.Address, error)
	FindByUserID(ctx context.Context, userID uint) ([]entity.Address, error)
	Update(ctx context.Context, address *entity.Address) error
	Delete(ctx context.Context, id uint, userID uint) error
	SetDefault(ctx context.Context, id uint, userID uint) error
}

// AddressRepositoryImpl implements the AddressRepository interface
type AddressRepositoryImpl struct{}

// NewAddressRepository creates a new instance of AddressRepository
//
// No DB handle is injected: every method resolves db.DB(ctx) per call so it
// joins the caller's transaction instead of using a captured root pool.
func NewAddressRepository() AddressRepository {
	return &AddressRepositoryImpl{}
}

// Create creates a new address in the database
func (r *AddressRepositoryImpl) Create(ctx context.Context, address *entity.Address) error {
	// The first address for a user is always the default one. Decide that before
	// opening the atomic block so the intent does not depend on branch order.
	var count int64
	db.DB(ctx).Model(&entity.Address{}).Where("user_id = ?", address.UserID).Count(&count)
	if count == 0 {
		address.IsDefault = true
	}

	if count == 0 || address.IsDefault {
		return db.WithTransaction(ctx, func(ctx context.Context) error {
			// Reset all existing addresses to non-default if this one is default.
			// Use UpdateColumn to skip Address BeforeSave/BeforeUpdate hooks that
			// validate Type on an empty model (would fail with invalid address type).
			if address.IsDefault {
				if err := db.DB(ctx).Model(&entity.Address{}).
					Where("user_id = ?", address.UserID).
					UpdateColumn("is_default", false).Error; err != nil {
					return err
				}
			}
			return db.DB(ctx).Create(address).Error
		})
	}

	return db.DB(ctx).Create(address).Error
}

// FindByID finds an address by ID and user ID
func (r *AddressRepositoryImpl) FindByID(
	ctx context.Context,
	id uint,
	userID uint,
) (*entity.Address, error) {
	var address entity.Address
	result := db.DB(ctx).
		Preload("Country").
		Where("id = ? AND user_id = ?", id, userID).
		First(&address)
	if result.Error != nil {
		if errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return nil, errors.New(constant.ADDRESS_NOT_FOUND_MSG)
		}
		return nil, result.Error
	}
	return &address, nil
}

// FindByUserID finds all addresses for a user
func (r *AddressRepositoryImpl) FindByUserID(
	ctx context.Context,
	userID uint,
) ([]entity.Address, error) {
	var addresses []entity.Address
	result := db.DB(ctx).Preload("Country").Where("user_id = ?", userID).Find(&addresses)
	if result.Error != nil {
		return nil, result.Error
	}
	return addresses, nil
}

// Update updates an existing address
func (r *AddressRepositoryImpl) Update(ctx context.Context, address *entity.Address) error {
	return db.WithTransaction(ctx, func(ctx context.Context) error {
		// If setting as default, reset other addresses (skip hooks — empty model).
		if address.IsDefault {
			if err := db.DB(ctx).Model(&entity.Address{}).
				Where("user_id = ? AND id != ?", address.UserID, address.ID).
				UpdateColumn("is_default", false).Error; err != nil {
				return err
			}
		}
		return db.DB(ctx).Save(address).Error
	})
}

// Delete deletes an address by ID and user ID
func (r *AddressRepositoryImpl) Delete(ctx context.Context, id uint, userID uint) error {
	// Check if it's the default address
	var address entity.Address
	if err := db.DB(ctx).Where("id = ? AND user_id = ?", id, userID).First(&address).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New(constant.ADDRESS_NOT_FOUND_MSG)
		}
		return err
	}

	// Don't allow deletion if it's the only address and is default
	var count int64
	db.DB(ctx).Model(&entity.Address{}).Where("user_id = ?", userID).Count(&count)

	if address.IsDefault && count == 1 {
		return errors.New(constant.CANNOT_DELETE_ONLY_DEFAULT_ADDRESS_MSG)
	}

	return db.WithTransaction(ctx, func(ctx context.Context) error {
		if err := db.DB(ctx).Where("id = ? AND user_id = ?", id, userID).
			Delete(&entity.Address{}).Error; err != nil {
			return err
		}

		// If we deleted the default address and there are other addresses, set the first one as default
		if address.IsDefault && count > 1 {
			var newDefaultAddress entity.Address
			if err := db.DB(ctx).Where("user_id = ?", userID).First(&newDefaultAddress).Error; err == nil {
				newDefaultAddress.IsDefault = true
				return db.DB(ctx).Save(&newDefaultAddress).Error
			}
		}

		return nil
	})
}

// SetDefault sets an address as the default address
func (r *AddressRepositoryImpl) SetDefault(ctx context.Context, id uint, userID uint) error {
	return db.WithTransaction(ctx, func(ctx context.Context) error {
		// Reset all addresses to non-default (skip hooks — empty model).
		if err := db.DB(ctx).Model(&entity.Address{}).
			Where("user_id = ?", userID).
			UpdateColumn("is_default", false).Error; err != nil {
			return err
		}

		// Set the specified address as default
		address := entity.Address{}
		if err := db.DB(ctx).Where("id = ? AND user_id = ?", id, userID).
			First(&address).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errors.New(constant.ADDRESS_NOT_FOUND_MSG)
			}
			return err
		}

		address.IsDefault = true
		return db.DB(ctx).Save(&address).Error
	})
}
