package cmd

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var loginCmd = &cobra.Command{
	Use:   "login [EMAIL] [PASSWORD]",
	Short: "Authenticate with the kronach API and store the token in the config",
	Annotations: map[string]string{
		"skip_mcp":       "true",
		annotationNoAuth: "true",
	},
	Args: cobra.MaximumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		email := strings.TrimSpace(viper.GetString("username"))
		password := viper.GetString("password")
		if len(args) >= 1 && strings.TrimSpace(args[0]) != "" {
			email = strings.TrimSpace(args[0])
		}
		if len(args) >= 2 {
			password = args[1]
		} else if len(args) == 1 && !cmd.Flags().Changed("password") && password == "" {
			return fmt.Errorf("password must be given as argument, flag or config")
		}
		baseURL := configBaseURL()
		if email == "" || password == "" || baseURL == "" {
			return fmt.Errorf("email, password and baseurl must be set (flags, args or config)")
		}
		client := newTrackerClient(baseURL, "")
		token, err := client.login(ctx, email, password)
		if err != nil {
			return fmt.Errorf("login failed: %w", err)
		}
		viper.Set("baseUrl", strings.TrimRight(baseURL, "/"))
		viper.Set("username", email)
		viper.Set("token", token)
		if err := viper.WriteConfig(); err != nil {
			return fmt.Errorf("failed to write config: %w", err)
		}
		fmt.Println("Login successful - token saved to config.")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(loginCmd)
}
