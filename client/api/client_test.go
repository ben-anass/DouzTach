package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNewClientValidation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		baseURL string
		wantErr bool
	}{
		{name: "empty", baseURL: "", wantErr: true},
		{name: "bad scheme", baseURL: "ftp://example.com", wantErr: true},
		{name: "credentials", baseURL: "https://user:pass@example.com", wantErr: true},
		{name: "query", baseURL: "https://example.com?x=1", wantErr: true},
		{name: "valid http", baseURL: "http://localhost:8080", wantErr: false},
		{name: "valid with prefix", baseURL: "https://example.com/api/v1", wantErr: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			client, err := NewClient(tt.baseURL)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("expected error, got client %v", client)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if client.BaseURL() == "" {
				t.Fatal("expected non-empty base URL")
			}
		})
	}
}

func TestTaskFilterUsesUserStoryRelationship(t *testing.T) {
	filter := TaskFilter{UserStoryID: "story-1"}
	task := Task{ID: "task-1", UserStoryID: "story-1"}
	if !filter.Matches(task) {
		t.Fatal("task linked to the requested story should match")
	}
	task.UserStoryID = "story-2"
	if filter.Matches(task) {
		t.Fatal("task linked to another story should not match")
	}
}

func TestClientGetWithAuthAndQuery(t *testing.T) {
	t.Parallel()
	var gotPath, gotQuery, gotAuth, gotAgent string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotAgent = r.Header.Get("User-Agent")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"t1","title":"Write tests"}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL+"/api/v1",
		WithTokenProvider(func() string { return "secret-token" }),
		WithUserAgent("douztech-test"),
	)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	query := url.Values{"status": {"TODO"}}
	if err := client.Get(context.Background(), "/tasks", query, &out); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if gotPath != "/api/v1/tasks" {
		t.Fatalf("path = %q, want /api/v1/tasks", gotPath)
	}
	if gotQuery != "status=TODO" {
		t.Fatalf("query = %q", gotQuery)
	}
	if gotAuth != "Bearer secret-token" {
		t.Fatalf("auth = %q", gotAuth)
	}
	if gotAgent != "douztech-test" {
		t.Fatalf("user agent = %q", gotAgent)
	}
	if out.ID != "t1" || out.Title != "Write tests" {
		t.Fatalf("unexpected response: %+v", out)
	}
}

