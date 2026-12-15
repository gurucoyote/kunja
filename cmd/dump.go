package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/gurucoyote/kronach/internal/tracker"
)

func (c *trackerClient) exportDump(ctx context.Context) ([]byte, error) {
	return c.rawRequest(ctx, http.MethodGet, "/api/export", nil)
}

type importResult struct {
	Status string             `json:"status"`
	Counts tracker.DumpCounts `json:"counts"`
}

func (c *trackerClient) importDump(ctx context.Context, raw []byte) (importResult, error) {
	body, err := c.rawRequest(ctx, http.MethodPost, "/api/import", raw)
	if err != nil {
		return importResult{}, err
	}
	var out importResult
	if err := json.Unmarshal(body, &out); err != nil {
		return importResult{}, fmt.Errorf("import response: %w", err)
	}
	if out.Status != "imported" {
		return importResult{}, fmt.Errorf("import response status %q", out.Status)
	}
	return out, nil
}

func (c *trackerClient) rawRequest(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	var reader io.Reader
	if body != nil {
		reader = strings.NewReader(string(body))
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return nil, err
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var payload struct {
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &payload); err == nil && payload.Error != "" {
			return nil, fmt.Errorf("status %d: %s", resp.StatusCode, payload.Error)
		}
		return nil, fmt.Errorf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return raw, nil
}

var exportCmd = &cobra.Command{
	Use:   "export [FILE]",
	Short: "Export the complete database as a JSON dump",
	Long: `Download a complete dump of the tracker database as JSON.

The dump contains users (including password and token hashes), sessions,
projects, tasks, assignees, approvals, task history and email notification
state. It is meant to move an instance or restore a backup, so keep it
private. Use '-' as FILE to write the JSON to standard output.`,
	Args: cobra.MaximumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		output, _ := cmd.Flags().GetString("output")
		outPath := output
		if len(args) == 1 {
			if outPath != "" {
				return fmt.Errorf("give either FILE or --output, not both")
			}
			outPath = args[0]
		}
		if outPath == "" {
			return fmt.Errorf("FILE or --output FILE is required (use '-' for stdout)")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		raw, err := c.exportDump(cmd.Context())
		if err != nil {
			return err
		}
		var dump tracker.Dump
		if err := json.Unmarshal(raw, &dump); err != nil {
			return fmt.Errorf("export response is not a dump: %w", err)
		}
		if outPath == "-" {
			_, err := os.Stdout.Write(raw)
			return err
		}
		if err := os.WriteFile(outPath, raw, 0o600); err != nil {
			return err
		}
		// WriteFile keeps the mode of an existing file; force private bits.
		if err := os.Chmod(outPath, 0o600); err != nil {
			return err
		}
		counts := dump.Counts()
		fmt.Printf("Exported %d users, %d projects, %d tasks, %d events to %s\n",
			counts.Users, counts.Projects, counts.Tasks, counts.Events, outPath)
		fmt.Fprintln(os.Stderr, "The dump contains password and token hashes; keep it private.")
		return nil
	},
}

var importCmd = &cobra.Command{
	Use:   "import FILE --replace",
	Short: "Replace the server database with a JSON dump",
	Long: `Upload an export dump and replace all data on the server.

The import is atomic: an invalid file leaves the existing database untouched.
The dump restores users, sessions, tokens, projects, tasks and history with
their original IDs. Pass '-' as FILE to read the JSON from standard input.
Because this replaces every user and session, your current token may stop
working; in that case sign in again with the restored credentials.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		replace, _ := cmd.Flags().GetBool("replace")
		if !replace {
			return fmt.Errorf("import replaces all data on the server; pass --replace to confirm")
		}
		var raw []byte
		var err error
		if args[0] == "-" {
			raw, err = io.ReadAll(os.Stdin)
		} else {
			raw, err = os.ReadFile(args[0])
		}
		if err != nil {
			return err
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		res, err := c.importDump(cmd.Context(), raw)
		if err != nil {
			return err
		}
		fmt.Printf("Imported %d users, %d projects, %d tasks, %d events\n",
			res.Counts.Users, res.Counts.Projects, res.Counts.Tasks, res.Counts.Events)
		fmt.Println("All server data was replaced. If your current token stopped working, run `kh login` again.")
		return nil
	},
}

func init() {
	exportCmd.Flags().StringP("output", "o", "", "write the dump to this file ('-' for stdout)")
	importCmd.Flags().Bool("replace", false, "confirm replacing all data on the server")
	rootCmd.AddCommand(exportCmd, importCmd)
}
