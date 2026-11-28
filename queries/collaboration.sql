-- name: CreateChatChannel :one
INSERT INTO chat_channels (
    workspace_id,
    name,
    kind
)
VALUES (
    $1, $2, $3
)
RETURNING
    id,
    workspace_id,
    name,
    kind,
    created_at,
    updated_at;

-- name: GetChatChannel :one
SELECT
    id,
    workspace_id,
    name,
    kind,
    created_at,
    updated_at
FROM chat_channels
WHERE id = $1
  AND workspace_id = $2;

-- name: ListChatChannels :many
SELECT
    id,
    workspace_id,
    name,
    kind,
    created_at,
    updated_at
FROM chat_channels
WHERE workspace_id = $1
ORDER BY name ASC;

-- name: CreateChatMessage :one
INSERT INTO chat_messages (
    workspace_id,
    channel_id,
    sender_id,
    content
)
VALUES (
    $1, $2, $3, $4
)
RETURNING
    id,
    workspace_id,
    channel_id,
    sender_id,
    content,
    created_at,
    updated_at,
    deleted_at;

-- name: ListChannelMessages :many
SELECT
    id,
    workspace_id,
    channel_id,
    sender_id,
    content,
    created_at,
    updated_at,
    deleted_at
FROM chat_messages
WHERE channel_id = sqlc.arg(channel_id)
  AND workspace_id = sqlc.arg(workspace_id)
  AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size)
OFFSET sqlc.arg(page_offset);

-- name: CreateNotification :one
INSERT INTO notifications (
    recipient_user_id,
    workspace_id,
    event_type,
    related_entity_id,
    message
)
VALUES (
    $1, $2, $3, $4, $5
)
RETURNING
    id,
    recipient_user_id,
    workspace_id,
    event_type,
    related_entity_id,
    message,
    created_at,
    read_at;

-- name: IsWorkspaceNotificationRecipient :one
SELECT EXISTS (
    SELECT 1
    FROM workspace_members wm
    WHERE wm.workspace_id = sqlc.arg(workspace_id)
      AND wm.user_id = sqlc.arg(user_id)
    UNION ALL
    SELECT 1
    FROM workspace_invitations wi
    WHERE wi.workspace_id = sqlc.arg(workspace_id)
      AND wi.invitee_user_id = sqlc.arg(user_id)
      AND wi.status = 'pending'
);

-- name: CreateActivityLog :one
INSERT INTO activity_logs (
    actor_user_id,
    workspace_id,
    action_type,
    entity_type,
    entity_id,
    previous_value,
    new_value
)
VALUES (
    sqlc.arg(actor_user_id),
    sqlc.arg(workspace_id),
    sqlc.arg(action_type),
    sqlc.arg(entity_type),
    sqlc.arg(entity_id),
    sqlc.arg(previous_value)::jsonb,
    sqlc.arg(new_value)::jsonb
)
RETURNING
    id,
    actor_user_id,
    workspace_id,
    action_type,
    entity_type,
    entity_id,
    previous_value,
    new_value,
    created_at;

-- name: ListNotificationsForUser :many
SELECT
    id,
    recipient_user_id,
    workspace_id,
    event_type,
    related_entity_id,
    message,
    created_at,
    read_at
FROM notifications
WHERE recipient_user_id = $1
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size)
OFFSET sqlc.arg(page_offset);

-- name: MarkNotificationRead :one
UPDATE notifications
SET read_at = COALESCE(read_at, NOW())
WHERE id = $1
  AND recipient_user_id = $2
RETURNING
    id,
    recipient_user_id,
    workspace_id,
    event_type,
    related_entity_id,
    message,
    created_at,
    read_at;

-- name: MarkAllNotificationsRead :exec
UPDATE notifications
SET read_at = COALESCE(read_at, NOW())
WHERE recipient_user_id = $1;

-- name: ListActivityForWorkspace :many
SELECT
    id,
    actor_user_id,
    workspace_id,
    action_type,
    entity_type,
    entity_id,
    previous_value,
    new_value,
    created_at
FROM activity_logs
WHERE workspace_id = sqlc.arg(workspace_id)
ORDER BY created_at DESC, id DESC
LIMIT sqlc.arg(page_size)
OFFSET sqlc.arg(page_offset);

