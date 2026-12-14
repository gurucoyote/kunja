package cmd

import (
	"fmt"

	"kronach/adapter/vikunja"
	"kronach/api"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var loginCmd = &cobra.Command{
	Use:   "login",
	Short: "Authenticate with the Vikunja API and store the token in the config",
	Annotations: map[string]string{
		"skip_mcp":       "true",
		annotationNoAuth: "true",
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		ctx := cmd.Context()
		username := viper.GetString("username")
		password := viper.GetString("password")
		baseURL := viper.GetString("baseUrl")

		if username == "" || password == "" || baseURL == "" {
			fmt.Println("username, password and baseurl must be set (flags, env or config)")
			return fmt.Errorf("username, password and baseurl must be set")
		}

		client := api.NewApiClient(baseURL, "", api.ClientOptions{
			InsecureSkipVerify: viper.GetBool("insecure"),
		})
		adapter := vikunja.New(client)

		token, err := adapter.Login(ctx, username, password, "")
		if err != nil {
			fmt.Println("Login failed:", err)
			return fmt.Errorf("login failed: %w", err)
		}

		viper.Set("token", token)
		if err := viper.WriteConfig(); err != nil {
			fmt.Println("Failed to write config:", err)
			return fmt.Errorf("failed to write config: %w", err)
		}

		fmt.Println("Login successful – token saved to config.")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(loginCmd)
}
