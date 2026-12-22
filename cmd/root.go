package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var Version = "dev"

var rootCmd = &cobra.Command{
	Use:   "dci",
	Short: "CLI and library for the Red Hat Distributed CI API",
	Long: `go-dci is a command-line tool for interacting with the Red Hat Distributed CI
(DCI) API. It supports full CRUD operations on topics, jobs, components,
component types, teams, users, remote CIs, products, files, and job states.

Configure credentials before first use:
  dci config set --accesskey <key> --secretkey <secret>

Credentials can also be provided via environment variables:
  GO_DCI_ACCESSKEY and GO_DCI_SECRETKEY`,
	Version: Version,
}

const (
	OutputFormatJSON   = "json"
	OutputFormatStdout = "stdout"
	OutputFormatYAML   = "yaml"
	OutputFormatTable  = "table"
)

var (
	configFile   string
	outputFormat string
	yesFlag      bool
	quietFlag    bool
	verboseFlag  bool
	dryRunFlag   bool
	dciClient    *lib.Client
	uuidRegex    = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
)

// printStatus prints a status message unless --quiet or JSON output is enabled.
// Accepts format string and args like fmt.Printf to avoid eager string formatting.
func printStatus(format string, args ...any) {
	if !quietFlag && !isMachineReadable() {
		// Callers are inconsistent about trailing newlines; guarantee exactly
		// one so totals never glue themselves to the next line or the prompt.
		if !strings.HasSuffix(format, "\n") {
			format += "\n"
		}
		fmt.Printf(format, args...)
	}
}

// validateResourceID validates that a resource ID is non-empty and matches the UUID format used by DCI.
// Returns an error if validation fails.
func validateResourceID(id, resourceType string) error {
	if id == "" {
		return fmt.Errorf("%s ID is required", resourceType)
	}
	// DCI uses UUIDs
	if !uuidRegex.MatchString(id) {
		return fmt.Errorf("invalid %s ID format (expected UUID): %s", resourceType, id)
	}
	return nil
}

func addListLimitFlag(cmd *cobra.Command) {
	cmd.Flags().Int("limit", 0, "Maximum records to return (must be positive; omitted means unlimited)")
}

func listLimit(cmd *cobra.Command) ([]int, error) {
	flag := cmd.Flags().Lookup("limit")
	if flag == nil || !cmd.Flags().Changed("limit") {
		return nil, nil
	}

	limit, err := cmd.Flags().GetInt("limit")
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		return nil, fmt.Errorf("--limit must be a positive integer")
	}
	return []int{limit}, nil
}

func addIfMatchFlag(cmd *cobra.Command) {
	cmd.Flags().String("if-match", "", "ETag from a prior read; rejects the change if the resource changed")
}

// ifMatchOptions returns the request options for --if-match, or nil when the
// flag is unset so the request carries no precondition.
func ifMatchOptions(cmd *cobra.Command) []lib.RequestOption {
	etag, err := cmd.Flags().GetString("if-match")
	if err != nil || etag == "" {
		return nil
	}
	return []lib.RequestOption{lib.WithIfMatch(etag)}
}

// confirmDeletion prompts the user to confirm a deletion operation.
// Returns true if the user confirms (or --yes flag is set), false otherwise.
// Skips prompt if output format is JSON (assumes automation).
func confirmDeletion(resourceType, resourceID string) (bool, error) {
	// Skip prompt in JSON mode (automation)
	if isMachineReadable() {
		return true, nil
	}

	// Skip prompt if --yes flag is set
	if yesFlag {
		return true, nil
	}

	// Interactive confirmation
	fmt.Printf("Are you sure you want to delete %s '%s'? (yes/no): ", resourceType, resourceID)
	reader := bufio.NewReader(os.Stdin)
	response, err := reader.ReadString('\n')
	if err != nil {
		return false, err
	}

	response = strings.ToLower(strings.TrimSpace(response))
	return response == "yes" || response == "y", nil
}

func readPassword(prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	password, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", fmt.Errorf("reading password: %w", err)
	}
	return string(password), nil
}

func getCredentials() (string, string, error) {
	accessKey := GetConfigValue("accesskey")
	secretKey := GetConfigValue("secretkey")

	if accessKey == "" || secretKey == "" {
		return "", "", fmt.Errorf(`DCI credentials not configured

To configure credentials, use one of:
  1. Config file:  go-dci config set --accesskey <key> --secretkey <secret>
  2. Environment:  export GO_DCI_ACCESSKEY=<key> GO_DCI_SECRETKEY=<secret>

Get credentials from: https://www.distributed-ci.io/`)
	}

	return accessKey, secretKey, nil
}

// exitFunc is os.Exit by default; tests replace it so Execute can be observed without exiting.
var exitFunc = os.Exit

// usageError marks command-line misuse (bad flags, unknown commands) so
// Execute can show usage for those without dumping it for runtime failures.
type usageError struct{ err error }

func (e *usageError) Error() string { return e.err.Error() }
func (e *usageError) Unwrap() error { return e.err }

func isUsageError(err error) bool {
	var ue *usageError
	if errors.As(err, &ue) {
		return true
	}
	// Cobra builds these errors itself, so they cannot be wrapped.
	msg := err.Error()
	return strings.HasPrefix(msg, "unknown command ") ||
		strings.HasPrefix(msg, "required flag(s) ")
}

// exitCoder lets a command choose its process exit code while still returning
// a normal error through Cobra.
type exitCoder interface {
	ExitCode() int
}

