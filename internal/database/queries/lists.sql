-- name: InsertList :exec
INSERT INTO lists (id, user_id, name, description) VALUES (@id, @user_id, @name, @description);

-- name: ListExists :one
SELECT EXISTS (SELECT 1 FROM lists WHERE id = @id);

-- name: LockListOwner :one
SELECT user_id FROM lists WHERE id = @id FOR UPDATE;

-- name: UpdateList :exec
UPDATE lists
SET name = coalesce(sqlc.narg(name), name),
    description = coalesce(sqlc.narg(description), description)
WHERE id = @id;

-- name: TouchList :exec
UPDATE lists SET updated_at = now() WHERE id = @id;

-- name: DeleteList :exec
DELETE FROM lists WHERE id = @id;

-- name: ListUserListIDs :many
SELECT id, (count(*) OVER ())::integer AS total FROM lists WHERE user_id = @user_id ORDER BY updated_at DESC, id DESC LIMIT @row_limit OFFSET @row_offset;

-- name: ListsByID :many
SELECT lists.id, lists.user_id, lists.name, lists.description, lists.created_at, lists.updated_at,
       (SELECT count(*) FROM list_items WHERE list_items.list_id = lists.id)::integer AS item_count
FROM lists
WHERE lists.id = ANY(@ids::uuid[]);

-- name: ListItems :many
SELECT id, release_id, position, (count(*) OVER ())::integer AS total FROM list_items WHERE list_id = @list_id ORDER BY position LIMIT @row_limit OFFSET @row_offset;

-- name: GetListItem :one
SELECT id, release_id, position FROM list_items WHERE id = @id AND list_id = @list_id;

-- name: ReleaseListItems :many
SELECT list_id, id FROM list_items WHERE release_id = @release_id AND list_id = ANY(@list_ids::uuid[]);

-- name: CountListItems :one
SELECT count(*)::integer FROM list_items WHERE list_id = @list_id;

-- name: InsertListItem :exec
INSERT INTO list_items (id, list_id, release_id, position) VALUES (@id, @list_id, @release_id, @position);

-- name: DeleteListItem :exec
DELETE FROM list_items WHERE id = @id;

-- name: SetListItemPosition :exec
UPDATE list_items SET position = @position WHERE id = @id;

-- name: ShiftListItems :exec
UPDATE list_items
SET position = position + @shift_by::integer
WHERE list_id = @list_id AND position BETWEEN @first_position::integer AND @last_position::integer;

-- name: DeferConstraints :exec
SET CONSTRAINTS ALL DEFERRED;

-- name: ListCoverKeys :many
SELECT ranked.list_id, ranked.object_key, ranked.small_key
FROM (
    SELECT list_items.list_id, covers.object_key, coalesce(covers.small_key, covers.object_key) AS small_key,
           row_number() OVER (PARTITION BY list_items.list_id ORDER BY list_items.position) AS place
    FROM list_items
    JOIN covers ON covers.release_id = list_items.release_id AND covers.shown
    WHERE list_items.list_id = ANY(@list_ids::uuid[])
) AS ranked
WHERE ranked.place <= @most_covers::integer
ORDER BY ranked.list_id, ranked.place;
