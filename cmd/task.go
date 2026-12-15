package cmd

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/spf13/cobra"
)

func priorityValue(s string) (int, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "high", "hoch":
		return 1, nil
	case "2", "normal", "":
		return 2, nil
	case "3", "low", "niedrig":
		return 3, nil
	default:
		return 0, fmt.Errorf("invalid priority %q (high, normal, low or 1-3)", s)
	}
}

func priorityLabel(p int) string {
	switch p {
	case 1:
		return "high"
	case 3:
		return "low"
	default:
		return "normal"
	}
}

func userLabel(id int64, users map[int64]apiUser) string {
	if u, ok := users[id]; ok {
		return fmt.Sprintf("%s (#%d)", u.Name, id)
	}
	return fmt.Sprintf("#%d", id)
}

func loadUsers(cmd *cobra.Command, c *trackerClient) map[int64]apiUser {
	out := map[int64]apiUser{}
	users, err := c.users(cmd.Context())
	if err != nil {
		return out
	}
	for _, u := range users {
		out[u.ID] = u
	}
	return out
}

func loadProjects(cmd *cobra.Command, c *trackerClient) map[int64]apiProject {
	out := map[int64]apiProject{}
	projects, err := c.projects(cmd.Context(), true)
	if err != nil {
		return out
	}
	for _, p := range projects {
		out[p.ID] = p
	}
	return out
}

func resolveUserRef(cmd *cobra.Command, c *trackerClient, ref string) (int64, error) {
	return c.resolveUserID(cmd.Context(), ref)
}

