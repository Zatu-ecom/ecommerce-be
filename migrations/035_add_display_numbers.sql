-- 035: Seller-scoped display numbers for orders and shipments.
-- Format: <PREFIX><sellerID><6-digit seq>, e.g. ORD1000001 / SHP1000001.
-- Counters live in Postgres (not Redis): a cache flush would re-issue numbers
-- and violate the unique index.

CREATE TABLE IF NOT EXISTS seller_sequence (
    seller_id  BIGINT      NOT NULL,
    scope      VARCHAR(32) NOT NULL,
    last_value BIGINT      NOT NULL DEFAULT 0 CHECK (last_value >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (seller_id, scope)
);

-- ── Shipment display number ────────────────────────────────────────────────
ALTER TABLE fulfillment_shipment ADD COLUMN IF NOT EXISTS shipment_number VARCHAR(40);

WITH numbered AS (
    SELECT id, seller_id,
           ROW_NUMBER() OVER (PARTITION BY seller_id ORDER BY created_at, id) AS seq
    FROM fulfillment_shipment
    WHERE shipment_number IS NULL
)
UPDATE fulfillment_shipment s
SET shipment_number = 'SHP' || numbered.seller_id || LPAD(numbered.seq::text, 6, '0')
FROM numbered
WHERE s.id = numbered.id;

ALTER TABLE fulfillment_shipment ALTER COLUMN shipment_number SET NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_fulfillment_shipment_number
    ON fulfillment_shipment(shipment_number);

INSERT INTO seller_sequence (seller_id, scope, last_value)
SELECT seller_id, 'shipment', COUNT(*)
FROM fulfillment_shipment
WHERE shipment_number IS NOT NULL
GROUP BY seller_id
ON CONFLICT (seller_id, scope)
DO UPDATE SET last_value = GREATEST(seller_sequence.last_value, EXCLUDED.last_value);

-- ── Renumber existing orders ───────────────────────────────────────────────
-- Dev reset: no production data exists, so legacy ORD-<epoch>-<hash>-<rand>
-- values are replaced outright. No fallback format is kept.
WITH numbered AS (
    SELECT id, seller_id,
           ROW_NUMBER() OVER (PARTITION BY seller_id ORDER BY created_at, id) AS seq
    FROM "order"
    WHERE seller_id IS NOT NULL
)
UPDATE "order" o
SET order_number = 'ORD' || numbered.seller_id || LPAD(numbered.seq::text, 6, '0')
FROM numbered
WHERE o.id = numbered.id;

INSERT INTO seller_sequence (seller_id, scope, last_value)
SELECT seller_id, 'order', COUNT(*)
FROM "order"
WHERE seller_id IS NOT NULL
GROUP BY seller_id
ON CONFLICT (seller_id, scope)
DO UPDATE SET last_value = GREATEST(seller_sequence.last_value, EXCLUDED.last_value);