func TestWorkspaceListDecodesRoleAndMemberCount(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/workspaces" {
			t.Errorf("path = %q, want /api/v1/workspaces", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"workspaces":[{"id":"workspace-1","name":"Team","description":"Example","role":"owner","member_count":3}]}`))
	}))
	defer server.Close()

	services, err := NewServices(server.URL, time.Second, func() string { return "test-token" })
	if err != nil {
		t.Fatal(err)
	}
	workspaces, err := services.Workspaces.List(context.Background())
	if err != nil {
		t.Fatalf("list workspaces: %v", err)
	}
	if len(workspaces) != 1 {
		t.Fatalf("workspace count = %d, want 1", len(workspaces))
	}
	if workspaces[0].Role != "owner" || workspaces[0].MemberCount != 3 {
		t.Fatalf("workspace role/count = %q/%d, want owner/3", workspaces[0].Role, workspaces[0].MemberCount)
	}
}

func TestDirectMessageHTTPAdapter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer dm-token" {
			t.Errorf("Authorization = %q, want bearer token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dm/conversations":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode open conversation request: %v", err)
			}
			if body["recipient_user_id"] != "user-2" {
				t.Errorf("recipient_user_id = %q, want user-2", body["recipient_user_id"])
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"id":"conversation-1","workspace_id":"workspace-1","created_at":"2026-11-26T20:00:00Z","updated_at":"2026-11-26T20:00:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/dm/conversations":
			_, _ = w.Write([]byte(`[{"id":"conversation-1","workspace_id":"workspace-1","created_at":"2026-11-26T20:00:00Z","updated_at":"2026-11-26T20:00:00Z"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dm/conversations/conversation-1/messages":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode direct message request: %v", err)
			}
			if body["content"] != "hello" {
				t.Errorf("content = %q, want hello", body["content"])
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"message-1","conversation_id":"conversation-1","sender_id":"user-1","sender_name":"alice","content":"hello","created_at":"2026-11-26T20:01:00Z"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/dm/conversations/conversation-1/messages":
			_, _ = w.Write([]byte(`[{"id":"message-1","conversation_id":"conversation-1","sender_id":"user-1","sender_name":"alice","content":"hello","created_at":"2026-11-26T20:01:00Z"}]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/dm/conversations/conversation-1/messages/message-1/read":
			_, _ = w.Write([]byte(`{"conversation_id":"conversation-1","user_id":"user-2","last_read_at":"2026-11-26T20:02:00Z","created_at":"2026-11-26T20:00:00Z"}`))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	services, err := NewServices(server.URL, time.Second, func() string { return "dm-token" })
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := services.DirectMessages.Open(context.Background(), "user-2", "workspace-1")
	if err != nil {
		t.Fatalf("open direct conversation: %v", err)
	}
	if conversation.ID != "conversation-1" {
		t.Fatalf("conversation ID = %q, want conversation-1", conversation.ID)
	}
	conversations, err := services.DirectMessages.Conversations(context.Background())
	if err != nil || len(conversations) != 1 {
		t.Fatalf("list conversations = %d, err = %v", len(conversations), err)
	}
	message, err := services.DirectMessages.Send(context.Background(), "conversation-1", "hello")
	if err != nil {
		t.Fatalf("send direct message: %v", err)
	}
	if message.Body != "hello" {
		t.Fatalf("message body = %q, want hello", message.Body)
	}
	messages, err := services.DirectMessages.Messages(context.Background(), "conversation-1", 50, 0)
	if err != nil || len(messages) != 1 {
		t.Fatalf("list messages = %d, err = %v", len(messages), err)
	}
	member, err := services.DirectMessages.MarkRead(context.Background(), "conversation-1", "message-1")
	if err != nil {
		t.Fatalf("mark direct message read: %v", err)
	}
	if member.UserID != "user-2" {
		t.Fatalf("read member user = %q, want user-2", member.UserID)
	}
}

func TestHTTPServicesUseWorkspaceScopedRoutesAndBearerAuth(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer integration-token" {
			t.Errorf("Authorization = %q, want bearer token", got)
		}

		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workspaces/ws-1/stories":
			var body struct {
				Title              string `json:"title"`
				AcceptanceCriteria string `json:"acceptance_criteria"`
				EpicID             string `json:"epic_id"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode user-story request: %v", err)
			}
			if body.Title != "Improve onboarding" || body.AcceptanceCriteria != "User can sign in" || body.EpicID != "epic-1" {
				t.Errorf("unexpected user-story request: %+v", body)
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"story-1","title":"Improve onboarding","status":"to_do","priority":"medium"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workspaces/ws-1/sprints/sprint-1/stories":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode sprint-story request: %v", err)
			}
			if body["story_id"] != "story-1" {
				t.Errorf("story_id = %q, want story-1", body["story_id"])
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workspaces/ws-1/sprints/sprint-1/reopen":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"sprint-1","name":"Sprint 1","status":"planned"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workspaces/ws-1/tasks":
			var body map[string]interface{}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode task request: %v", err)
			}
			if body["user_story_id"] != "story-1" {
				t.Errorf("task user_story_id = %v, want story-1", body["user_story_id"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"task-1"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspaces/ws-1/tasks/task-1":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"task-1","workspace_id":"ws-1","user_story_id":"story-1","title":"Implement flow","item_type":"task","status":"to_do","priority":"medium"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/notifications/read-all":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	services, err := NewServices(server.URL, time.Second, func() string { return "integration-token" })
	if err != nil {
		t.Fatal(err)
	}
	story, err := services.UserStories.Create(context.Background(), "ws-1", CreateUserStoryRequest{
		Title:              "Improve onboarding",
		AcceptanceCriteria: "User can sign in",
		EpicID:             "epic-1",
	})
	if err != nil {
		t.Fatalf("create user story through HTTP adapter: %v", err)
	}
	if story.ID != "story-1" {
		t.Fatalf("story ID = %q, want story-1", story.ID)
	}
	if err := services.Sprints.AddStory(context.Background(), "ws-1", "sprint-1", "story-1"); err != nil {
		t.Fatalf("add story through HTTP adapter: %v", err)
	}
	sprint, err := services.Sprints.Reopen(context.Background(), "ws-1", "sprint-1")
	if err != nil {
		t.Fatalf("reopen sprint through HTTP adapter: %v", err)
	}
	if sprint.Status != SprintStatusPlanned {
		t.Fatalf("reopened sprint status = %q, want %q", sprint.Status, SprintStatusPlanned)
	}
	task, err := services.Tasks.Create(context.Background(), CreateTaskRequest{
		WorkspaceID: "ws-1",
		Title:       "Implement flow",
		Type:        TaskTypeTask,
		Priority:    PriorityMedium,
		UserStoryID: "story-1",
	})
	if err != nil {
		t.Fatalf("create task through HTTP adapter: %v", err)
	}
	if task.UserStoryID != "story-1" {
		t.Fatalf("task user story ID = %q, want story-1", task.UserStoryID)
	}
	if err := services.Notifications.MarkAllRead(context.Background()); err != nil {
		t.Fatalf("mark all notifications read through HTTP adapter: %v", err)
	}
}

func TestClientPostJSON(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s", r.Method)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json" {
			t.Errorf("content type = %q", ct)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["title"] != "New task" {
			t.Errorf("body = %+v", body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"task-1"}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		ID string `json:"id"`
	}
	err = client.Post(context.Background(), "/tasks", map[string]string{"title": "New task"}, &out)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	if out.ID != "task-1" {
		t.Fatalf("id = %q", out.ID)
	}
}

func TestClientStructuredError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Request-ID", "req-42")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"code":"INVALID_CREDENTIALS","message":"Email or password is incorrect"}}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = client.Get(context.Background(), "/auth/me", nil, &struct{}{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsUnauthorized(err) {
		t.Fatalf("expected unauthorized, got %v", err)
	}
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected APIError, got %T", err)
	}
	if apiErr.Code != "INVALID_CREDENTIALS" {
		t.Errorf("code = %q", apiErr.Code)
	}
	if apiErr.Message != "Email or password is incorrect" {
		t.Errorf("message = %q", apiErr.Message)
	}
	if apiErr.RequestID != "req-42" {
		t.Errorf("request id = %q", apiErr.RequestID)
	}
	if strings.Contains(err.Error(), "secret") {
		t.Errorf("error leaked unexpected content: %v", err)
	}
}

func TestClientPlainTextError(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("database is unavailable"))
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	err = client.Get(context.Background(), "/tasks", nil, &struct{}{})
	if err == nil {
		t.Fatal("expected error")
	}
	if !IsServerError(err) {
		t.Fatalf("expected server error, got %v", err)
	}
	if !strings.Contains(err.Error(), "database is unavailable") {
		t.Fatalf("missing server message: %v", err)
	}
}

func TestClientEmptyAndNoContentResponses(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/empty":
			w.WriteHeader(http.StatusOK)
		case "/no-content":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Get(context.Background(), "/empty", nil, &struct{}{}); !errors.Is(err, ErrEmptyResponse) {
		t.Fatalf("expected ErrEmptyResponse, got %v", err)
	}
	if err := client.Get(context.Background(), "/no-content", nil, &struct{}{}); err != nil {
		t.Fatalf("no content should succeed: %v", err)
	}
}

func TestClientResponseLimit(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", 100)))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, WithMaxResponseBytes(10))
	if err != nil {
		t.Fatal(err)
	}
	err = client.Get(context.Background(), "/large", nil, &struct{}{})
	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatalf("expected ErrResponseTooLarge, got %v", err)
	}
}

