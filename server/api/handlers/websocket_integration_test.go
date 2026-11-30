package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ben-anass/DouzTach/internal/auth"
	"github.com/ben-anass/DouzTach/internal/database"
	"github.com/ben-anass/DouzTach/internal/repository"
	"github.com/ben-anass/DouzTach/server/chat"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/joho/godotenv"
	"golang.org/x/net/websocket"
)

func TestWebSocketHTTPIntegration(t *testing.T) {
	if os.Getenv("DOUZTACH_WEBSOCKET_E2E") != "1" {
		t.Skip("set DOUZTACH_WEBSOCKET_E2E=1 to run against the isolated PostgreSQL test database")
	}
	if !strings.HasPrefix(os.Getenv("POSTGRES_DB"), "douztach_e2e_") {
		t.Fatal("WebSocket integration tests require an isolated POSTGRES_DB named douztach_e2e_*")
	}
	if err := godotenv.Load(filepath.Join("..", "..", "..", ".env")); err != nil && os.Getenv("POSTGRES_USER") == "" {
		t.Fatalf("load test database environment: %v", err)
	}

	workspaceID := os.Getenv("DOUZTACH_E2E_WORKSPACE_ID")
	channelID := os.Getenv("DOUZTACH_E2E_CHANNEL_ID")
	token := os.Getenv("DOUZTACH_E2E_TOKEN")
	if workspaceID == "" || channelID == "" || token == "" {
		t.Fatal("workspace, channel, and token E2E variables are required")
	}
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		secret = "default_jwt_secret_key_change_in_production"
	}
	jwtService := auth.NewJWTService(secret)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("connect isolated database: %v", err)
	}
	defer pool.Close()

	handler := NewChatHandler(chat.NewService(pool))
	router := chi.NewRouter()
	router.Use(jwtService.Middleware)
	router.Handle("/api/v1/workspaces/{workspaceID}/chat/ws", handler.WebSocketHandler())
	router.Post("/api/v1/workspaces/{workspaceID}/chat/channels/{channelID}/messages", handler.SendMessage)
	router.Get("/api/v1/workspaces/{workspaceID}/chat/channels/{channelID}/messages", handler.ListMessages)
	server := httptest.NewServer(router)
	defer server.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") +
		"/api/v1/workspaces/" + url.PathEscape(workspaceID) +
		"/chat/ws?channel_id=" + url.QueryEscape(channelID)
	dial := func(bearer string) (*websocket.Conn, error) {
		parsed, err := url.Parse(wsURL)
		if err != nil {
			return nil, err
		}
		origin, _ := url.Parse(server.URL)
		config, err := websocket.NewConfig(parsed.String(), origin.String())
		if err != nil {
			return nil, err
		}
		if bearer != "" {
			config.Header.Set("Authorization", "Bearer "+bearer)
		}
		return websocket.DialConfig(config)
	}

	if conn, err := dial(""); err == nil {
		conn.Close()
		t.Fatal("missing bearer token unexpectedly opened a WebSocket")
	}
	if conn, err := dial("invalid-token"); err == nil {
		conn.Close()
		t.Fatal("invalid bearer token unexpectedly opened a WebSocket")
	}
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{
		UserID: "00000000-0000-0000-0000-000000000001",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
		},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	if conn, err := dial(expired); err == nil {
		conn.Close()
		t.Fatal("expired bearer token unexpectedly opened a WebSocket")
	}

	memberToken := token
	outsideToken, err := jwtService.GenerateToken("00000000-0000-0000-0000-000000000001")
	if err != nil {
		t.Fatalf("generate non-member token: %v", err)
	}
	outside, err := dial(outsideToken)
	if err != nil {
		t.Fatalf("non-member handshake should finish before application authorization closes it: %v", err)
	}
	_ = outside.SetDeadline(time.Now().Add(2 * time.Second))
	var ignored map[string]interface{}
	if err := websocket.JSON.Receive(outside, &ignored); err == nil {
		t.Fatal("non-member remained connected")
	}
	outside.Close()
	if hasSubscriber(handler.hub, channelID) {
		t.Fatal("non-member was registered with the chat hub")
	}

	// A member cannot use a valid workspace membership to subscribe to an
	// unrelated channel identifier.
	badURL := "ws" + strings.TrimPrefix(server.URL, "http") +
		"/api/v1/workspaces/" + url.PathEscape(workspaceID) +
		"/chat/ws?channel_id=00000000-0000-0000-0000-000000000099"
	badParsed, _ := url.Parse(badURL)
	origin, _ := url.Parse(server.URL)
	badConfig, _ := websocket.NewConfig(badParsed.String(), origin.String())
	badConfig.Header.Set("Authorization", "Bearer "+memberToken)
	badChannel, err := websocket.DialConfig(badConfig)
	if err != nil {
		t.Fatalf("channel authorization handshake: %v", err)
	}
	_ = badChannel.SetDeadline(time.Now().Add(2 * time.Second))
	if err := websocket.JSON.Receive(badChannel, &ignored); err == nil {
		t.Fatal("member remained connected to an unknown channel")
	}
	badChannel.Close()
	if hasSubscriber(handler.hub, "00000000-0000-0000-0000-000000000099") {
		t.Fatal("unknown channel subscriber was registered")
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		body := bytes.NewReader([]byte(`{"content":"unauthorized channel message"}`))
		req, err := http.NewRequest(method,
			server.URL+"/api/v1/workspaces/"+workspaceID+"/chat/channels/00000000-0000-0000-0000-000000000099/messages",
			body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+memberToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s unauthorized channel request: %v", method, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s unauthorized channel status = %d, want %d", method, resp.StatusCode, http.StatusNotFound)
		}
	}

	first, err := dial(memberToken)
	if err != nil {
		t.Fatalf("authorized member connection: %v", err)
	}
	defer first.Close()
	second, err := dial(memberToken)
	if err != nil {
		t.Fatalf("second authorized connection: %v", err)
	}
	defer second.Close()
	if !waitForSubscribers(handler.hub, channelID, 2) {
		t.Fatal("both authorized clients were not registered")
	}

	postMessage := func(content string) {
		t.Helper()
		body, _ := json.Marshal(map[string]string{"content": content})
		req, err := http.NewRequest(http.MethodPost,
			server.URL+"/api/v1/workspaces/"+workspaceID+"/chat/channels/"+channelID+"/messages",
			bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+memberToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("post chat message: %v", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("post chat status = %d, want %d", resp.StatusCode, http.StatusCreated)
		}
	}
	type message struct {
		Content string `json:"content"`
	}
	postMessage("authorized delivery")
	for i, conn := range []*websocket.Conn{first, second} {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var got message
		if err := websocket.JSON.Receive(conn, &got); err != nil {
			t.Fatalf("client %d receive: %v", i+1, err)
		}
		if got.Content != "authorized delivery" {
			t.Fatalf("client %d received %q", i+1, got.Content)
		}
	}

	first.Close()
	if !waitForSubscribers(handler.hub, channelID, 1) {
		t.Fatal("disconnect did not remove the first subscriber")
	}
	reconnected, err := dial(memberToken)
	if err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	defer reconnected.Close()
	if !waitForSubscribers(handler.hub, channelID, 2) {
		t.Fatal("reconnected client was not registered")
	}
	postMessage("reconnect delivery")
	_ = second.SetDeadline(time.Now().Add(3 * time.Second))
	_ = reconnected.SetDeadline(time.Now().Add(3 * time.Second))
	for i, conn := range []*websocket.Conn{second, reconnected} {
		var got message
		if err := websocket.JSON.Receive(conn, &got); err != nil {
			t.Fatalf("reconnected delivery client %d: %v", i+1, err)
		}
		if got.Content != "reconnect delivery" {
			t.Fatalf("client %d received %q", i+1, got.Content)
		}
	}
	second.Close()
	reconnected.Close()
	if !waitForSubscribers(handler.hub, channelID, 0) {
		t.Fatal("disconnect cleanup left subscribers registered")
	}
	shutdownClient, err := dial(memberToken)
	if err != nil {
		t.Fatalf("connect before chat shutdown: %v", err)
	}
	if !waitForSubscribers(handler.hub, channelID, 1) {
		t.Fatal("shutdown client was not registered")
	}
	handler.Close()
	if !waitForSubscribers(handler.hub, channelID, 0) {
		t.Fatal("chat shutdown left subscribers registered")
	}
	_ = shutdownClient.SetDeadline(time.Now().Add(2 * time.Second))
	if err := websocket.JSON.Receive(shutdownClient, &ignored); err == nil {
		t.Fatal("chat shutdown left the WebSocket open")
	}
	shutdownClient.Close()
	server.Close()
	if conn, err := dial(memberToken); err == nil {
		conn.Close()
		t.Fatal("connection unexpectedly succeeded after server shutdown")
	}
}