func resolveAssigneeRefs(cmd *cobra.Command, c *trackerClient, refs []string) ([]int64, error) {
	if len(refs) == 1 && strings.EqualFold(strings.TrimSpace(refs[0]), "none") {
		return []int64{}, nil
	}
	var out []int64
	for _, ref := range refs {
		if strings.TrimSpace(ref) == "" {
			continue
		}
		id, err := resolveUserRef(cmd, c, ref)
		if err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

func printTaskList(cmd *cobra.Command, c *trackerClient, tasks []apiTask) {
	if len(tasks) == 0 {
		fmt.Println("No tasks.")
		return
	}
	users := loadUsers(cmd, c)
	projects := loadProjects(cmd, c)
	for _, t := range tasks {
		parts := []string{fmt.Sprintf("#%d", t.ID), "[" + t.State + "]", priorityLabel(t.Priority)}
		if t.Due != "" {
			parts = append(parts, "due "+t.Due)
		}
		if p, ok := projects[t.ProjectID]; ok && p.Title != "" {
			parts = append(parts, p.Title)
		} else {
			parts = append(parts, fmt.Sprintf("project #%d", t.ProjectID))
		}
		parts = append(parts, t.Title)
		if len(t.ApprovalsNeeded) > 0 {
			parts = append(parts, fmt.Sprintf("%d/%d done", len(t.ApprovedBy), len(t.ApprovalsNeeded)))
		}
		line := strings.Join(parts, "  ")
		if len(t.AssigneeIDs) > 0 {
			var names []string
			for _, id := range t.AssigneeIDs {
				names = append(names, userLabel(id, users))
			}
			line += "  assignees: " + strings.Join(names, ", ")
		}
		fmt.Println(line)
	}
}

func printTask(cmd *cobra.Command, c *trackerClient, t apiTask) {
	users := loadUsers(cmd, c)
	projects := loadProjects(cmd, c)
	project := fmt.Sprintf("#%d", t.ProjectID)
	if p, ok := projects[t.ProjectID]; ok && p.Title != "" {
		project = fmt.Sprintf("%s (#%d)", p.Title, t.ProjectID)
	}
	fmt.Printf("Task #%d: %s\n", t.ID, t.Title)
	fmt.Println("Project:", project)
	fmt.Println("State:", t.State)
	fmt.Printf("Priority: %s (%d)\n", priorityLabel(t.Priority), t.Priority)
	fmt.Println("Owner:", userLabel(t.OwnerID, users))
	var assignees []string
	for _, id := range t.AssigneeIDs {
		assignees = append(assignees, userLabel(id, users))
	}
	if len(assignees) == 0 {
		fmt.Println("Assignees: none")
	} else {
		fmt.Println("Assignees:", strings.Join(assignees, ", "))
	}
	var approved []string
	for _, id := range t.ApprovedBy {
		approved = append(approved, userLabel(id, users))
	}
	var needed []string
	for _, id := range t.ApprovalsNeeded {
		needed = append(needed, userLabel(id, users))
	}
	fmt.Printf("Approved: %s; needed: %s\n", strings.Join(approved, ", "), strings.Join(needed, ", "))
	if t.ParentID != nil {
		fmt.Printf("Parent: #%d\n", *t.ParentID)
	}
	if t.Due != "" {
		fmt.Println("Due:", t.Due)
	}
	if t.Remind != "" {
		fmt.Println("Remind:", t.Remind)
	}
	if t.NotifyEmail {
		fmt.Println("Notify email: yes")
	}
	if t.DiscardedAt != "" {
		fmt.Println("Discarded at:", t.DiscardedAt)
	}
	if t.StartedAt != "" {
		fmt.Println("Started at:", t.StartedAt)
	}
	fmt.Println("Created:", t.CreatedAt)
	fmt.Println("Updated:", t.UpdatedAt)
	if strings.TrimSpace(t.Description) != "" {
		fmt.Println("Description:")
		fmt.Println(t.Description)
	}
}

func printTaskJSON(t apiTask) error {
	raw, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(raw))
	return nil
}

var newCmd = &cobra.Command{
	Use:   "new [TITLE]",
	Short: "Create a task in a project",
	Long:  `Create a task. The title is positional; the project is required with --project. By default the current user is owner and assignee.`,
	Args:  cobra.ArbitraryArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		title := strings.TrimSpace(strings.Join(args, " "))
		if title == "" {
			return fmt.Errorf("title is required")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		projectID, _ := cmd.Flags().GetInt64("project")
		if projectID <= 0 {
			return fmt.Errorf("project is required (--project)")
		}
		payload := map[string]any{"project_id": projectID, "title": title}
		if cmd.Flags().Changed("description") {
			v, _ := cmd.Flags().GetString("description")
			payload["description"] = v
		}
		if cmd.Flags().Changed("due") {
			v, _ := cmd.Flags().GetString("due")
			payload["due"] = v
		}
		if cmd.Flags().Changed("remind") {
			v, _ := cmd.Flags().GetString("remind")
			payload["remind"] = v
		}
		if cmd.Flags().Changed("priority") {
			raw, _ := cmd.Flags().GetString("priority")
			p, err := priorityValue(raw)
			if err != nil {
				return err
			}
			payload["priority"] = p
		}
		if cmd.Flags().Changed("owner") {
			ref, _ := cmd.Flags().GetString("owner")
			id, err := resolveUserRef(cmd, c, ref)
			if err != nil {
				return err
			}
			payload["owner_id"] = id
		}
		if cmd.Flags().Changed("assignee") {
			refs, _ := cmd.Flags().GetStringArray("assignee")
			ids, err := resolveAssigneeRefs(cmd, c, refs)
			if err != nil {
				return err
			}
			payload["assignee_ids"] = ids
		}
		if cmd.Flags().Changed("parent") {
			parent, _ := cmd.Flags().GetInt64("parent")
			if parent > 0 {
				payload["parent_id"] = parent
			}
		}
		if cmd.Flags().Changed("notify-email") {
			v, _ := cmd.Flags().GetBool("notify-email")
			payload["notify_email"] = v
		}
		created, err := c.createTask(cmd.Context(), payload)
		if err != nil {
			return err
		}
		if Verbose {
			return printTaskJSON(created)
		}
		fmt.Printf("Created task #%d: %s\n", created.ID, created.Title)
		return nil
	},
}

var editCmd = &cobra.Command{
	Use:   "edit TASK_ID",
	Short: "Change task content (never state)",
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
		payload := map[string]any{}
		for _, flag := range []string{"title", "description", "due", "remind"} {
			if cmd.Flags().Changed(flag) {
				v, _ := cmd.Flags().GetString(flag)
				payload[flag] = v
			}
		}
		if cmd.Flags().Changed("priority") {
			raw, _ := cmd.Flags().GetString("priority")
			p, err := priorityValue(raw)
			if err != nil {
				return err
			}
			payload["priority"] = p
		}
		if cmd.Flags().Changed("project") {
			v, _ := cmd.Flags().GetInt64("project")
			payload["project_id"] = v
		}
		if cmd.Flags().Changed("parent") {
			v, _ := cmd.Flags().GetInt64("parent")
			payload["parent_id"] = v
		}
		if cmd.Flags().Changed("owner") {
			ref, _ := cmd.Flags().GetString("owner")
			uid, err := resolveUserRef(cmd, c, ref)
			if err != nil {
				return err
			}
			payload["owner_id"] = uid
		}
		if cmd.Flags().Changed("assignee") {
			refs, _ := cmd.Flags().GetStringArray("assignee")
			ids, err := resolveAssigneeRefs(cmd, c, refs)
			if err != nil {
				return err
			}
			payload["assignee_ids"] = ids
		}
		if cmd.Flags().Changed("notify-email") {
			v, _ := cmd.Flags().GetBool("notify-email")
			payload["notify_email"] = v
		}
		if len(payload) == 0 {
			return fmt.Errorf("edit needs at least one changed field")
		}
		updated, err := c.patchTask(cmd.Context(), id, payload)
		if err != nil {
			return err
		}
		if Verbose {
			return printTaskJSON(updated)
		}
		fmt.Printf("Updated task #%d: %s (%s)\n", updated.ID, updated.Title, updated.State)
		return nil
	},
}

