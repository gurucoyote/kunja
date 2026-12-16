package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/chzyer/readline"
	"github.com/spf13/cobra"
)

func commandPassword(password, prompt string, read func() ([]byte, error)) (string, error) {
	if password != "" {
		return password, nil
	}
	if prompt != "" {
		fmt.Fprint(os.Stderr, prompt)
	}
	raw, err := read()
	if prompt != "" {
		fmt.Fprintln(os.Stderr)
	}
	if err != nil {
		return "", fmt.Errorf("password must be given as argument or entered on a terminal: %w", err)
	}
	value := strings.TrimRight(string(raw), "\r\n")
	if value == "" {
		return "", fmt.Errorf("password must not be empty")
	}
	return value, nil
}

func promptPassword(password, prompt string) (string, error) {
	return commandPassword(password, prompt, func() ([]byte, error) {
		return readline.ReadPassword(int(os.Stdin.Fd()))
	})
}

var userNewCmd = &cobra.Command{
	Use:   "user-new NAME EMAIL [PASSWORD]",
	Short: "Create a user (admin only)",
	Long: `Create a user through the kronach API.

NAME and EMAIL are required. PASSWORD can be passed as the third argument or
entered on a terminal without echo. Use --admin to create another admin.`,
	Args: cobra.RangeArgs(2, 3),
	RunE: func(cmd *cobra.Command, args []string) error {
		name := strings.TrimSpace(args[0])
		email := strings.TrimSpace(args[1])
		if name == "" {
			return fmt.Errorf("name is required")
		}
		if email == "" {
			return fmt.Errorf("email is required")
		}
		passwordArg := ""
		if len(args) == 3 {
			passwordArg = args[2]
		}
		password, err := promptPassword(passwordArg, "Password: ")
		if err != nil {
			return err
		}
		admin, _ := cmd.Flags().GetBool("admin")
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		user, err := c.createUser(cmd.Context(), name, email, password, admin)
		if err != nil {
			return err
		}
		if Verbose {
			raw, err := json.MarshalIndent(user, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		role := ""
		if user.IsAdmin {
			role = " (admin)"
		}
		fmt.Printf("Created user #%d: %s <%s>%s\n", user.ID, user.Name, user.Email, role)
		return nil
	},
}

var userPasswordCmd = &cobra.Command{
	Use:   "user-password USER [PASSWORD]",
	Short: "Set a user's password (self or admin)",
	Long: `Set the password of USER (ID, email or name) through the kronach API.

An admin can reset any user; other users can change only their own password.
PASSWORD can be passed as the second argument or entered on a terminal without
echo.`,
	Args: cobra.RangeArgs(1, 2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ref := strings.TrimSpace(args[0])
		if ref == "" {
			return fmt.Errorf("user is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		id, err := resolveUserRef(cmd, c, ref)
		if err != nil {
			return err
		}
		passwordArg := ""
		if len(args) == 2 {
			passwordArg = args[1]
		}
		password, err := promptPassword(passwordArg, "Password: ")
		if err != nil {
			return err
		}
		if err := c.setUserPassword(cmd.Context(), id, password); err != nil {
			return err
		}
		fmt.Printf("Password changed for user %s (#%d)\n", ref, id)
		return nil
	},
}

var userEditCmd = &cobra.Command{
	Use:   "user-edit USER [--name NAME] [--email EMAIL] [--admin[=true|false]]",
	Short: "Edit a user's name, email or admin role (admin only)",
	Long: `Edit a user through the kronach API (admin only).

USER is an ID, email or name. Give at least one of --name, --email or
--admin. Use --admin=false to remove admin rights; the last remaining admin
cannot be demoted.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		ref := strings.TrimSpace(args[0])
		if ref == "" {
			return fmt.Errorf("user is required")
		}
		nameChanged := cmd.Flags().Changed("name")
		emailChanged := cmd.Flags().Changed("email")
		adminChanged := cmd.Flags().Changed("admin")
		if !nameChanged && !emailChanged && !adminChanged {
			return fmt.Errorf("give at least one of --name, --email or --admin")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		id, err := resolveUserRef(cmd, c, ref)
		if err != nil {
			return err
		}
		var name, email *string
		var admin *bool
		if nameChanged {
			v, _ := cmd.Flags().GetString("name")
			name = &v
		}
		if emailChanged {
			v, _ := cmd.Flags().GetString("email")
			email = &v
		}
		if adminChanged {
			v, _ := cmd.Flags().GetBool("admin")
			admin = &v
		}
		user, err := c.updateUser(cmd.Context(), id, name, email, admin)
		if err != nil {
			return err
		}
		if Verbose {
			raw, err := json.MarshalIndent(user, "", "  ")
			if err != nil {
				return err
			}
			fmt.Println(string(raw))
			return nil
		}
		role := ""
		if user.IsAdmin {
			role = " (admin)"
		}
		fmt.Printf("Updated user #%d: %s <%s>%s\n", user.ID, user.Name, user.Email, role)
		return nil
	},
}

func init() {
	userNewCmd.Flags().Bool("admin", false, "create an admin user")
	userEditCmd.Flags().String("name", "", "new display name")
	userEditCmd.Flags().String("email", "", "new email address")
	userEditCmd.Flags().Bool("admin", false, "grant or remove admin rights (use --admin=false to remove)")
	rootCmd.AddCommand(userNewCmd, userEditCmd, userPasswordCmd)
}
