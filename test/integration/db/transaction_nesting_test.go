package db_test

import (
	"context"
	"errors"
	"testing"

	"ecommerce-be/common/db"
	"ecommerce-be/test/integration/setup"

	"github.com/stretchr/testify/require"
)

// TestWithTransaction_ReusesAmbientTransaction is the behavioural regression test
// for the outage where a repository called *gorm.DB.Begin() on a handle returned
// by db.DB(ctx) and committed it, which fails with gorm.ErrInvalidTransaction
// ("invalid transaction") because the handle's ConnPool is already a *sql.Tx.
//
// It proves db.WithTransaction composes safely: a repository-level call nested
// inside a service-level transaction joins the outer transaction instead of
// opening a second one.
func TestWithTransaction_ReusesAmbientTransaction(t *testing.T) {
	containers := setup.SetupTestContainers(t)
	db.SetDB(containers.DB)

	type probe struct {
		ID   uint `gorm:"primaryKey"`
		Name string
	}
	require.NoError(t, containers.DB.Exec(`DROP TABLE IF EXISTS tx_probe`).Error)
	require.NoError(t, containers.DB.AutoMigrate(&probe{}))
	t.Cleanup(func() { _ = containers.DB.Exec(`DROP TABLE IF EXISTS tx_probe`).Error })

	t.Run("nested call joins the outer transaction", func(t *testing.T) {
		require.NoError(t, db.WithTransaction(context.Background(), func(ctx context.Context) error {
			require.True(t, db.IsInTransaction(ctx), "outer block must be transactional")

			// A repository-style nested call must reuse, not nest.
			return db.WithTransaction(ctx, func(inner context.Context) error {
				require.True(t, db.IsInTransaction(inner))
				return db.DB(inner).Create(&probe{Name: "nested"}).Error
			})
		}))

		var n int64
		require.NoError(t, containers.DB.Model(&probe{}).Where("name = ?", "nested").Count(&n).Error)
		require.EqualValues(t, 1, n, "nested write should be committed with the outer transaction")
	})

	t.Run("outer rollback discards nested work", func(t *testing.T) {
		sentinel := errors.New("rollback please")

		err := db.WithTransaction(context.Background(), func(ctx context.Context) error {
			if err := db.WithTransaction(ctx, func(inner context.Context) error {
				return db.DB(inner).Create(&probe{Name: "discarded"}).Error
			}); err != nil {
				return err
			}
			return sentinel // force the outer transaction to roll back
		})
		require.ErrorIs(t, err, sentinel)

		var n int64
		require.NoError(t, containers.DB.Model(&probe{}).Where("name = ?", "discarded").Count(&n).Error)
		require.EqualValues(t, 0, n,
			"nested write must roll back with the outer transaction, not commit independently")
	})

	t.Run("repository never sees ErrInvalidTransaction", func(t *testing.T) {
		// This is the exact failure mode from the bug report: the nested block
		// used to call Begin() on an already-transactional handle.
		require.NoError(t, db.WithTransaction(context.Background(), func(ctx context.Context) error {
			var first probe
			if err := db.DB(ctx).Where("name = ?", "nested").First(&first).Error; err != nil {
				return err
			}
			return db.WithTransaction(ctx, func(inner context.Context) error {
				return db.DB(inner).Model(&probe{}).Where("id = ?", first.ID).
					Update("name", "nested-updated").Error
			})
		}))

		var updated probe
		require.NoError(t, containers.DB.Where("name = ?", "nested-updated").First(&updated).Error)
		require.NotZero(t, updated.ID)
	})
}