var showCmd = &cobra.Command{
	Use:   "show TASK_ID",
	Short: "Show a task with description and approvals",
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
		t, err := c.task(cmd.Context(), id)
		if err != nil {
			return err
		}
		if Verbose {
			return printTaskJSON(t)
		}
		printTask(cmd, c, t)
		return nil
	},
}

var deleteCmd = &cobra.Command{
	Use:   "delete TASK_ID",
	Short: "Delete a task permanently (prefer discard for history)",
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
		if err := c.deleteTask(cmd.Context(), id); err != nil {
			return err
		}
		fmt.Printf("Deleted task #%d\n", id)
		return nil
	},
}

func actionCommand(use, short, action string, needReason bool) *cobra.Command {
	cmd := &cobra.Command{
		Use:   use + " TASK_ID",
		Short: short,
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseIDArg(args[0])
			if err != nil {
				return err
			}
			reason, _ := cmd.Flags().GetString("reason")
			if needReason && strings.TrimSpace(reason) == "" {
				return fmt.Errorf("reason is required (--reason)")
			}
			c, err := currentTrackerClient()
			if err != nil {
				return err
			}
			t, err := c.action(cmd.Context(), id, action, reason)
			if err != nil {
				return err
			}
			if Verbose {
				return printTaskJSON(t)
			}
			fmt.Printf("Task #%d is now %s\n", t.ID, t.State)
			return nil
		},
	}
	if needReason {
		cmd.Flags().StringP("reason", "r", "", "reason for the history")
	}
	return cmd
}

var commentCmd = &cobra.Command{
	Use:   "comment TASK_ID TEXT...",
	Short: "Add a comment to the task history",
	Args:  cobra.MinimumNArgs(2),
	RunE: func(cmd *cobra.Command, args []string) error {
		id, err := parseIDArg(args[0])
		if err != nil {
			return err
		}
		body := strings.TrimSpace(strings.Join(args[1:], " "))
		if body == "" {
			return fmt.Errorf("comment must not be empty")
		}
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		if err := c.addComment(cmd.Context(), id, body); err != nil {
			return err
		}
		fmt.Printf("Comment added to task #%d\n", id)
		return nil
	},
}

