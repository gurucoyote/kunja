package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const (
	annotationNoAuth   = "no_auth"
	annotationSkipRepl = "skip_repl"
)

var (
	Verbose    bool
	Username   string
	Password   string
	BaseUrl    string
	ShowAll    bool
	Insecure   bool
	TaskLimit  int
	ScriptMode bool
)

var lastExecutedCmd *cobra.Command

var rootCmd = &cobra.Command{
	Use:   "kronach",
	Short: "A CLI client for the kronach task tracker API",
	Long: `A CLI client for the kronach task tracker API.

Tasks follow the server lifecycle: new -> in progress -> done -> accepted.
Use start, finish, reject, reopen and discard to move a task; edit only changes
content. The calendar commands talk to the server's CalDAV bridge.`,
	PersistentPreRun: func(cmd *cobra.Command, args []string) {
		lastExecutedCmd = cmd
		if !commandRequiresAuth(cmd) {
			return
		}
		if configBaseURL() == "" || viper.GetString("token") == "" {
			fmt.Fprintln(os.Stderr, "No token found - please run `kronach login` first.")
			os.Exit(1)
		}
	},
	RunE: func(cmd *cobra.Command, args []string) error {
		return runList(cmd, args)
	},
}

func addListFlags(cmd *cobra.Command) {
	cmd.Flags().String("view", "", "task view: mine, today, open, all or recent")
	cmd.Flags().Int("project", 0, "only tasks in this project ID")
}

func runList(cmd *cobra.Command, args []string) error {
	c, err := currentTrackerClient()
	if err != nil {
		return err
	}
	params := map[string]string{}
	view, _ := cmd.Flags().GetString("view")
	switch {
	case view != "":
		params["view"] = view
	case ShowAll:
		params["view"] = "all"
	default:
		params["view"] = "open"
	}
	if projectID, _ := cmd.Flags().GetInt("project"); projectID > 0 {
		params["project"] = strconv.Itoa(projectID)
	}
	tasks, err := c.tasks(cmd.Context(), params)
	if err != nil {
		return err
	}
	if TaskLimit > 0 && len(tasks) > TaskLimit {
		tasks = tasks[:TaskLimit]
	}
	if Verbose {
		raw, err := json.MarshalIndent(tasks, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(raw))
		return nil
	}
	printTaskList(cmd, c, tasks)
	return nil
}

func commandRequiresAuth(cmd *cobra.Command) bool {
	if cmd == nil {
		return true
	}
	if cmd.Name() == "help" {
		return false
	}
	if helpFlagEnabled(cmd) {
		return false
	}
	if hasAnnotation(cmd, annotationNoAuth) {
		return false
	}
	return true
}

func helpFlagEnabled(cmd *cobra.Command) bool {
	if cmd == nil {
		return false
	}
	if flag := cmd.Flags().Lookup("help"); flag != nil && flag.Changed {
		return true
	}
	return false
}

func hasAnnotation(cmd *cobra.Command, key string) bool {
	if cmd == nil || cmd.Annotations == nil {
		return false
	}
	return cmd.Annotations[key] == "true"
}

func init() {
	cobra.OnInitialize(initConfig)
	rootCmd.PersistentFlags().BoolVarP(&Verbose, "verbose", "v", false, "verbose output")
	rootCmd.PersistentFlags().StringVarP(&Username, "username", "u", "", "email address for login")
	rootCmd.PersistentFlags().StringVarP(&Password, "password", "p", "", "password for login")
	rootCmd.PersistentFlags().StringVarP(&BaseUrl, "baseurl", "b", "", "base URL for the API")
	rootCmd.PersistentFlags().BoolVarP(&ShowAll, "all", "a", false, "show all tasks, including closed ones")
	rootCmd.PersistentFlags().BoolVar(&Insecure, "insecure", false, "skip TLS certificate verification (use only when you fully trust the endpoint)")
	rootCmd.PersistentFlags().IntVar(&TaskLimit, "limit", 0, "maximum number of tasks to fetch (0 = unlimited)")
	rootCmd.PersistentFlags().BoolVar(&ScriptMode, "script", false, "execute a single command and exit (skip REPL mode)")
	viper.BindPFlag("verbose", rootCmd.PersistentFlags().Lookup("verbose"))
	viper.BindPFlag("username", rootCmd.PersistentFlags().Lookup("username"))
	viper.BindPFlag("password", rootCmd.PersistentFlags().Lookup("password"))
	viper.BindPFlag("baseurl", rootCmd.PersistentFlags().Lookup("baseurl"))
	viper.BindPFlag("all", rootCmd.PersistentFlags().Lookup("all"))
	viper.BindPFlag("insecure", rootCmd.PersistentFlags().Lookup("insecure"))
	viper.BindPFlag("limit", rootCmd.PersistentFlags().Lookup("limit"))
	addListFlags(rootCmd)
}

func parseIDArg(arg string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(arg), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid ID %q: must be a positive number", arg)
	}
	return id, nil
}