-- name: FindDirectConversationBetweenUsers :one
SELECT
    dc.id,
    dc.workspace_id,
    dc.created_at,
    dc.updated_at
FROM direct_conversations dc
JOIN direct_conversation_members m1
  ON m1.conversation_id = dc.id
 AND m1.user_id = sqlc.arg(user_a)
JOIN direct_conversation_members m2
  ON m2.conversation_id = dc.id
 AND m2.user_id = sqlc.arg(user_b)
WHERE (
    SELECT COUNT(*)
    FROM direct_conversation_members m
    WHERE m.conversation_id = dc.id
) = 2
  AND dc.workspace_id IS NOT DISTINCT FROM sqlc.narg(workspace_id)
ORDER BY dc.created_at ASC
LIMIT 1;

-- name: CreateDirectConversation :one
INSERT INTO direct_conversations (
    workspace_id
)
VALUES (
    $1
)
RETURNING
    id,
    workspace_id,
    created_at,
    updated_at;

-- name: AddDirectConversationMember :exec
INSERT INTO direct_conversation_members (
    conversation_id,
    user_id
)
VALUES (
    $1, $2
)
ON CONFLICT (conversation_id, user_id) DO NOTHING;

-- name: GetDirectConversation :one
SELECT
    id,
    workspace_id,
    created_at,
    updated_at
FROM direct_conversations
WHERE id = $1;

-- name: IsDirectConversationMember :one
SELECT EXISTS (
    SELECT 1
    FROM direct_conversation_members
    WHERE conversation_id = $1
      AND user_id = $2
);

-- name: ListDirectConversationsForUser :many
SELECT
    dc.id,
    dc.workspace_id,
    dc.created_at,
    dc.updated_at
FROM direct_conversations dc
JOIN direct_conversation_members dcm
  ON dcm.conversation_id = dc.id
WHERE dcm.user_id = $1
ORDER BY dc.updated_at DESC, dc.id DESC;

-- name: ListDirectConversationMembers :many
SELECT
    dcm.conversation_id,
    dcm.user_id,
    dcm.last_read_at,
    dcm.created_at,
    u.username,
    u.nickname,
    u.email
FROM direct_conversation_members dcm
JOIN users u ON u.id = dcm.user_id
WHERE dcm.conversation_id = $1
ORDER BY dcm.created_at ASC;

-- name: CreateDirectMessage :one
INSERT INTO direct_messages (
    conversation_id,
    sender_id,
    content
)
VALUES (
    $1, $2, $3
)
RETURNING
    id,
    conversation_id,
    sender_id,
    content,
    created_at,
    updated_at,
    deleted_at;

-- name: TouchDirectConversation :exec
UPDATE direct_conversations
SET updated_at = NOW()
WHERE id = $1;

-- name: GetDirectMessage :one
SELECT
    id,
    conversation_id,
    sender_id,
    content,
    created_at,
    updated_at,
    deleted_at
FROM direct_messages
WHERE id = $1
  AND conversation_id = $2
  AND deleted_at IS NULL;

-- name: ListDirectMessages :many
SELECT
    dm.id,
    dm.conversation_id,
    dm.sender_id,
    dm.content,
    dm.created_at,
    dm.updated_at,
    dm.deleted_at,
    u.username,
    u.nickname
FROM direct_messages dm
JOIN users u ON u.id = dm.sender_id
WHERE dm.conversation_id = sqlc.arg(conversation_id)
  AND dm.deleted_at IS NULL
ORDER BY dm.created_at DESC, dm.id DESC
LIMIT sqlc.arg(page_size)
OFFSET sqlc.arg(page_offset);

-- name: MarkDirectConversationRead :one
UPDATE direct_conversation_members
SET last_read_at = GREATEST(COALESCE(last_read_at, '-infinity'::timestamptz), sqlc.arg(read_at)::timestamptz)
WHERE conversation_id = sqlc.arg(conversation_id)
  AND user_id = sqlc.arg(user_id)
RETURNING
    conversation_id,
    user_id,
    last_read_at,
    created_at;
