package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupDoctorTest(t *testing.T, date time.Time, identityStatus int) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !date.IsZero() {
			w.Header().Set("Date", date.UTC().Format(http.TimeFormat))
		}
		if r.URL.Path == "/api/v1/identity" {
			w.WriteHeader(identityStatus)
			if identityStatus == http.StatusOK {
				_ = json.NewEncoder(w).Encode(lib.IdentityResponse{Identity: lib.Identity{ID: "id-1", Name: "alice", Type: "user"}})
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	oldBaseURL, oldClient := doctorBaseURL, doctorHTTPClient
	doctorBaseURL = server.URL + "/api/v1"
	doctorHTTPClient = server.Client()
	t.Cleanup(func() {
		doctorBaseURL, doctorHTTPClient = oldBaseURL, oldClient
		server.Close()
	})
	return server
}

func writeDoctorConfig(t *testing.T, contents string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(contents), mode))
	oldConfigFile := configFile
	configFile = path
	t.Cleanup(func() { configFile = oldConfigFile })
	return path
}

func findDoctorCheck(report doctorReport, name string) doctorCheck {
	for _, check := range report.Checks {
		if check.Name == name {
			return check
		}
	}
	return doctorCheck{}
}

func TestRunDoctorMissingConfigAndCredentials(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "", 0600)
	setupDoctorTest(t, time.Now(), http.StatusOK)

	report := runDoctor(context.Background())

	assert.False(t, report.OK)
	assert.Equal(t, doctorFail, findDoctorCheck(report, "Credentials").Status)
	assert.Equal(t, doctorPass, findDoctorCheck(report, "Network").Status)
}

func TestRunDoctorMissingConfigFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	oldConfigFile := configFile
	configFile = filepath.Join(t.TempDir(), "missing.yaml")
	t.Cleanup(func() { configFile = oldConfigFile })
	setupDoctorTest(t, time.Now(), http.StatusOK)

	report := runDoctor(context.Background())

	assert.False(t, report.OK)
	assert.Equal(t, doctorWarn, findDoctorCheck(report, "Config file").Status)
	assert.Equal(t, doctorFail, findDoctorCheck(report, "Credentials").Status)
}

func TestRunDoctorInvalidYAML(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "not: [valid", 0600)
	setupDoctorTest(t, time.Now(), http.StatusOK)

	report := runDoctor(context.Background())

	assert.Equal(t, doctorFail, findDoctorCheck(report, "Config YAML").Status)
}

func TestRunDoctorAuthFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)
	setupDoctorTest(t, time.Now(), http.StatusUnauthorized)

	report := runDoctor(context.Background())

	assert.False(t, report.OK)
	assert.Equal(t, doctorFail, findDoctorCheck(report, "Authentication").Status)
}

func TestRunDoctorNetworkFailure(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)

	server := setupDoctorTest(t, time.Now(), http.StatusOK)
	server.Close()

	report := runDoctor(context.Background())

	assert.False(t, report.OK)
	assert.Equal(t, doctorFail, findDoctorCheck(report, "Network").Status)
	assert.Equal(t, doctorWarn, findDoctorCheck(report, "Clock").Status)
}

func TestRunDoctorValidConfig(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)
	setupDoctorTest(t, time.Now(), http.StatusOK)

	report := runDoctor(context.Background())

	assert.True(t, report.OK)
	assert.Equal(t, doctorPass, findDoctorCheck(report, "Authentication").Status)
	assert.Contains(t, findDoctorCheck(report, "Authentication").Detail, "alice")
}

func TestRunDoctorEnvironmentOverridesFile(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "envkey")
	t.Setenv("GO_DCI_SECRETKEY", "envsecret")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)
	setupDoctorTest(t, time.Now(), http.StatusOK)

	report := runDoctor(context.Background())

	assert.Equal(t, doctorWarn, findDoctorCheck(report, "Credential source").Status)
	assert.Equal(t, doctorPass, findDoctorCheck(report, "Authentication").Status)
}

func TestRunDoctorClockSkew(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)
	setupDoctorTest(t, time.Now().Add(-10*time.Minute), http.StatusOK)

	report := runDoctor(context.Background())

	assert.False(t, report.OK)
	assert.Equal(t, doctorFail, findDoctorCheck(report, "Clock").Status)
}

func TestCheckDoctorClock(t *testing.T) {
	assert.Equal(t, doctorWarn, checkDoctorClock(time.Time{}).Status)
	assert.Equal(t, doctorPass, checkDoctorClock(time.Now()).Status)
	assert.Equal(t, doctorWarn, checkDoctorClock(time.Now().Add(-2*time.Minute)).Status)
	assert.Equal(t, doctorFail, checkDoctorClock(time.Now().Add(-10*time.Minute)).Status)
	assert.Equal(t, doctorFail, checkDoctorClock(time.Now().Add(10*time.Minute)).Status)
}

func TestPrintDoctorReport(t *testing.T) {
	report := doctorReport{
		Checks: []doctorCheck{
			{Name: "Config file", Status: doctorPass, Detail: "/tmp/config.yaml"},
			{Name: "Credentials", Status: doctorFail},
		},
		OK: false,
	}

	out := captureStdout(t, func() { printDoctorReport(report) })

	assert.Contains(t, out, "[PASS] Config file: /tmp/config.yaml")
	assert.Contains(t, out, "[FAIL] Credentials")
}

func TestDoctorCmdJSONOutput(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("GO_DCI_ACCESSKEY", "")
	t.Setenv("GO_DCI_SECRETKEY", "")
	writeDoctorConfig(t, "accesskey: filekey\nsecretkey: filesecret\n", 0600)
	setupDoctorTest(t, time.Now(), http.StatusOK)

	outputFormat = OutputFormatJSON
	t.Cleanup(func() { outputFormat = OutputFormatStdout })

	stdout, _ := captureOutput(t, func() {
		assert.NoError(t, runCommand(doctorCmd))
	})

	var report doctorReport
	require.NoError(t, json.Unmarshal([]byte(stdout), &report))
	assert.True(t, report.OK)
	assert.NotEmpty(t, report.Checks)
}

func TestDoctorDoesNotCreateConfig(t *testing.T) {
	isolateUserConfig(t)
	viper.Reset()
	t.Cleanup(viper.Reset)

	oldConfigFile := configFile
	t.Cleanup(func() { configFile = oldConfigFile })

	initConfig()
	require.NoError(t, rootCmd.PersistentPreRunE(doctorCmd, nil))

	_, err := os.Stat(configFile)
	assert.True(t, os.IsNotExist(err), "doctor must not create the config file")
}
