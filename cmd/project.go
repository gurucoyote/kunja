package cmd

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spf13/cobra"
)

var projectsCmd = &cobra.Command{
	Use:   "projects",
	Short: "List projects",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		archived, _ := cmd.Flags().GetBool("archived")
		projects, err := c.projects(cmd.Context(), archived)
		if err != nil {
			return err
		}
		if Verbose {
			raw, _ := json.MarshalIndent(projects, "", "  ")
			fmt.Println(string(raw))
			return nil
		}
		for _, p := range projects {
			line := fmt.Sprintf("#%d  %s", p.ID, p.Title)
			if p.Archived {
				line += "  [archived]"
			}
			fmt.Println(line)
		}
		return nil
	},
}

var projectNewCmd = &cobra.Command{
	Use:   "project-new TITLE...",
	Short: "Create a new project",
	Args:  cobra.MinimumNArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		title := strings.TrimSpace(strings.Join(args, " "))
		if title == "" {
			return fmt.Errorf("project title is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		description, _ := cmd.Flags().GetString("description")
		p, err := c.createProject(cmd.Context(), title, description)
		if err != nil {
			return err
		}
		fmt.Printf("Created project #%d: %s\n", p.ID, p.Title)
		return nil
	},
}

func archiveCommand(use, short string, archived bool) *cobra.Command {
	return &cobra.Command{
		Use:   use + " PROJECT_ID",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseIDArg(args[0])
			if err != nil {
				return err
			}
			c, err := currentTrackerClient()
			if err != nil {
				return err
			}
			if err := c.setProjectArchived(cmd.Context(), id, archived); err != nil {
				return err
			}
			state := "archived"
			if !archived {
				state = "unarchived"
			}
			fmt.Printf("Project #%d %s\n", id, state)
			return nil
		},
	}
}

func init() {
	projectsCmd.Flags().Bool("archived", false, "include archived projects")
	projectNewCmd.Flags().String("description", "", "project description")
	rootCmd.AddCommand(projectsCmd, projectNewCmd,
		archiveCommand("project-archive", "Archive a project", true),
		archiveCommand("project-unarchive", "Unarchive a project", false),
	)
}
