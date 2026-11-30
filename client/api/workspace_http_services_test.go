package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWorkspaceHTTPAdapterUsesExistingAPIContracts(t *testing.T) {
	const workspaceID = "00000000-0000-0000-0000-000000000001"
	const userID = "00000000-0000-0000-0000-000000000002"
	var gotUpdate map[string]string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer workspace-token" {
			t.Errorf("Authorization = %q, want bearer token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/workspaces/"+workspaceID:
			_, _ = w.Write([]byte(`{"workspace":{"id":"` + workspaceID + `","name":"Team","nickname":"team","description":"Description","kind":"team","theme":"dark","accent_color":"#123456"}}`))
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/workspaces/"+workspaceID:
			if err := json.NewDecoder(r.Body).Decode(&gotUpdate); err != nil {
				t.Errorf("decode workspace update: %v", err)
			}
			_, _ = w.Write([]byte(`{"workspace":{"id":"` + workspaceID + `","name":"Renamed","nickname":"team","description":"Updated","kind":"team","theme":"dark","accent_color":"#123456"}}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/workspaces/"+workspaceID:
			_, _ = w.Write([]byte(`{"message":"Workspace deleted successfully"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/api/v1/workspaces/"+workspaceID+"/leave":
			_, _ = w.Write([]byte(`{"message":"Left workspace successfully"}`))
		case r.Method == http.MethodPatch && r.URL.Path == "/api/v1/workspaces/"+workspaceID+"/members/"+userID+"/role":
			var body map[string]string
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode member role request: %v", err)
			}
			if body["role"] != "viewer" {
				t.Errorf("role = %q, want viewer", body["role"])
			}
			_, _ = w.Write([]byte(`{"member":{"user_id":"` + userID + `","role":"viewer"}}`))
		default:
			http.Error(w, "unexpected request", http.StatusNotFound)
		}
	}))
	defer server.Close()

	services, err := NewServices(server.URL, time.Second, func() string { return "workspace-token" })
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	workspace, err := services.Workspaces.Get(ctx, workspaceID)
	if err != nil {
		t.Fatalf("get workspace: %v", err)
	}
	if workspace.Theme != "dark" || workspace.AccentColor != "#123456" || workspace.Nickname != "team" {
		t.Fatalf("workspace settings were not decoded: %+v", workspace)
	}

	updated, err := services.Workspaces.Update(ctx, workspaceID, UpdateWorkspaceRequest{
		Name:        "Renamed",
		Nickname:    "team",
		Description: "Updated",
		Theme:       "dark",
		AccentColor: "#123456",
	})
	if err != nil {
		t.Fatalf("update workspace: %v", err)
	}
	if updated.Name != "Renamed" || gotUpdate["theme"] != "dark" || gotUpdate["accent_color"] != "#123456" {
		t.Fatalf("workspace update response/request mismatch: updated=%+v body=%v", updated, gotUpdate)
	}

	if err := services.Workspaces.Delete(ctx, workspaceID); err != nil {
		t.Fatalf("delete workspace: %v", err)
	}
	if err := services.Workspaces.Leave(ctx, workspaceID); err != nil {
		t.Fatalf("leave workspace: %v", err)
	}
	member, err := services.Workspaces.ChangeMemberRole(ctx, workspaceID, userID, "viewer")
	if err != nil {
		t.Fatalf("change member role: %v", err)
	}
	if member.User.ID != userID || member.Role != "viewer" {
		t.Fatalf("unexpected member response: %+v", member)
	}
}