func TestClientTimeout(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(200 * time.Millisecond)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, WithTimeout(20*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = client.Get(ctx, "/slow", nil, &struct{}{})
	if err == nil {
		t.Fatal("expected timeout error")
	}
}

func TestClientRejectsUnsafePaths(t *testing.T) {
	t.Parallel()
	client, err := NewClient("https://example.com/api")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", "https://evil.example/x", "//evil.example/x", "/../admin", "/tasks?x=1", "/tasks#frag"} {
		if err := client.Get(context.Background(), path, nil, nil); err == nil {
			t.Errorf("path %q should be rejected", path)
		}
	}
}

func TestClientPing(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Ping(context.Background())
	if err != nil {
		t.Fatalf("Ping: %v", err)
	}
	if result.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d", result.StatusCode)
	}
}

func TestClientRejectsTrailingJSON(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"a":1}{"b":2}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := client.Get(context.Background(), "/trailing", nil, &out); err == nil {
		t.Fatal("expected trailing JSON error")
	}
}

func TestServiceStatusSummary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status ServiceStatus
		want   string
	}{
		{ServiceStatus{}, "Not configured"},
		{ServiceStatus{Configured: true}, "API unreachable"},
		{ServiceStatus{Configured: true, Reachable: true}, "API reachable, contract pending"},
		{ServiceStatus{Configured: true, Reachable: true, ContractReady: true}, "Connected"},
		{ServiceStatus{Configured: true, ContractReady: true}, "Contract ready, API unreachable"},
	}
	for _, tt := range tests {
		if got := tt.status.Summary(); got != tt.want {
			t.Errorf("Summary() = %q, want %q", got, tt.want)
		}
	}
}

