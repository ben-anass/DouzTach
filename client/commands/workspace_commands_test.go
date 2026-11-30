package commands

import (
	"context"
	"strings"
	"testing"

	"github.com/ben-anass/DouzTach/client/api"
	"github.com/spf13/cobra"
)

const commandTestWorkspaceID = "00000000-0000-0000-0000-000000000001"

type workspaceCommandService struct {
	workspace     *api.Workspace
	updated       api.UpdateWorkspaceRequest
	updatedID     string
	roleUserID    string
	role          string
	roleWorkspace string
	deleteCalls   int
	leaveCalls    int
}

func (s *workspaceCommandService) List(context.Context) ([]api.Workspace, error) {
	return nil, nil
}

func (s *workspaceCommandService) Create(context.Context, api.CreateWorkspaceRequest) (*api.Workspace, error) {
	return nil, nil
}

func (s *workspaceCommandService) Get(_ context.Context, workspaceID string) (*api.Workspace, error) {
	s.updatedID = workspaceID
	workspace := *s.workspace
	return &workspace, nil
}

func (s *workspaceCommandService) Update(_ context.Context, workspaceID string, req api.UpdateWorkspaceRequest) (*api.Workspace, error) {
	s.updatedID = workspaceID
	s.updated = req
	return &api.Workspace{ID: workspaceID, Name: req.Name}, nil
}

func (s *workspaceCommandService) Delete(context.Context, string) error {
	s.deleteCalls++
	return nil
}

func (s *workspaceCommandService) Leave(context.Context, string) error {
	s.leaveCalls++
	return nil
}

func (s *workspaceCommandService) Members(context.Context, string) ([]api.Member, error) {
	return nil, nil
}

func (s *workspaceCommandService) ChangeMemberRole(_ context.Context, workspaceID, userID, role string) (*api.Member, error) {
	s.roleWorkspace = workspaceID
	s.roleUserID = userID
	s.role = role
	return &api.Member{User: api.User{ID: userID}, Role: role}, nil
}

func (s *workspaceCommandService) CreateInvitation(context.Context, string, string, string) (*api.WorkspaceInvitation, error) {
	return nil, nil
}

func (s *workspaceCommandService) AcceptInvitation(context.Context, string) error {
	return nil
}

var _ api.WorkspaceService = (*workspaceCommandService)(nil)

func TestWorkspaceUpdateCommandPreservesUneditedSettings(t *testing.T) {
	app := connectedApp(t)
	app.Config.WorkspaceID = commandTestWorkspaceID
	service := &workspaceCommandService{
		workspace: &api.Workspace{
			ID:          commandTestWorkspaceID,
			Name:        "Old name",
			Nickname:    "workspace-nickname",
			Description: "Old description",
			Theme:       "dark",
			AccentColor: "#123456",
		},
	}
	app.Services.Workspaces = service

	out, err := runDirect(t, app, newWorkspaceUpdateCommand(app), "--name", "New name")
	if err != nil {
		t.Fatalf("update workspace: %v\n%s", err, out)
	}
	if service.updatedID != commandTestWorkspaceID {
		t.Fatalf("workspace ID = %q, want selected workspace %q", service.updatedID, commandTestWorkspaceID)
	}
	if service.updated.Name != "New name" || service.updated.Description != "Old description" {
		t.Fatalf("update request did not merge name/description: %+v", service.updated)
	}
	if service.updated.Nickname != "workspace-nickname" ||
		service.updated.Theme != "dark" ||
		service.updated.AccentColor != "#123456" {
		t.Fatalf("update request did not preserve existing settings: %+v", service.updated)
	}
	if !strings.Contains(out, "Updated workspace New name") {
		t.Fatalf("unexpected success output:\n%s", out)
	}
}

func TestWorkspaceUpdateRequiresAtLeastOneField(t *testing.T) {
	app := connectedApp(t)
	app.Config.WorkspaceID = commandTestWorkspaceID
	_, err := runDirect(t, app, newWorkspaceUpdateCommand(app))
	if err == nil || !strings.Contains(err.Error(), "--name or --description") {
		t.Fatalf("error = %v, want update-field guidance", err)
	}
}

func TestWorkspaceRoleCommandUsesSelectedWorkspaceAndValidatesRole(t *testing.T) {
	app := connectedApp(t)
	app.Config.WorkspaceID = commandTestWorkspaceID
	service := &workspaceCommandService{}
	app.Services.Workspaces = service
	userID := "00000000-0000-0000-0000-000000000002"

	out, err := runDirect(t, app, newWorkspaceSetRoleCommand(app), userID, "--role", "viewer")
	if err != nil {
		t.Fatalf("set member role: %v\n%s", err, out)
	}
	if service.roleWorkspace != commandTestWorkspaceID || service.roleUserID != userID || service.role != "viewer" {
		t.Fatalf("unexpected role request: workspace=%q user=%q role=%q", service.roleWorkspace, service.roleUserID, service.role)
	}

	_, err = runDirect(t, app, newWorkspaceSetRoleCommand(app), userID, "--role", "owner")
	if err == nil || !strings.Contains(err.Error(), "role") {
		t.Fatalf("invalid role error = %v, want validation error", err)
	}
}

func TestWorkspaceDestructiveCommandsRequireExplicitConfirmation(t *testing.T) {
	tests := []struct {
		name string
		new  func(*App) *cobra.Command
	}{
		{name: "delete", new: newWorkspaceDeleteCommand},
		{name: "leave", new: newWorkspaceLeaveCommand},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			app := connectedApp(t)
			app.Config.WorkspaceID = commandTestWorkspaceID
			service := &workspaceCommandService{}
			app.Services.Workspaces = service
			_, err := runDirect(t, app, test.new(app))
			if err == nil || !strings.Contains(err.Error(), "--yes") {
				t.Fatalf("error = %v, want explicit confirmation guidance", err)
			}
			if service.deleteCalls != 0 || service.leaveCalls != 0 {
				t.Fatal("destructive workspace operation ran without confirmation")
			}
		})
	}
}

func TestWorkspaceCommandHelpDocumentsOperations(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{args: []string{"update", "--help"}, want: "--description"},
		{args: []string{"delete", "--help"}, want: "--yes"},
		{args: []string{"leave", "--help"}, want: "transfer ownership"},
		{args: []string{"set-role", "--help"}, want: "user-id"},
	}
	for _, test := range tests {
		t.Run(strings.Join(test.args, "_"), func(t *testing.T) {
			app := connectedApp(t)
			out, err := runDirect(t, app, newWorkspaceCommand(app), test.args...)
			if err != nil {
				t.Fatalf("workspace help: %v\n%s", err, out)
			}
			if !strings.Contains(out, test.want) {
				t.Fatalf("help output missing %q:\n%s", test.want, out)
			}
		})
	}
}