var eventsCmd = &cobra.Command{
	Use:   "events TASK_ID",
	Short: "Show the history of a task",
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
		events, err := c.taskEvents(cmd.Context(), id)
		if err != nil {
			return err
		}
		if Verbose {
			raw, _ := json.MarshalIndent(events, "", "  ")
			fmt.Println(string(raw))
			return nil
		}
		users := loadUsers(cmd, c)
		if len(events) == 0 {
			fmt.Println("No events.")
			return nil
		}
		for _, ev := range events {
			line := fmt.Sprintf("%s  %s  %s", ev.CreatedAt, ev.Kind, userLabel(ev.ActorID, users))
			if ev.Reason != "" {
				line += ": " + ev.Reason
			}
			fmt.Println(line)
		}
		return nil
	},
}

var usersCmd = &cobra.Command{
	Use:   "users",
	Short: "List users",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		users, err := c.users(cmd.Context())
		if err != nil {
			return err
		}
		sort.Slice(users, func(i, j int) bool { return users[i].ID < users[j].ID })
		if Verbose {
			raw, _ := json.MarshalIndent(users, "", "  ")
			fmt.Println(string(raw))
			return nil
		}
		for _, u := range users {
			admin := ""
			if u.IsAdmin {
				admin = " (admin)"
			}
			fmt.Printf("#%d  %s  <%s>%s\n", u.ID, u.Name, u.Email, admin)
		}
		return nil
	},
}

var meCmd = &cobra.Command{
	Use:   "me",
	Short: "Show the signed-in user",
	RunE: func(cmd *cobra.Command, args []string) error {
		c, err := currentTrackerClient()
		if err != nil {
			return err
		}
		u, err := c.me(cmd.Context())
		if err != nil {
			return err
		}
		raw, _ := json.MarshalIndent(u, "", "  ")
		fmt.Println(string(raw))
		return nil
	},
}

func init() {
	newCmd.Flags().Int64P("project", "P", 0, "project ID")
	newCmd.Flags().String("description", "", "description")
	newCmd.Flags().StringP("due", "d", "", "due date YYYY-MM-DD")
	newCmd.Flags().String("remind", "", "reminder date YYYY-MM-DD")
	newCmd.Flags().String("priority", "normal", "priority: high, normal, low or 1-3")
	newCmd.Flags().String("owner", "", "owner by ID, email or name")
	newCmd.Flags().StringArray("assignee", nil, "assignee by ID, email or name (repeatable; 'none' clears)")
	newCmd.Flags().Int64("parent", 0, "parent task ID")
	newCmd.Flags().Bool("notify-email", false, "notify assignees by email when due or reminded")

	editCmd.Flags().StringP("title", "t", "", "new title")
	editCmd.Flags().String("description", "", "new description")
	editCmd.Flags().StringP("due", "d", "", "new due date YYYY-MM-DD (empty clears)")
	editCmd.Flags().String("remind", "", "new reminder date YYYY-MM-DD (empty clears)")
	editCmd.Flags().String("priority", "", "priority: high, normal, low or 1-3")
	editCmd.Flags().Int64P("project", "P", 0, "new project ID")
	editCmd.Flags().Int64("parent", 0, "new parent task ID (0 clears)")
	editCmd.Flags().String("owner", "", "owner by ID, email or name")
	editCmd.Flags().StringArray("assignee", nil, "replace assignees (repeatable; 'none' clears)")
	editCmd.Flags().Bool("notify-email", false, "notify assignees by email")

	rootCmd.AddCommand(newCmd, editCmd, showCmd, deleteCmd, commentCmd, eventsCmd, usersCmd, meCmd)
	rootCmd.AddCommand(
		actionCommand("start", "Move a task from new to in progress", "start", false),
		actionCommand("finish", "Declare the task done as the current assignee", "finish", false),
		actionCommand("reject", "Withdraw all approvals and return the task to work", "reject", true),
		actionCommand("reopen", "Reopen a finished, accepted or discarded task", "reopen", false),
		actionCommand("discard", "Cancel a task with a reason", "discard", true),
	)
}