func TestPendingServicesReturnContractError(t *testing.T) {
	t.Parallel()
	services := newPendingServices(nil)
	if services.Ready() {
		t.Fatal("pending services must not be ready")
	}
	_, err := services.Auth.Login(context.Background(), LoginRequest{})
	if !IsContractPending(err) {
		t.Fatalf("expected contract pending, got %v", err)
	}
	_, err = services.Tasks.List(context.Background(), TaskFilter{})
	if !IsContractPending(err) {
		t.Fatalf("expected contract pending, got %v", err)
	}
	if err := services.RequireReady(); !IsContractPending(err) {
		t.Fatalf("RequireReady: %v", err)
	}
}

func TestNewServicesWithoutURL(t *testing.T) {
	t.Parallel()
	services, err := NewServices("", time.Second, nil)
	if err != nil {
		t.Fatalf("NewServices: %v", err)
	}
	if services.Status.Configured {
		t.Fatal("expected not configured")
	}
	if services.Ready() {
		t.Fatal("expected contract pending")
	}
}

func TestNewServicesWithURL(t *testing.T) {
	t.Parallel()
	services, err := NewServices("http://localhost:8080", time.Second, func() string { return "token" })
	if err != nil {
		t.Fatalf("NewServices: %v", err)
	}
	if !services.Status.Configured {
		t.Fatal("expected configured")
	}
	if !services.Ready() {
		t.Fatal("real HTTP service adapters must be registered")
	}
	if services.Client == nil {
		t.Fatal("expected client")
	}
}

func TestHTTPUserStoryAndSprintAdapterRoutes(t *testing.T) {
	t.Parallel()
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspaces/ws-1/stories":
			_, _ = w.Write([]byte(`[{ "id":"story-1","workspace_id":"ws-1","title":"Story","status":"to_do","priority":"medium","backlog_position":0 }]`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/workspaces/ws-1/sprints/sprint-1/stories":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/workspaces/ws-1/sprints/sprint-1":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	services, err := NewServices(server.URL, time.Second, func() string { return "token" })
	if err != nil {
		t.Fatal(err)
	}
	stories, err := services.UserStories.List(context.Background(), "ws-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(stories) != 1 || stories[0].ID != "story-1" {
		t.Fatalf("unexpected stories: %+v", stories)
	}
	if err := services.Sprints.AddStory(context.Background(), "ws-1", "sprint-1", "story-1"); err != nil {
		t.Fatal(err)
	}
	if err := services.Sprints.Delete(context.Background(), "ws-1", "sprint-1"); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 {
		t.Fatalf("requests = %v", requests)
	}
}

func ExampleAPIError() {
	err := &APIError{StatusCode: 404, Method: "GET", Path: "/tasks/1", Message: "task not found"}
	fmt.Println(err)
	// Output: GET /tasks/1: 404 Not Found: task not found
}
