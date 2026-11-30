package commands

import (
	"errors"
	"fmt"
	"strings"

	"github.com/ben-anass/DouzTach/client/api"
	"github.com/ben-anass/DouzTach/client/terminal/prompts"
	"github.com/ben-anass/DouzTach/client/validation"
	"github.com/spf13/cobra"
)

func newWorkspaceCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "workspace",
		Short: "Manage, list, and switch workspaces",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if app.Config.WorkspaceID == "" {
				app.muted("No workspace selected. Use 'douztech workspace list' and 'douztech workspace switch <id>'.")
			} else {
				app.muted("Current workspace: %s", app.Config.WorkspaceID)
			}
			return nil
		},
	}
	cmd.AddCommand(
		newWorkspaceListCommand(app),
		newWorkspaceCreateCommand(app),
		newWorkspaceSwitchCommand(app),
		newWorkspaceMembersCommand(app),
		newWorkspaceUpdateCommand(app),
		newWorkspaceDeleteCommand(app),
		newWorkspaceLeaveCommand(app),
		newWorkspaceSetRoleCommand(app),
		newWorkspaceInviteCommand(app),
		newWorkspaceAcceptInvitationCommand(app),
	)
	return cmd
}

func newWorkspaceUpdateCommand(app *App) *cobra.Command {
	var name, description string
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Update the selected workspace",
		Long:  "Update the selected workspace. Only owners and administrators may update workspace information.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace update"); err != nil {
				return err
			}
			nameChanged := cmd.Flags().Changed("name")
			descriptionChanged := cmd.Flags().Changed("description")
			if !nameChanged && !descriptionChanged {
				return errors.New("provide at least one of --name or --description")
			}
			if nameChanged {
				if err := validation.WorkspaceName("workspace name", name); err != nil {
					return err
				}
			}
			if descriptionChanged {
				if err := validation.Description("description", description); err != nil {
					return err
				}
			}
			workspaceID, err := app.workspaceID()
			if err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			workspace, err := app.Services.Workspaces.Get(ctx, workspaceID)
			if err != nil {
				return err
			}
			if workspace == nil {
				return errors.New("the backend returned no workspace")
			}
			if nameChanged {
				workspace.Name = strings.TrimSpace(name)
			}
			if descriptionChanged {
				workspace.Description = strings.TrimSpace(description)
			}
			updated, err := app.Services.Workspaces.Update(ctx, workspaceID, api.UpdateWorkspaceRequest{
				Name:        workspace.Name,
				Nickname:    workspace.Nickname,
				Description: workspace.Description,
				Theme:       workspace.Theme,
				AccentColor: workspace.AccentColor,
			})
			if err != nil {
				return err
			}
			if updated == nil {
				return errors.New("the backend returned no updated workspace")
			}
			app.success("Updated workspace %s.", updated.Name)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "new workspace name")
	cmd.Flags().StringVar(&description, "description", "", "new workspace description")
	return cmd
}

func newWorkspaceDeleteCommand(app *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "delete",
		Short: "Soft-delete the selected workspace",
		Long:  "Soft-delete the selected workspace. Only its owner may delete it; pending invitations are cancelled.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace deletion"); err != nil {
				return err
			}
			workspaceID, err := app.workspaceID()
			if err != nil {
				return err
			}
			confirmed, err := confirmWorkspaceAction(cmd, app, yes, "Delete workspace", fmt.Sprintf("Delete workspace %s?", workspaceID))
			if err != nil {
				return err
			}
			if !confirmed {
				app.muted("Deletion cancelled.")
				return nil
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			if err := app.Services.Workspaces.Delete(ctx, workspaceID); err != nil {
				return err
			}
			if err := clearSelectedWorkspace(app); err != nil {
				return fmt.Errorf("workspace was deleted, but clearing the selected workspace failed: %w", err)
			}
			app.success("Deleted workspace %s.", workspaceID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm workspace deletion")
	return cmd
}

func newWorkspaceLeaveCommand(app *App) *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "leave",
		Short: "Leave the selected workspace",
		Long:  "Remove your membership from the selected workspace. Owners must transfer ownership before leaving.",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Leaving a workspace"); err != nil {
				return err
			}
			workspaceID, err := app.workspaceID()
			if err != nil {
				return err
			}
			confirmed, err := confirmWorkspaceAction(cmd, app, yes, "Leave workspace", fmt.Sprintf("Leave workspace %s?", workspaceID))
			if err != nil {
				return err
			}
			if !confirmed {
				app.muted("Leaving workspace cancelled.")
				return nil
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			if err := app.Services.Workspaces.Leave(ctx, workspaceID); err != nil {
				return err
			}
			if err := clearSelectedWorkspace(app); err != nil {
				return fmt.Errorf("you left the workspace, but clearing the selected workspace failed: %w", err)
			}
			app.success("Left workspace %s.", workspaceID)
			return nil
		},
	}
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm leaving the workspace")
	return cmd
}

