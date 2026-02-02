-- name: GetUserSegmentations :many
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = $1
ORDER BY segmentation_type, segmentation_name;

-- name: GetUserSegmentationsPaginated :many
SELECT id, segmentation_type, segmentation_name, data
FROM segmentations
WHERE user_id = $1 AND id > $2
ORDER BY id
LIMIT $3;

-- name: CountSegmentations :one
SELECT COUNT(*) FROM segmentations;