func TestDirectMessageWebSocketPostgresIntegration(t *testing.T) {
	if os.Getenv("DOUZTACH_DM_WEBSOCKET_E2E") != "1" {
		t.Skip("set DOUZTACH_DM_WEBSOCKET_E2E=1 to run against an isolated PostgreSQL test database")
	}
	if !strings.HasPrefix(os.Getenv("POSTGRES_DB"), "douztach_e2e_") {
		t.Fatal("direct-message WebSocket integration requires an isolated POSTGRES_DB named douztach_e2e_*")
	}
	if err := godotenv.Load(filepath.Join("..", "..", "..", ".env")); err != nil && os.Getenv("POSTGRES_USER") == "" {
		t.Fatalf("load test database environment: %v", err)
	}

	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		t.Fatal("JWT_SECRET is required for direct-message WebSocket integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := database.NewPool(ctx)
	if err != nil {
		t.Fatalf("connect isolated database: %v", err)
	}
	defer pool.Close()

	q := repository.New(pool)
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	createUser := func(role string) pgtype.UUID {
		t.Helper()
		user, err := q.CreateUser(ctx, repository.CreateUserParams{
			Username:         role + suffix,
			Nickname:         role + " Direct Message WebSocket",
			Email:            role + "-" + suffix + "@example.test",
			PasswordHash:     "integration-test-only",
			FavoriteLanguage: pgtype.Text{String: "Go", Valid: true},
		})
		if err != nil {
			t.Fatalf("create %s user: %v", role, err)
		}
		t.Cleanup(func() {
			_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id = $1", user.ID)
		})
		return user.ID
	}
	actorID := createUser("dmwsactor")
	recipientID := createUser("dmwsrecipient")
	outsideID := createUser("dmwsoutside")

	chatService := chat.NewService(pool)
	conversation, err := chatService.OpenDirectConversation(ctx, actorID, recipientID, pgtype.UUID{})
	if err != nil {
		t.Fatalf("open direct conversation: %v", err)
	}

	jwtService := auth.NewJWTService(secret)
	actorToken, err := jwtService.GenerateToken(actorID.String())
	if err != nil {
		t.Fatalf("generate actor token: %v", err)
	}
	recipientToken, err := jwtService.GenerateToken(recipientID.String())
	if err != nil {
		t.Fatalf("generate recipient token: %v", err)
	}
	outsideToken, err := jwtService.GenerateToken(outsideID.String())
	if err != nil {
		t.Fatalf("generate outsider token: %v", err)
	}

	handler := NewChatHandler(chatService)
	router := chi.NewRouter()
	router.Use(jwtService.Middleware)
	router.Handle("/api/v1/dm/ws", handler.DirectMessageWebSocketHandler())
	router.Get("/api/v1/dm/conversations/{conversationID}", handler.GetDirectConversation)
	router.Get("/api/v1/dm/conversations/{conversationID}/messages", handler.ListDirectMessages)
	router.Post("/api/v1/dm/conversations/{conversationID}/messages", handler.SendDirectMessage)
	server := httptest.NewServer(router)
	defer server.Close()
	defer handler.Close()

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") +
		"/api/v1/dm/ws?conversation_id=" + url.QueryEscape(conversation.ID.String())
	dial := func(token string, includeToken bool) (*websocket.Conn, error) {
		parsed, err := url.Parse(wsURL)
		if err != nil {
			return nil, err
		}
		origin, err := url.Parse(server.URL)
		if err != nil {
			return nil, err
		}
		config, err := websocket.NewConfig(parsed.String(), origin.String())
		if err != nil {
			return nil, err
		}
		if includeToken {
			config.Header.Set("Authorization", "Bearer "+token)
		}
		return websocket.DialConfig(config)
	}
	assertRejectedHandshake := func(token string, includeToken bool) {
		t.Helper()
		conn, err := dial(token, includeToken)
		if err == nil {
			conn.Close()
			t.Fatal("unauthenticated WebSocket handshake unexpectedly succeeded")
		}
	}
	assertRejectedHandshake("", false)
	assertRejectedHandshake("invalid-token", true)
	expired, err := jwt.NewWithClaims(jwt.SigningMethodHS256, auth.Claims{
		UserID: actorID.String(),
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(-time.Minute)),
		},
	}).SignedString([]byte(secret))
	if err != nil {
		t.Fatalf("sign expired token: %v", err)
	}
	assertRejectedHandshake(expired, true)

	assertClosedAfterUpgrade := func(token, roomID string) {
		t.Helper()
		conn, err := dial(token, true)
		if err != nil {
			t.Fatalf("WebSocket handshake before application authorization: %v", err)
		}
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		var ignored map[string]interface{}
		if err := websocket.JSON.Receive(conn, &ignored); err == nil {
			t.Fatal("unauthorized WebSocket remained connected")
		}
		conn.Close()
		if hasSubscriber(handler.hub, roomID) {
			t.Fatalf("unauthorized client was registered in room %s", roomID)
		}
	}
	roomID := "dm:" + conversation.ID.String()
	assertClosedAfterUpgrade(outsideToken, roomID)

	unknownConversationURL := wsURL[:strings.LastIndex(wsURL, "=")+1] +
		url.QueryEscape("00000000-0000-0000-0000-000000000099")
	wsURL = unknownConversationURL
	assertClosedAfterUpgrade(actorToken, "dm:00000000-0000-0000-0000-000000000099")
	wsURL = "ws" + strings.TrimPrefix(server.URL, "http") +
		"/api/v1/dm/ws?conversation_id=" + url.QueryEscape(conversation.ID.String())

	for _, path := range []string{
		"/api/v1/dm/conversations/" + conversation.ID.String(),
		"/api/v1/dm/conversations/" + conversation.ID.String() + "/messages",
	} {
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+outsideToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("unauthorized GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("unauthorized GET %s status = %d, want %d", path, resp.StatusCode, http.StatusForbidden)
		}
	}

	actorConn, err := dial(actorToken, true)
	if err != nil {
		t.Fatalf("connect authorized actor: %v", err)
	}
	defer actorConn.Close()
	recipientConn, err := dial(recipientToken, true)
	if err != nil {
		t.Fatalf("connect authorized recipient: %v", err)
	}
	defer recipientConn.Close()
	if !waitForSubscribers(handler.hub, roomID, 2) {
		t.Fatal("both conversation participants were not registered")
	}

	postMessage := func(content string) {
		t.Helper()
		body, err := json.Marshal(map[string]string{"content": content})
		if err != nil {
			t.Fatalf("marshal direct message: %v", err)
		}
		req, err := http.NewRequest(http.MethodPost,
			server.URL+"/api/v1/dm/conversations/"+conversation.ID.String()+"/messages",
			bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+actorToken)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("send direct message: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("send direct message status = %d, want %d", resp.StatusCode, http.StatusCreated)
		}
	}
	type directMessage struct {
		Content string `json:"content"`
	}
	postMessage("authorized direct delivery")
	for i, conn := range []*websocket.Conn{actorConn, recipientConn} {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var got directMessage
		if err := websocket.JSON.Receive(conn, &got); err != nil {
			t.Fatalf("participant %d receive: %v", i+1, err)
		}
		if got.Content != "authorized direct delivery" {
			t.Fatalf("participant %d received %q", i+1, got.Content)
		}
	}

	const broadcasts = 12
	var wg sync.WaitGroup
	for i := 0; i < broadcasts; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			handler.hub.Broadcast(roomID, map[string]string{"content": fmt.Sprintf("concurrent-%d", i)})
		}(i)
	}
	wg.Wait()
	for i, conn := range []*websocket.Conn{actorConn, recipientConn} {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		received := make(map[string]bool, broadcasts)
		for n := 0; n < broadcasts; n++ {
			var got directMessage
			if err := websocket.JSON.Receive(conn, &got); err != nil {
				t.Fatalf("participant %d concurrent receive %d: %v", i+1, n+1, err)
			}
			received[got.Content] = true
		}
		if len(received) != broadcasts {
			t.Fatalf("participant %d received %d distinct concurrent broadcasts, want %d", i+1, len(received), broadcasts)
		}
	}

	actorConn.Close()
	if !waitForSubscribers(handler.hub, roomID, 1) {
		t.Fatal("actor disconnect did not clean up its subscription")
	}
	reconnected, err := dial(actorToken, true)
	if err != nil {
		t.Fatalf("reconnect actor: %v", err)
	}
	defer reconnected.Close()
	if !waitForSubscribers(handler.hub, roomID, 2) {
		t.Fatal("reconnected actor was not registered")
	}
	postMessage("reconnect direct delivery")
	for i, conn := range []*websocket.Conn{recipientConn, reconnected} {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		var got directMessage
		if err := websocket.JSON.Receive(conn, &got); err != nil {
			t.Fatalf("reconnected participant %d receive: %v", i+1, err)
		}
		if got.Content != "reconnect direct delivery" {
			t.Fatalf("reconnected participant %d received %q", i+1, got.Content)
		}
	}

	recipientConn.Close()
	reconnected.Close()
	if !waitForSubscribers(handler.hub, roomID, 0) {
		t.Fatal("disconnect cleanup left direct-message subscribers registered")
	}
	shutdownConn, err := dial(actorToken, true)
	if err != nil {
		t.Fatalf("connect before direct-message handler shutdown: %v", err)
	}
	if !waitForSubscribers(handler.hub, roomID, 1) {
		t.Fatal("shutdown client was not registered")
	}
	handler.Close()
	if !waitForSubscribers(handler.hub, roomID, 0) {
		t.Fatal("direct-message handler shutdown left subscribers registered")
	}
	_ = shutdownConn.SetDeadline(time.Now().Add(2 * time.Second))
	var ignored map[string]interface{}
	if err := websocket.JSON.Receive(shutdownConn, &ignored); err == nil {
		t.Fatal("direct-message handler shutdown left its WebSocket connected")
	}
	shutdownConn.Close()
}

func hasSubscriber(hub *ChatHub, channelID string) bool {
	hub.mu.RLock()
	defer hub.mu.RUnlock()
	return len(hub.subscribers[channelID]) > 0
}

func waitForSubscribers(hub *ChatHub, channelID string, count int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		hub.mu.RLock()
		got := len(hub.subscribers[channelID])
		hub.mu.RUnlock()
		if got == count {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return false
}