func newWorkspaceSetRoleCommand(app *App) *cobra.Command {
	var role string
	cmd := &cobra.Command{
		Use:   "set-role <user-id>",
		Short: "Change a workspace member's role",
		Long:  "Set a member to admin, member, or viewer. Owners and administrators may change roles subject to backend permission rules.",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace member role change"); err != nil {
				return err
			}
			userID := strings.TrimSpace(args[0])
			if err := validation.ID("user ID", userID); err != nil {
				return err
			}
			validatedRole, err := validation.Enum("role", role, []string{"admin", "member", "viewer"})
			if err != nil {
				return err
			}
			role = validatedRole
			workspaceID, err := app.workspaceID()
			if err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			member, err := app.Services.Workspaces.ChangeMemberRole(ctx, workspaceID, userID, role)
			if err != nil {
				return err
			}
			if member == nil {
				return errors.New("the backend returned no updated workspace member")
			}
			app.success("Changed member %s to %s.", userID, member.Role)
			return nil
		},
	}
	cmd.Flags().StringVar(&role, "role", "", "new role: admin, member, or viewer")
	return cmd
}

func confirmWorkspaceAction(cmd *cobra.Command, app *App, yes bool, title, message string) (bool, error) {
	if yes {
		return true, nil
	}
	if !app.Interactive {
		return false, fmt.Errorf("refusing to continue without confirmation; re-run with --yes")
	}
	confirm := prompts.NewConfirm(app.Styles, title, message)
	confirm.Destructive = true
	return prompts.RunConfirm(cmd.Context(), confirm)
}

func clearSelectedWorkspace(app *App) error {
	app.Config.WorkspaceID = ""
	return app.saveConfig()
}

func newWorkspaceInviteCommand(app *App) *cobra.Command {
	var email, role string
	cmd := &cobra.Command{
		Use:   "invite",
		Short: "Invite an existing account to the selected workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace invitations"); err != nil {
				return err
			}
			workspaceID, err := app.workspaceID()
			if err != nil {
				return err
			}
			if err := validation.Email("email", email); err != nil {
				return err
			}
			if role == "" {
				role = "member"
			}
			if role, err = validation.Enum("role", role, []string{"admin", "member", "viewer"}); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			invitation, err := app.Services.Workspaces.CreateInvitation(ctx, workspaceID, email, role)
			if err != nil {
				return err
			}
			if invitation == nil || invitation.Token == "" {
				return errors.New("the backend did not return an invitation token")
			}
			app.success("Invited %s as %s. Share this invitation token with them: %s", invitation.Email, invitation.Role, invitation.Token)
			return nil
		},
	}
	cmd.Flags().StringVar(&email, "email", "", "invitee email")
	cmd.Flags().StringVar(&role, "role", "member", "admin, member, or viewer")
	return cmd
}

func newWorkspaceAcceptInvitationCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "accept-invitation <token>",
		Short: "Accept a workspace invitation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace invitation acceptance"); err != nil {
				return err
			}
			token := strings.TrimSpace(args[0])
			if err := validation.ID("invitation token", token); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			if err := app.Services.Workspaces.AcceptInvitation(ctx, token); err != nil {
				return err
			}
			app.success("Accepted workspace invitation.")
			return nil
		},
	}
}

func newWorkspaceListCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List workspaces available to your account",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspaces"); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			workspaces, err := app.Services.Workspaces.List(ctx)
			if err != nil {
				return err
			}
			if len(workspaces) == 0 {
				app.empty("No workspaces were returned for this account.")
				return nil
			}
			rows := make([][]string, 0, len(workspaces))
			for _, workspace := range workspaces {
				marker := " "
				if workspace.ID == app.Config.WorkspaceID {
					marker = "*"
				}
				rows = append(rows, []string{
					marker,
					cell(workspace.ID, 24),
					cell(workspace.Name, 32),
					dash(workspace.Role),
					fmt.Sprintf("%d", workspace.MemberCount),
				})
			}
			app.table([]string{"", "ID", "NAME", "ROLE", "MEMBERS"}, rows)
			app.spacer()
			app.muted("* = selected workspace. Switch with 'douztech workspace switch <id>'.")
			return nil
		},
	}
}

