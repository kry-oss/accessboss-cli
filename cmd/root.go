package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/kry-oss/accessboss-cli/internal/api"
	"github.com/kry-oss/accessboss-cli/internal/auth"
	"github.com/kry-oss/accessboss-cli/internal/boundary"
	"github.com/kry-oss/accessboss-cli/internal/config"
	"github.com/kry-oss/accessboss-cli/internal/notify"
	"github.com/kry-oss/accessboss-cli/internal/tui"
	"github.com/spf13/cobra"
)

var currentVersion string

var rootCmd = &cobra.Command{
	Use:          "accessboss",
	Short:        "Request just-in-time AWS and database access from the command line",
	Long:         "Request just-in-time AWS and database access from the command line.\n\nRun 'accessboss setup <server-url>' once, then 'accessboss' to request access.",
	SilenceUsage: true,
	Args:         cobra.NoArgs,
	CompletionOptions: cobra.CompletionOptions{
		DisableDefaultCmd: true,
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		settings, err := config.LoadSettings()
		if err != nil {
			return err
		}
		conn, err := connect(api.New(settings.Server, currentVersion))
		if err != nil {
			return err
		}
		cfg := conn.cfg

		chosen, err := tui.PickScope(scopeItems(cfg), currentVersion, fetchLatestVersion)
		if err != nil {
			return err
		}
		if chosen == "" {
			return nil
		}

		duration, err := tui.PickDuration()
		if err != nil {
			return err
		}
		if duration == "" {
			return nil
		}

		reason, err := promptReason()
		if err != nil {
			return err
		}
		if reason == "" {
			return fmt.Errorf("reason cannot be empty")
		}

		// The pickers can take a while; make sure the token is still fresh.
		client, claims, err := conn.authenticate()
		if err != nil {
			return err
		}

		scopeDef := cfg.Scopes[chosen]

		spinner := tui.StartSpinner(fmt.Sprintf("Requesting %s access to %q as %s... 🐌", duration, chosen, claims.Name))
		result, postErr := client.Request(api.RequestBody{
			Duration:       duration,
			MessageID:      "N/A",
			Reason:         reason,
			Requester:      claims.Name,
			RequesterEmail: claims.Email,
			Scope:          chosen,
		})
		spinner.Stop()

		if postErr != nil {
			if errors.Is(postErr, api.ErrTimeout) {
				return fmt.Errorf("%s", cfg.WithSupportHint("timed out waiting for the access request — access may still be granted"))
			}
			return postErr
		}

		if !result.AlreadyMember {
			if err := pollForGroup(client, cfg, cfg.GroupName(chosen)); err != nil {
				return err
			}
		}
		fmt.Printf("Access granted: %s\n", scopeDef.Description)
		notify.Send("accessboss", "Access granted: "+scopeDef.Description)

		if scopeDef.IsDatabase() {
			creds, err := boundary.GetCredentials(cfg.Boundary, *scopeDef.Boundary)
			if err != nil {
				return fmt.Errorf("boundary: %w", err)
			}
			printDBCredentials(creds)
		}

		return nil
	},
}

// connection is a signed-in session with the accessboss server.
type connection struct {
	base *api.Client
	oidc config.OIDCConfig
	cfg  *config.Config
}

// connect discovers how to sign in, signs in (stored token, silent refresh, or browser),
// and fetches the server config. A token the server rejects is replaced once.
func connect(base *api.Client) (*connection, error) {
	d, err := base.Discover()
	if err != nil {
		return nil, err
	}
	conn := &connection{base: base, oidc: d.OIDC}

	client, _, err := conn.authenticate()
	if err != nil {
		return nil, err
	}
	cfg, err := client.Config()
	if errors.Is(err, api.ErrUnauthorized) {
		_ = auth.ExpireAccessToken(d.OIDC)
		if client, _, err = conn.authenticate(); err != nil {
			return nil, err
		}
		cfg, err = client.Config()
	}
	if err != nil {
		return nil, err
	}
	conn.cfg = cfg
	return conn, nil
}

// authenticate returns an API client carrying a valid access token.
func (c *connection) authenticate() (*api.Client, *auth.Claims, error) {
	token, claims, err := auth.GetToken(c.oidc)
	if err != nil {
		return nil, nil, fmt.Errorf("authenticate: %w", err)
	}
	return c.base.WithToken(token), claims, nil
}

// scopeItems lists the scopes for the picker: database scopes first, then the rest, each
// sorted by name.
func scopeItems(cfg *config.Config) []tui.ScopeItem {
	var dbItems, awsItems []tui.ScopeItem
	for name, scope := range cfg.Scopes {
		item := tui.ScopeItem{Name: name, Desc: scope.Description, IsDatabase: scope.IsDatabase()}
		if scope.IsDatabase() {
			dbItems = append(dbItems, item)
		} else {
			awsItems = append(awsItems, item)
		}
	}
	sort.Slice(dbItems, func(i, j int) bool { return dbItems[i].Name < dbItems[j].Name })
	sort.Slice(awsItems, func(i, j int) bool { return awsItems[i].Name < awsItems[j].Name })
	return append(dbItems, awsItems...)
}

func pollForGroup(client *api.Client, cfg *config.Config, expectedGroup string) error {
	spinner := tui.StartSpinner("Waiting for Entra → AWS sync...")
	defer spinner.Stop()

	deadline := time.Now().Add(5 * time.Minute)
	for time.Now().Before(deadline) {
		status, err := client.Status()
		if err == nil {
			for _, g := range status.Groups {
				if g == expectedGroup {
					return nil
				}
			}
		}
		time.Sleep(5 * time.Second)
	}
	return fmt.Errorf("%s", cfg.WithSupportHint("timed out waiting for AWS provisioning"))
}

func printDBCredentials(creds *boundary.Credentials) {
	fmt.Println()
	if creds.Description != "" {
		fmt.Println(creds.Description)
	}
	fmt.Println("Database credentials (valid for 1 hour — re-run accessboss to get fresh credentials within your access window):")
	fmt.Printf("  Username: %s\n", creds.Username)
	fmt.Printf("  Password: %s\n", creds.Password)
	fmt.Println()
}

func promptReason() (string, error) {
	fmt.Print("Reason: ")
	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil {
		return "", fmt.Errorf("read reason: %w", err)
	}
	return strings.TrimSpace(line), nil
}

func Execute(version string) {
	currentVersion = version
	rootCmd.Version = version
	if err := rootCmd.Execute(); err != nil {
		notify.Send("accessboss", "Error: "+err.Error())
		os.Exit(1)
	}
}
