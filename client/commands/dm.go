package commands

import (
	"fmt"
	"strings"

	"github.com/ben-anass/DouzTach/client/validation"
	"github.com/spf13/cobra"
)

func newDMCommand(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "dm",
		Short: "Exchange private direct messages",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(
		newDMConversationsCommand(app),
		newDMOpenCommand(app),
		newDMMembersCommand(app),
		newDMMessagesCommand(app),
		newDMSendCommand(app),
		newDMReadCommand(app),
	)
	return cmd
}

func newDMConversationsCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:     "conversations",
		Aliases: []string{"list", "ls"},
		Short:   "List direct conversations",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			conversations, err := app.Services.DirectMessages.Conversations(ctx)
			if err != nil {
				return err
			}
			if len(conversations) == 0 {
				app.empty("No direct conversations.")
				return nil
			}
			rows := make([][]string, 0, len(conversations))
			for _, conversation := range conversations {
				rows = append(rows, []string{
					conversation.ID,
					dash(conversation.WorkspaceID),
					relativeTime(conversation.UpdatedAt, app.Now()),
				})
			}
			app.table([]string{"CONVERSATION", "WORKSPACE", "UPDATED"}, rows)
			return nil
		},
	}
}

func newDMOpenCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "open <recipient-user-id>",
		Short: "Create or retrieve a direct conversation",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			recipientID := strings.TrimSpace(args[0])
			if err := validation.ID("recipient user ID", recipientID); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			workspaceID := strings.TrimSpace(app.Config.WorkspaceID)
			conversation, err := app.Services.DirectMessages.Open(ctx, recipientID, workspaceID)
			if err != nil {
				return err
			}
			app.success("Conversation %s is ready.", conversation.ID)
			return nil
		},
	}
}

func newDMMembersCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "members <conversation-id>",
		Short: "List direct conversation members",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			conversationID := strings.TrimSpace(args[0])
			if err := validation.ID("conversation ID", conversationID); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			members, err := app.Services.DirectMessages.Members(ctx, conversationID)
			if err != nil {
				return err
			}
			rows := make([][]string, 0, len(members))
			for _, member := range members {
				name := member.Username
				if strings.TrimSpace(name) == "" {
					name = member.Nickname
				}
				if strings.TrimSpace(name) == "" {
					name = member.Email
				}
				rows = append(rows, []string{member.UserID, name, relativeTime(member.CreatedAt, app.Now())})
			}
			if len(rows) == 0 {
				app.empty("No conversation members.")
				return nil
			}
			app.table([]string{"USER", "NAME", "JOINED"}, rows)
			return nil
		},
	}
}

func newDMMessagesCommand(app *App) *cobra.Command {
	var limit, offset int
	cmd := &cobra.Command{
		Use:   "messages <conversation-id>",
		Short: "Retrieve direct message history",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			conversationID := strings.TrimSpace(args[0])
			if err := validation.ID("conversation ID", conversationID); err != nil {
				return err
			}
			if limit < 1 || limit > 100 {
				return fmt.Errorf("--limit must be between 1 and 100")
			}
			if offset < 0 {
				return fmt.Errorf("--offset must be non-negative")
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			messages, err := app.Services.DirectMessages.Messages(ctx, conversationID, limit, offset)
			if err != nil {
				return err
			}
			if len(messages) == 0 {
				app.empty("No direct messages.")
				return nil
			}
			rows := make([][]string, 0, len(messages))
			for _, message := range messages {
				rows = append(rows, []string{
					relativeTime(message.CreatedAt, app.Now()),
					cell(message.SenderName, 20),
					cell(message.Body, 80),
				})
			}
			app.table([]string{"WHEN", "SENDER", "MESSAGE"}, rows)
			return nil
		},
	}
	cmd.Flags().IntVar(&limit, "limit", 50, "messages to retrieve")
	cmd.Flags().IntVar(&offset, "offset", 0, "pagination offset")
	return cmd
}

func newDMSendCommand(app *App) *cobra.Command {
	var body string
	cmd := &cobra.Command{
		Use:   "send <conversation-id>",
		Short: "Send a direct message",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			conversationID := strings.TrimSpace(args[0])
			if err := validation.ID("conversation ID", conversationID); err != nil {
				return err
			}
			body = strings.TrimSpace(body)
			if body == "" {
				return fmt.Errorf("--message is required")
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			message, err := app.Services.DirectMessages.Send(ctx, conversationID, body)
			if err != nil {
				return err
			}
			app.success("Sent direct message %s.", message.ID)
			return nil
		},
	}
	cmd.Flags().StringVarP(&body, "message", "m", "", "message body")
	return cmd
}

func newDMReadCommand(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "read <conversation-id> <message-id>",
		Short: "Mark a direct message as read",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := app.requireReady("Direct messages"); err != nil {
				return err
			}
			conversationID, messageID := strings.TrimSpace(args[0]), strings.TrimSpace(args[1])
			if err := validation.ID("conversation ID", conversationID); err != nil {
				return err
			}
			if err := validation.ID("message ID", messageID); err != nil {
				return err
			}
			ctx, cancel := app.requestContext(cmd.Context())
			defer cancel()
			if _, err := app.Services.DirectMessages.MarkRead(ctx, conversationID, messageID); err != nil {
				return err
			}
			app.success("Marked direct message %s as read.", messageID)
			return nil
		},
	}
}
