package cmd

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

const (
	doctorPass = "pass"
	doctorWarn = "warn"
	doctorFail = "fail"
)

var (
	doctorBaseURL    = lib.DCIURL
	doctorHTTPClient = &http.Client{Timeout: 10 * time.Second}
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type doctorReport struct {
	Checks []doctorCheck `json:"checks"`
	OK     bool          `json:"ok"`
}

type doctorFileConfig struct {
	AccessKey string `yaml:"accesskey"`
	SecretKey string `yaml:"secretkey"`
}

var doctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Diagnose configuration, credentials, network, and clock",
	Long: `Run read-only checks that explain first-run and authentication problems:
config file location and permissions, credential source (file vs environment),
network/TLS reachability, clock skew (DCI uses SigV4, which rejects skewed
clocks), and API authentication. Doctor never creates or modifies config.`,
	Example: `  dci doctor
  dci doctor -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		report := runDoctor(cmd.Context())

		if isMachineReadable() {
			if err := printStructured(report); err != nil {
				return err
			}
		} else {
			printDoctorReport(report)
		}

		if !report.OK {
			// The report already explains the failures; avoid Cobra's usage dump.
			rootCmd.SilenceErrors = true
			rootCmd.SilenceUsage = true
			return fmt.Errorf("doctor found problems")
		}
		return nil
	},
}

func printDoctorReport(report doctorReport) {
	for _, check := range report.Checks {
		fmt.Printf("[%s] %s", strings.ToUpper(check.Status), check.Name)
		if check.Detail != "" {
			fmt.Printf(": %s", check.Detail)
		}
		fmt.Println()
	}
	if report.OK {
		fmt.Println("All checks passed")
	}
}

func runDoctor(ctx context.Context) doctorReport {
	configPath := doctorConfigPath()
	fileCfg, checks := checkDoctorConfig(configPath)

	accessKey, secretKey, credChecks := checkDoctorCredentials(fileCfg)
	checks = append(checks, credChecks...)

	networkOK, serverDate, networkChecks := checkDoctorNetwork(ctx)
	checks = append(checks, networkChecks...)
	if networkOK {
		checks = append(checks, checkDoctorClock(serverDate))
	} else {
		checks = append(checks, doctorCheck{Name: "Clock", Status: doctorWarn, Detail: "skipped because the network check failed"})
	}

	if accessKey != "" && secretKey != "" {
		checks = append(checks, checkDoctorAuth(ctx, accessKey, secretKey))
	} else {
		checks = append(checks, doctorCheck{Name: "Authentication", Status: doctorFail, Detail: "skipped because credentials are missing"})
	}

	checks = append(checks, doctorCheck{Name: "Version", Status: doctorPass, Detail: "go-dci/" + Version})

	ok := true
	for _, check := range checks {
		if check.Status == doctorFail {
			ok = false
			break
		}
	}
	return doctorReport{Checks: checks, OK: ok}
}

func doctorConfigPath() string {
	if configFile != "" {
		return configFile
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = "."
	}
	return filepath.Join(dir, "go-dci", "config.yaml")
}

func checkDoctorConfig(path string) (doctorFileConfig, []doctorCheck) {
	var cfg doctorFileConfig
	var checks []doctorCheck

	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		checks = append(checks, doctorCheck{Name: "Config file", Status: doctorWarn, Detail: "not found at " + path})
	case err != nil:
		checks = append(checks, doctorCheck{Name: "Config file", Status: doctorFail, Detail: err.Error()})
	default:
		checks = append(checks, doctorCheck{Name: "Config file", Status: doctorPass, Detail: path})
		switch {
		case runtime.GOOS == "windows":
			checks = append(checks, doctorCheck{Name: "Config permissions", Status: doctorPass, Detail: "not checked on Windows"})
		case info.Mode().Perm() != 0600:
			checks = append(checks, doctorCheck{
				Name:   "Config permissions",
				Status: doctorWarn,
				Detail: fmt.Sprintf("mode is %04o, want 0600", info.Mode().Perm()),
			})
		default:
			checks = append(checks, doctorCheck{Name: "Config permissions", Status: doctorPass, Detail: "0600"})
		}

		// #nosec G304 -- path is the user's go-dci config file.
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			checks = append(checks, doctorCheck{Name: "Config YAML", Status: doctorFail, Detail: readErr.Error()})
		} else if unmarshalErr := yaml.Unmarshal(data, &cfg); unmarshalErr != nil {
			checks = append(checks, doctorCheck{Name: "Config YAML", Status: doctorFail, Detail: unmarshalErr.Error()})
		} else {
			checks = append(checks, doctorCheck{Name: "Config YAML", Status: doctorPass, Detail: "valid"})
		}
	}

	if _, err := os.Stat(".go-dci-config.yaml"); err == nil {
		checks = append(checks, doctorCheck{
			Name:   "Legacy config",
			Status: doctorWarn,
			Detail: "found .go-dci-config.yaml; migrate to " + path,
		})
	}

	return cfg, checks
}

func checkDoctorCredentials(fileCfg doctorFileConfig) (string, string, []doctorCheck) {
	accessKey, secretKey := fileCfg.AccessKey, fileCfg.SecretKey
	envAccess, envSecret := os.Getenv("GO_DCI_ACCESSKEY"), os.Getenv("GO_DCI_SECRETKEY")
	source := "config file"

	var checks []doctorCheck
	if (envAccess != "" && fileCfg.AccessKey != "") || (envSecret != "" && fileCfg.SecretKey != "") {
		checks = append(checks, doctorCheck{
			Name:   "Credential source",
			Status: doctorWarn,
			Detail: "environment variables override the config file",
		})
	}
	if envAccess != "" {
		accessKey = envAccess
		source = "environment"
	}
	if envSecret != "" {
		secretKey = envSecret
		source = "environment"
	}

	if accessKey == "" || secretKey == "" {
		checks = append(checks, doctorCheck{
			Name:   "Credentials",
			Status: doctorFail,
			Detail: "set GO_DCI_ACCESSKEY/GO_DCI_SECRETKEY or run: dci config set --accesskey <key> --secretkey <secret>",
		})
		return "", "", checks
	}

	checks = append(checks, doctorCheck{
		Name:   "Credentials",
		Status: doctorPass,
		Detail: fmt.Sprintf("%s (access %s, secret %s)", source, maskCredential(accessKey), maskCredential(secretKey)),
	})
	return accessKey, secretKey, checks
}

func checkDoctorNetwork(ctx context.Context) (bool, time.Time, []doctorCheck) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, doctorBaseURL, nil)
	if err != nil {
		return false, time.Time{}, []doctorCheck{{Name: "Network", Status: doctorFail, Detail: err.Error()}}
	}

	resp, err := doctorHTTPClient.Do(req)
	if err != nil {
		return false, time.Time{}, []doctorCheck{{Name: "Network", Status: doctorFail, Detail: err.Error()}}
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))

	var serverDate time.Time
	if date := resp.Header.Get("Date"); date != "" {
		if parsed, parseErr := http.ParseTime(date); parseErr == nil {
			serverDate = parsed
		}
	}

	detail := fmt.Sprintf("%s reachable (%s)", doctorBaseURL, resp.Status)
	if proxy := doctorProxyFromEnv(); proxy != "" {
		detail += "; proxy " + proxy
	}
	return true, serverDate, []doctorCheck{{Name: "Network", Status: doctorPass, Detail: detail}}
}

func doctorProxyFromEnv() string {
	for _, key := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		value := os.Getenv(key)
		if value == "" {
			continue
		}
		if parsed, err := url.Parse(value); err == nil {
			return parsed.Redacted()
		}
		return "configured"
	}
	return ""
}

func checkDoctorClock(serverDate time.Time) doctorCheck {
	if serverDate.IsZero() {
		return doctorCheck{Name: "Clock", Status: doctorWarn, Detail: "server did not return a Date header"}
	}

	skew := time.Since(serverDate)
	if skew < 0 {
		skew = -skew
	}
	skew = skew.Round(time.Second)

	switch {
	case skew > 5*time.Minute:
		return doctorCheck{Name: "Clock", Status: doctorFail, Detail: fmt.Sprintf("clock is %s off server time; SigV4 allows 5m", skew)}
	case skew > time.Minute:
		return doctorCheck{Name: "Clock", Status: doctorWarn, Detail: fmt.Sprintf("clock is %s off server time", skew)}
	default:
		return doctorCheck{Name: "Clock", Status: doctorPass, Detail: "within 1m of server time"}
	}
}

func checkDoctorAuth(ctx context.Context, accessKey, secretKey string) doctorCheck {
	client := lib.NewClient(accessKey, secretKey)
	client.BaseURL = doctorBaseURL
	client.SetRequestTimeout(10 * time.Second)

	identity, err := client.GetIdentity(ctx)
	if err != nil {
		return doctorCheck{Name: "Authentication", Status: doctorFail, Detail: strings.SplitN(err.Error(), "\n", 2)[0]}
	}

	name := identity.Identity.Name
	if name == "" {
		name = identity.Identity.ID
	}
	detail := "authenticated as " + name
	if identity.Identity.Type != "" {
		detail += " (" + identity.Identity.Type + ")"
	}
	return doctorCheck{
		Name:   "Authentication",
		Status: doctorPass,
		Detail: detail,
	}
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
