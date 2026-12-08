package cmd

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/kry-oss/accessboss-cli/internal/api"
	"github.com/kry-oss/accessboss-cli/internal/auth"
	"github.com/kry-oss/accessboss-cli/internal/config"
)

var setupCmd = &cobra.Command{
	Use:   "setup <server-url>",
	Short: "Point accessboss at an accessboss server",
	Long: "Point accessboss at an accessboss server and save its URL to\n" +
		"$XDG_CONFIG_HOME/accessboss/config.yaml (default ~/.config/accessboss/config.yaml).\n" +
		"The URL is checked against the server's public discovery endpoint; no sign-in\n" +
		"happens here. Running 'accessboss' signs in when needed and fetches everything\n" +
		"else from the server.",
	Example: "  accessboss setup https://access.example.com",
	Args:    cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		server, err := config.NormalizeServer(args[0])
		if err != nil {
			return err
		}
		if _, err := api.New(server, currentVersion).Discover(); err != nil {
			return err
		}
		path, err := config.SaveSettings(&config.Settings{Server: server})
		if err != nil {
			return fmt.Errorf("save settings: %w", err)
		}
		fmt.Printf("Saved server %s to %s\n", server, path)
		if env := os.Getenv(config.ServerEnv); env != "" {
			fmt.Printf("Note: %s is set and overrides the saved server.\n", config.ServerEnv)
		}
		fmt.Println("Run 'accessboss' to request access.")
		return nil
	},
}

var logoutCmd = &cobra.Command{
	Use:   "logout",
	Short: "Remove stored tokens for the configured server",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		settings, err := config.LoadSettings()
		if err != nil {
			return err
		}
		d, err := api.New(settings.Server, currentVersion).Discover()
		if err != nil {
			return err
		}
		if err := auth.Logout(d.OIDC); err != nil {
			return err
		}
		fmt.Println("Signed out.")
		return nil
	},
}

func init() {
	rootCmd.AddCommand(setupCmd, logoutCmd)
}
