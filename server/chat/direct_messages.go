package chat

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/ben-anass/DouzTach/internal/repository"
	"github.com/ben-anass/DouzTach/server/activity"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

// OpenDirectConversation finds or creates a 1:1 direct conversation between actorID
// and recipientID. When workspaceID is valid, both users must belong to that workspace.
func (s *Service) OpenDirectConversation(
	ctx context.Context,
	actorID, recipientID, workspaceID pgtype.UUID,
) (repository.DirectConversation, error) {
	if !actorID.Valid || !recipientID.Valid {
		return repository.DirectConversation{}, invalid("actor and recipient user IDs are required")
	}
	if actorID.Bytes == recipientID.Bytes {
		return repository.DirectConversation{}, invalid("cannot open a direct conversation with yourself")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return repository.DirectConversation{}, fmt.Errorf("begin direct conversation transaction: %w", err)
	}
	defer func() {
		_ = tx.Rollback(ctx)
	}()

	// Serialize concurrent 1:1 conversation creation for the same user pair.
	lockKey := directConversationLockKey(actorID, recipientID, workspaceID)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", lockKey); err != nil {
		return repository.DirectConversation{}, fmt.Errorf("acquire conversation lock: %w", err)
	}

	q := repository.New(tx)
	if _, err := q.GetUserByID(ctx, recipientID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return repository.DirectConversation{}, ErrNotFound
		}
		return repository.DirectConversation{}, fmt.Errorf("get recipient user: %w", err)
	}

	if workspaceID.Valid {
		if err := activity.RequireWorkspaceMember(ctx, q, workspaceID, actorID); err != nil {
			return repository.DirectConversation{}, err
		}
		if err := activity.RequireWorkspaceMember(ctx, q, workspaceID, recipientID); err != nil {
			return repository.DirectConversation{}, err
		}
	}

	existing, err := q.FindDirectConversationBetweenUsers(ctx, repository.FindDirectConversationBetweenUsersParams{
		UserA:       actorID,
		UserB:       recipientID,
		WorkspaceID: workspaceID,
	})
	if err == nil {
		if err := tx.Commit(ctx); err != nil {
			return repository.DirectConversation{}, fmt.Errorf("commit direct conversation lookup: %w", err)
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return repository.DirectConversation{}, fmt.Errorf("find direct conversation: %w", err)
	}

	created, err := q.CreateDirectConversation(ctx, workspaceID)
	if err != nil {
		return repository.DirectConversation{}, fmt.Errorf("create direct conversation: %w", err)
	}
	if err := q.AddDirectConversationMember(ctx, repository.AddDirectConversationMemberParams{
		ConversationID: created.ID,
		UserID:         actorID,
	}); err != nil {
		return repository.DirectConversation{}, fmt.Errorf("add conversation actor: %w", err)
	}
	if err := q.AddDirectConversationMember(ctx, repository.AddDirectConversationMemberParams{
		ConversationID: created.ID,
		UserID:         recipientID,
	}); err != nil {
		return repository.DirectConversation{}, fmt.Errorf("add conversation recipient: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return repository.DirectConversation{}, fmt.Errorf("commit direct conversation: %w", err)
	}
	return created, nil
}

func (s *Service) ListDirectConversations(
	ctx context.Context,
	userID pgtype.UUID,
) ([]repository.DirectConversation, error) {
	if !userID.Valid {
		return nil, invalid("user ID is required")
	}
	conversations, err := repository.New(s.pool).ListDirectConversationsForUser(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("list direct conversations: %w", err)
	}
	return conversations, nil
}

func (s *Service) GetDirectConversation(
	ctx context.Context,
	conversationID, userID pgtype.UUID,
) (repository.DirectConversation, error) {
	if !conversationID.Valid || !userID.Valid {
		return repository.DirectConversation{}, invalid("conversation and user IDs are required")
	}
	q := repository.New(s.pool)
	conversation, err := requireDirectConversationMember(ctx, q, conversationID, userID)
	if err != nil {
		return repository.DirectConversation{}, err
	}
	return conversation, nil
}

func (s *Service) ListDirectConversationMembers(
	ctx context.Context,
	conversationID, userID pgtype.UUID,
) ([]repository.ListDirectConversationMembersRow, error) {
	if !conversationID.Valid || !userID.Valid {
		return nil, invalid("conversation and user IDs are required")
	}
	q := repository.New(s.pool)
	if _, err := requireDirectConversationMember(ctx, q, conversationID, userID); err != nil {
		return nil, err
	}
	members, err := q.ListDirectConversationMembers(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list direct conversation members: %w", err)
	}
	return members, nil
}

func (s *Service) SendDirectMessage(
	ctx context.Context,
	conversationID, senderID pgtype.UUID,
	content string,
) (repository.DirectMessage, error) {
	content = strings.TrimSpace(content)
	if !conversationID.Valid || !senderID.Valid || content == "" {
		return repository.DirectMessage{}, invalid("conversation, sender, and non-empty message content are required")
	}

	return inTransaction(ctx, s.pool, func(q *repository.Queries) (repository.DirectMessage, error) {
		if _, err := requireDirectConversationMember(ctx, q, conversationID, senderID); err != nil {
			return repository.DirectMessage{}, err
		}
		created, err := q.CreateDirectMessage(ctx, repository.CreateDirectMessageParams{
			ConversationID: conversationID,
			SenderID:       senderID,
			Content:        content,
		})
		if err != nil {
			return repository.DirectMessage{}, fmt.Errorf("create direct message: %w", err)
		}
		if err := q.TouchDirectConversation(ctx, conversationID); err != nil {
			return repository.DirectMessage{}, fmt.Errorf("update direct conversation timestamp: %w", err)
		}
		return created, nil
	})
}

func (s *Service) ListDirectMessages(
	ctx context.Context,
	conversationID, userID pgtype.UUID,
	pageSize, pageOffset int32,
) ([]repository.ListDirectMessagesRow, error) {
	if !conversationID.Valid || !userID.Valid {
		return nil, invalid("conversation and user IDs are required")
	}
	if err := validatePage(pageSize, pageOffset); err != nil {
		return nil, err
	}
	q := repository.New(s.pool)
	if _, err := requireDirectConversationMember(ctx, q, conversationID, userID); err != nil {
		return nil, err
	}
	messages, err := q.ListDirectMessages(ctx, repository.ListDirectMessagesParams{
		ConversationID: conversationID,
		PageSize:       pageSize,
		PageOffset:     pageOffset,
	})
	if err != nil {
		return nil, fmt.Errorf("list direct messages: %w", err)
	}
	return messages, nil
}

func (s *Service) MarkDirectMessageRead(
	ctx context.Context,
	conversationID, userID, messageID pgtype.UUID,
) (repository.DirectConversationMember, error) {
	if !conversationID.Valid || !userID.Valid || !messageID.Valid {
		return repository.DirectConversationMember{}, invalid("conversation, user, and message IDs are required")
	}
	return inTransaction(ctx, s.pool, func(q *repository.Queries) (repository.DirectConversationMember, error) {
		if _, err := requireDirectConversationMember(ctx, q, conversationID, userID); err != nil {
			return repository.DirectConversationMember{}, err
		}
		_, err := q.GetDirectMessage(ctx, repository.GetDirectMessageParams{
			ID:             messageID,
			ConversationID: conversationID,
		})
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return repository.DirectConversationMember{}, ErrNotFound
			}
			return repository.DirectConversationMember{}, fmt.Errorf("get direct message: %w", err)
		}
		readAt := pgtype.Timestamptz{Time: time.Now().UTC(), Valid: true}
		member, err := q.MarkDirectConversationRead(ctx, repository.MarkDirectConversationReadParams{
			ConversationID: conversationID,
			UserID:         userID,
			ReadAt:         readAt,
		})
		if err != nil {
			return repository.DirectConversationMember{}, fmt.Errorf("mark direct conversation read: %w", err)
		}
		return member, nil
	})
}

func requireDirectConversationMember(
	ctx context.Context,
	q *repository.Queries,
	conversationID, userID pgtype.UUID,
) (repository.DirectConversation, error) {
	conversation, err := q.GetDirectConversation(ctx, conversationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return repository.DirectConversation{}, ErrNotFound
		}
		return repository.DirectConversation{}, fmt.Errorf("get direct conversation: %w", err)
	}
	isMember, err := q.IsDirectConversationMember(ctx, repository.IsDirectConversationMemberParams{
		ConversationID: conversationID,
		UserID:         userID,
	})
	if err != nil {
		return repository.DirectConversation{}, fmt.Errorf("check direct conversation membership: %w", err)
	}
	if !isMember {
		return repository.DirectConversation{}, activity.ErrNotMember
	}
	return conversation, nil
}

func directConversationLockKey(a, b, ws pgtype.UUID) int64 {
	sa, sb := a.String(), b.String()
	if sa > sb {
		sa, sb = sb, sa
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(sa + ":" + sb + ":" + ws.String()))
	return int64(h.Sum64())
}
