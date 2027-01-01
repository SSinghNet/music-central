-- name: SaveToListen :exec
INSERT INTO to_listen (user_id, release_id) VALUES (@user_id, @release_id) ON CONFLICT DO NOTHING;

-- name: RemoveToListen :execrows
DELETE FROM to_listen WHERE user_id = @user_id AND release_id = @release_id;

-- name: ListToListen :many
SELECT to_listen.release_id, to_listen.saved_at, (count(*) OVER ())::integer AS total
FROM to_listen
WHERE to_listen.user_id = @user_id
ORDER BY to_listen.saved_at DESC, to_listen.release_id DESC
LIMIT @row_limit OFFSET @row_offset;

-- name: CopyToListen :exec
INSERT INTO to_listen (user_id, release_id, saved_at)
SELECT to_listen.user_id, @to_release_id, to_listen.saved_at
FROM to_listen
WHERE to_listen.release_id = @from_release_id
ON CONFLICT (user_id, release_id) DO UPDATE SET saved_at = greatest(to_listen.saved_at, excluded.saved_at);

-- name: DeleteHeardToListen :exec
DELETE FROM to_listen
WHERE to_listen.release_id = @release_id
  AND (EXISTS (SELECT 1 FROM reviews
               WHERE reviews.user_id = to_listen.user_id AND reviews.release_id = to_listen.release_id AND reviews.updated_at >= to_listen.saved_at)
       OR EXISTS (SELECT 1 FROM listened
                  WHERE listened.user_id = to_listen.user_id AND listened.release_id = to_listen.release_id AND listened.marked_at >= to_listen.saved_at));

-- name: DeleteReleaseToListen :exec
DELETE FROM to_listen WHERE release_id = @release_id;
