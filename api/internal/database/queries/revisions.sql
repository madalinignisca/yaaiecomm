-- name: CreateProductRevisionAtomic :one
INSERT INTO product_revisions (product_id, revision, snapshot, change_summary, created_by)
SELECT $1, COALESCE(MAX(revision), 0) + 1, $2, $3, $4
FROM product_revisions
WHERE product_id = $1
RETURNING *;

-- name: ListProductRevisions :many
SELECT pr.id, pr.product_id, pr.revision, pr.change_summary, pr.created_by, pr.created_at,
       COALESCE(au.name, '') AS created_by_name
FROM product_revisions pr
LEFT JOIN admin_users au ON au.id = pr.created_by
WHERE pr.product_id = $1
ORDER BY pr.revision DESC
LIMIT $2 OFFSET $3;

-- name: GetProductRevision :one
SELECT * FROM product_revisions
WHERE product_id = $1 AND revision = $2;

-- name: CountProductRevisions :one
SELECT COUNT(*) FROM product_revisions
WHERE product_id = $1;

-- name: LogProductPrice :exec
INSERT INTO product_price_log (product_id, variant_id, price)
VALUES ($1, $2, $3);

-- name: GetLowestProductPriceInPeriod :one
SELECT COALESCE(MIN(price), 0)::numeric(12,2) AS lowest_price
FROM product_price_log
WHERE product_id = $1
  AND variant_id IS NULL
  AND recorded_at >= $2;

-- name: GetLowestVariantPriceInPeriod :one
SELECT COALESCE(MIN(price), 0)::numeric(12,2) AS lowest_price
FROM product_price_log
WHERE variant_id = $1
  AND recorded_at >= $2;
