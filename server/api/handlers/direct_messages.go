package handlers

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/ben-anass/DouzTach/internal/auth"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/net/websocket"
)

type OpenDirectConversationRequest struct {
	RecipientUserID string `json:"recipient_user_id"`
	WorkspaceID     string `json:"workspace_id,omitempty"`
}

func (h *ChatHandler) OpenDirectConversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	var req OpenDirectConversationRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}
	if !validOptionalUUID(req.WorkspaceID) {
		http.Error(w, `{"error":"invalid workspace_id"}`, http.StatusBadRequest)
		return
	}

	var wsID pgtype.UUID
	if strings.TrimSpace(req.WorkspaceID) != "" {
		wsID = parseUUID(strings.TrimSpace(req.WorkspaceID))
	}

	conversation, err := h.chatService.OpenDirectConversation(
		r.Context(),
		parseUUID(userIDStr),
		parseUUID(strings.TrimSpace(req.RecipientUserID)),
		wsID,
	)
	if err != nil {
		writeChatError(w, err)
		return
	}

	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(conversation)
}

func (h *ChatHandler) ListDirectConversations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}

	conversations, err := h.chatService.ListDirectConversations(r.Context(), parseUUID(userIDStr))
	if err != nil {
		writeChatError(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(conversations)
}

func (h *ChatHandler) GetDirectConversation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conversationID := parseUUID(chi.URLParam(r, "conversationID"))

	conversation, err := h.chatService.GetDirectConversation(r.Context(), conversationID, parseUUID(userIDStr))
	if err != nil {
		writeChatError(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(conversation)
}

func (h *ChatHandler) ListDirectConversationMembers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conversationID := parseUUID(chi.URLParam(r, "conversationID"))

	members, err := h.chatService.ListDirectConversationMembers(r.Context(), conversationID, parseUUID(userIDStr))
	if err != nil {
		writeChatError(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(members)
}

func (h *ChatHandler) SendDirectMessage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conversationID := parseUUID(chi.URLParam(r, "conversationID"))

	var req SendMessageRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid request body"}`, http.StatusBadRequest)
		return
	}

	msg, err := h.chatService.SendDirectMessage(r.Context(), conversationID, parseUUID(userIDStr), req.Content)
	if err != nil {
		writeChatError(w, err)
		return
	}

	h.hub.Broadcast("dm:"+conversationID.String(), msg)

	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(msg)
}

func (h *ChatHandler) ListDirectMessages(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conversationID := parseUUID(chi.URLParam(r, "conversationID"))

	limit := int32(50)
	if l := r.URL.Query().Get("limit"); l != "" {
		val, err := strconv.Atoi(l)
		if err != nil || val < 1 || val > 100 {
			http.Error(w, `{"error":"limit must be between 1 and 100"}`, http.StatusBadRequest)
			return
		}
		limit = int32(val)
	}
	offset := int32(0)
	if o := r.URL.Query().Get("offset"); o != "" {
		val, err := strconv.Atoi(o)
		if err != nil || val < 0 {
			http.Error(w, `{"error":"offset must be >= 0"}`, http.StatusBadRequest)
			return
		}
		offset = int32(val)
	}

	messages, err := h.chatService.ListDirectMessages(r.Context(), conversationID, parseUUID(userIDStr), limit, offset)
	if err != nil {
		writeChatError(w, err)
		return
	}
	items := make([]map[string]interface{}, 0, len(messages))
	for _, message := range messages {
		senderName := message.Username
		if strings.TrimSpace(senderName) == "" {
			senderName = message.Nickname
		}
		items = append(items, map[string]interface{}{
			"id":              message.ID,
			"conversation_id": message.ConversationID,
			"sender_id":       message.SenderID,
			"sender_name":     senderName,
			"content":         message.Content,
			"created_at":      message.CreatedAt,
			"updated_at":      message.UpdatedAt,
			"deleted_at":      message.DeletedAt,
		})
	}
	_ = json.NewEncoder(w).Encode(items)
}

func (h *ChatHandler) MarkDirectMessageRead(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	userIDStr, ok := auth.UserIDFromContext(r.Context())
	if !ok {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conversationID := parseUUID(chi.URLParam(r, "conversationID"))
	messageID := parseUUID(chi.URLParam(r, "messageID"))

	member, err := h.chatService.MarkDirectMessageRead(r.Context(), conversationID, parseUUID(userIDStr), messageID)
	if err != nil {
		writeChatError(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(member)
}

func (h *ChatHandler) DirectMessageWebSocketHandler() http.Handler {
	return websocket.Handler(func(ws *websocket.Conn) {
		defer ws.Close()
		userIDStr, ok := auth.UserIDFromContext(ws.Request().Context())
		if !ok {
			return
		}
		conversationIDStr := strings.TrimSpace(ws.Request().URL.Query().Get("conversation_id"))
		if conversationIDStr == "" {
			return
		}
		conversationID := parseUUID(conversationIDStr)
		if _, err := h.chatService.GetDirectConversation(ws.Request().Context(), conversationID, parseUUID(userIDStr)); err != nil {
			return
		}

		roomID := "dm:" + conversationID.String()
		h.hub.Register(roomID, ws)
		defer h.hub.Unregister(roomID, ws)

		var msg map[string]interface{}
		for {
			if err := websocket.JSON.Receive(ws, &msg); err != nil {
				break
			}
		}
	})
}