func newWorkspaceCreateCommand(app *App) *cobra.Command {
	var (
		name        string
		description string
	)
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workspace",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace creation"); err != nil {
				return err
			}
			if strings.TrimSpace(name) == "" {
				if !app.Interactive {
					return errors.New("workspace name is required; pass --name")
				}
				values, err := prompts.RunForm(cmd.Context(), prompts.WorkspaceForm(app.Styles))
				if err != nil {
					return err
				}
				name = values["name"]
				if description == "" {
					description = values["description"]
				}
			}
			if err := validation.WorkspaceName("workspace name", name); err != nil {
				return err
			}
			if err := validation.Description("description", description); err != nil {
				return err
			}

			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			workspace, err := app.Services.Workspaces.Create(ctx, api.CreateWorkspaceRequest{
				Name:        strings.TrimSpace(name),
				Description: strings.TrimSpace(description),
			})
			if err != nil {
				return err
			}
			if workspace == nil || strings.TrimSpace(workspace.ID) == "" {
				return errors.New("the backend returned a workspace without an ID; the selection was not changed")
			}
			app.Config.WorkspaceID = workspace.ID
			if err := app.saveConfig(); err != nil {
				return err
			}
			app.success("Created workspace %s (%s) and selected it.", workspace.Name, workspace.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "workspace name")
	cmd.Flags().StringVar(&description, "description", "", "workspace description")
	return cmd
}

func newWorkspaceMembersCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "members [workspace-id]",
		Short: "List the members of a workspace",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Workspace members"); err != nil {
				return err
			}
			workspaceID := ""
			if len(args) == 1 {
				workspaceID = strings.TrimSpace(args[0])
				if err := validation.ID("workspace ID", workspaceID); err != nil {
					return err
				}
			} else {
				resolved, err := app.workspaceID()
				if err != nil {
					return err
				}
				workspaceID = resolved
			}

			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			members, err := app.Services.Workspaces.Members(ctx, workspaceID)
			if err != nil {
				return err
			}
			if len(members) == 0 {
				app.empty("No members were returned for this workspace.")
				return nil
			}
			rows := make([][]string, 0, len(members))
			for _, member := range members {
				rows = append(rows, []string{
					cell(member.User.DisplayName(), 24),
					cell(dash(member.User.Username), 18),
					cell(dash(member.User.Email), 30),
					cell(dash(member.Role), 12),
					formatTimestamp(member.JoinedAt),
				})
			}
			app.table([]string{"NAME", "USERNAME", "EMAIL", "ROLE", "JOINED"}, rows)
			return nil
		},
	}
}

func newWorkspaceSwitchCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "switch [workspace-id]",
		Short: "Select the workspace used by subsequent commands",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			workspaceID := ""
			if len(args) == 1 {
				workspaceID = strings.TrimSpace(args[0])
				if err := validation.ID("workspace ID", workspaceID); err != nil {
					return err
				}
			}

			if workspaceID == "" {
				if err := app.requireReady("Workspaces"); err != nil {
					return err
				}
				if !app.Interactive {
					return errors.New("workspace switch needs a workspace ID when not running in a terminal")
				}
				ctx, cancel := app.requestContext(cmd.Context())
				workspaces, err := app.Services.Workspaces.List(ctx)
				cancel()
				if err != nil {
					return err
				}
				if len(workspaces) == 0 {
					return errors.New("no workspaces were returned for this account")
				}
				option, err := prompts.RunSelect(cmd.Context(),
					prompts.NewSelect(app.Styles, "Select a workspace", prompts.WorkspaceOptions(workspaces)))
				if err != nil {
					return err
				}
				workspaceID = option.Value
			}

			if app.Services.Ready() {
				if err := app.requireReady("Workspaces"); err != nil {
					return err
				}
				ctx, cancel := app.requestContext(cmd.Context())
				workspaces, err := app.Services.Workspaces.List(ctx)
				cancel()
				if err != nil {
					return err
				}
				found := false
				for _, workspace := range workspaces {
					if workspace.ID == workspaceID {
						found = true
						break
					}
				}
				if !found {
					return fmt.Errorf("workspace %q is not available to this account", workspaceID)
				}
			} else {
				app.warn("the backend contract is pending; the workspace ID was saved without server verification")
			}

			app.Config.WorkspaceID = workspaceID
			if err := app.saveConfig(); err != nil {
				return err
			}
			app.success("Workspace set to %s.", workspaceID)
			return nil
		},
	}
}
