-- name: FirstUserTitleText :one
-- The first part of a text-bearing user message is its text (partsJSON).
SELECT (m.content_parts->0->>'text')::text AS prompt
FROM messages m JOIN threads t ON t.id=m.thread_id
WHERE t.id=$1 AND t.owner_id=$2 AND m.author='USER'
  AND m.content_parts->0->>'text' <> ''
ORDER BY m.created_at,m.id LIMIT 1;

-- name: SetGeneratedTitle :execrows
UPDATE threads SET title=sqlc.arg(new_title), title_manual=false, title_revision=title_revision+1
WHERE id=sqlc.arg(id) AND owner_id=sqlc.arg(owner_id)
  AND title_revision=sqlc.arg(title_revision) AND title=sqlc.arg(previous_title)
  AND title_manual=sqlc.arg(title_manual)
  AND target_locked AND origin='CHAT';