type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }
func (e *exitError) ExitCode() int { return e.code }

func Execute() {
	// Cobra's default prints the error and the full usage for every failure,
	// then returns the error, which this function would print again. Silence
	// both and emit a single error, adding usage only for CLI misuse.
	rootCmd.SilenceErrors = true
	rootCmd.SilenceUsage = true
	rootCmd.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return &usageError{err: err}
	})

	cmd, err := rootCmd.ExecuteC()
	if err == nil {
		return
	}

	fmt.Fprintf(os.Stderr, "Error: %v\n", err)
	if isUsageError(err) && cmd != nil {
		fmt.Fprint(os.Stderr, cmd.UsageString())
	}
	code := 1
	var ec exitCoder
	if errors.As(err, &ec) {
		code = ec.ExitCode()
	}
	exitFunc(code)
}

func init() {
	cobra.OnInitialize(initConfig)

	// Global flags
	rootCmd.PersistentFlags().BoolVarP(&yesFlag, "yes", "y", false, "Skip confirmation prompts")
	rootCmd.PersistentFlags().BoolVarP(&quietFlag, "quiet", "q", false, "Suppress non-essential output")
	rootCmd.PersistentFlags().BoolVarP(&verboseFlag, "verbose", "v", false, "Show verbose output (HTTP requests, timing)")
	rootCmd.PersistentFlags().BoolVar(&dryRunFlag, "dry-run", false, "Show what would happen without executing")
	rootCmd.PersistentFlags().StringVarP(&outputFormat, "output", "o", OutputFormatStdout, "Output format: stdout, json, yaml, or table (default stdout)")
	rootCmd.PersistentFlags().Duration("request-timeout", lib.DefaultRequestTimeout, "HTTP request timeout")
	rootCmd.PersistentFlags().Int("max-retries", lib.DefaultMaxRetries, "Maximum retry attempts for retryable requests")

	rootCmd.PersistentPreRunE = func(cmd *cobra.Command, args []string) error {
		if _, err := listLimit(cmd); err != nil {
			return err
		}

		switch outputFormat {
		case OutputFormatStdout, OutputFormatJSON, OutputFormatYAML, OutputFormatTable:
		default:
			return fmt.Errorf("invalid output format %q: must be one of %q, %q, %q, %q",
				outputFormat, OutputFormatStdout, OutputFormatJSON, OutputFormatYAML, OutputFormatTable)
		}

		isConfig, isDoctor := false, false
		for c := cmd; c != nil; c = c.Parent() {
			switch c.Name() {
			case "config":
				isConfig = true
			case "doctor":
				isDoctor = true
			}
		}
		if !isDoctor {
			if err := ensureConfigFile(); err != nil {
				fmt.Fprintf(os.Stderr, "Warning: %v\n", err)
			}
		}
		if isConfig || isDoctor {
			return nil
		}

		accessKey, secretKey, err := getCredentials()
		if err != nil {
			return err
		}
		lib.UserAgent = "go-dci/" + Version
		dciClient = lib.NewClient(accessKey, secretKey)
		dciClient.Verbose = verboseFlag
		return applyClientTuning(cmd, dciClient)
	}
}

// applyClientTuning validates --request-timeout/--max-retries and applies them
// to the client before the first request.
func applyClientTuning(cmd *cobra.Command, client *lib.Client) error {
	if cmd.Flags().Changed("request-timeout") {
		timeout, err := cmd.Flags().GetDuration("request-timeout")
		if err != nil {
			return err
		}
		if timeout <= 0 {
			return fmt.Errorf("--request-timeout must be greater than 0")
		}
		client.SetRequestTimeout(timeout)
	}

	if cmd.Flags().Changed("max-retries") {
		retries, err := cmd.Flags().GetInt("max-retries")
		if err != nil {
			return err
		}
		if retries < 0 {
			return fmt.Errorf("--max-retries must be zero or greater")
		}
		client.MaxRetries = retries
	}

	return nil
}

func initConfig() {
	viper.SetConfigType("yaml")
	viper.AutomaticEnv()
	viper.SetEnvPrefix("GO_DCI")

	configDir, err := os.UserConfigDir()
	if err != nil {
		configDir = "."
	}
	dciConfigDir := filepath.Join(configDir, "go-dci")
	configFile = filepath.Join(dciConfigDir, "config.yaml")

	legacyFile := ".go-dci-config.yaml"
	_, legacyErr := os.Stat(legacyFile)
	_, newErr := os.Stat(configFile)

	if legacyErr == nil && newErr != nil {
		fmt.Fprintf(os.Stderr, "Warning: using legacy config %s\n", legacyFile)
		fmt.Fprintf(os.Stderr, "  Migrate to: %s\n", configFile)
		configFile = legacyFile
	}

	viper.SetConfigFile(configFile)

	if _, err := os.Stat(configFile); err == nil {
		if err := viper.ReadInConfig(); err != nil {
			fmt.Fprintln(os.Stderr, "Error reading config file:", err)
		}
	}
}

// ensureConfigFile creates the config directory and an empty config file when
// they do not exist. It is called from PersistentPreRunE for commands that may
// need to write config; read-only diagnostics such as doctor skip it.
func ensureConfigFile() error {
	if _, err := os.Stat(configFile); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(configFile), 0700); err != nil {
		return fmt.Errorf("could not create config dir: %w", err)
	}
	if err := os.WriteFile(configFile, []byte("{}\n"), 0600); err != nil {
		return fmt.Errorf("could not create config file: %w", err)
	}
	return nil
}
