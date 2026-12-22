package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type outputTestItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type outputSnakeCaseItem struct {
	ProductID string `json:"product_id"`
	CreatedAt string `json:"created_at"`
}

func TestPrintStructuredJSONIsIndented(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatJSON
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured([]outputTestItem{{ID: "a", Name: "alpha"}}))
	})

	assert.Contains(t, out, "\n  {\n", "JSON should be pretty-printed")
	assert.Contains(t, out, "\"id\": \"a\"")

	var got []outputTestItem
	require.NoError(t, json.Unmarshal([]byte(out), &got))
	assert.Equal(t, []outputTestItem{{ID: "a", Name: "alpha"}}, got)
}

func TestPrintStructuredYAML(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatYAML
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured([]outputTestItem{{ID: "a", Name: "alpha"}}))
	})

	var got []outputTestItem
	require.NoError(t, yaml.Unmarshal([]byte(out), &got))
	assert.Equal(t, []outputTestItem{{ID: "a", Name: "alpha"}}, got)
}

func TestPrintStructuredYAMLUsesJSONFieldNames(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatYAML
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured(outputSnakeCaseItem{ProductID: "p-1", CreatedAt: "today"}))
	})

	var got map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(out), &got))
	assert.Equal(t, "p-1", got["product_id"])
	assert.Equal(t, "today", got["created_at"])
	assert.NotContains(t, got, "productid")
	assert.NotContains(t, got, "createdat")
}

func TestPrintStructuredTableRendersColumns(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatTable
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured([]outputTestItem{{ID: "a", Name: "alpha"}, {ID: "b", Name: "beta"}}))
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"id", "name"}, strings.Fields(lines[0]))
	assert.Equal(t, []string{"a", "alpha"}, strings.Fields(lines[1]))
	assert.Equal(t, []string{"b", "beta"}, strings.Fields(lines[2]))
}

func TestPrintStructuredTableMapWithSlice(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatTable
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured(map[string]any{
			"items": []outputTestItem{{ID: "a", Name: "alpha"}},
			"total": 1,
		}))
	})

	assert.Contains(t, out, "id")
	assert.Contains(t, out, "alpha")
	assert.Contains(t, out, "total: 1")
}

func TestPrintStructuredTableSingleStruct(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatTable
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured(outputTestItem{ID: "a", Name: "alpha"}))
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 2)
	assert.Equal(t, []string{"id", "name"}, strings.Fields(lines[0]))
	assert.Equal(t, []string{"a", "alpha"}, strings.Fields(lines[1]))
}

func TestPrintStructuredTableMapWithoutSlice(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatTable
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured(map[string]any{"status": "ok", "count": 2}))
	})

	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"KEY", "VALUE"}, strings.Fields(lines[0]))
	assert.Contains(t, out, "status")
	assert.Contains(t, out, "ok")
}

func TestPrintStructuredTableScalar(t *testing.T) {
	old := outputFormat
	outputFormat = OutputFormatTable
	t.Cleanup(func() { outputFormat = old })

	out := captureStdout(t, func() {
		require.NoError(t, printStructured(42))
	})

	assert.Contains(t, out, "VALUE")
	assert.Contains(t, out, "42")
}

func TestPersistentPreRunAcceptsYAMLAndTable(t *testing.T) {
	for _, format := range []string{OutputFormatYAML, OutputFormatTable} {
		t.Run(format, func(t *testing.T) {
			old := outputFormat
			outputFormat = format
			viper.Set("accesskey", "key")
			viper.Set("secretkey", "secret")
			t.Cleanup(func() {
				outputFormat = old
				dciClient = nil
				viper.Reset()
			})

			err := rootCmd.PersistentPreRunE(rootCmd, nil)
			assert.NoError(t, err)
		})
	}
}

func TestPersistentPreRunRejectsUnknownOutputFormat(t *testing.T) {
	old := outputFormat
	outputFormat = "xml"
	t.Cleanup(func() { outputFormat = old })

	err := rootCmd.PersistentPreRunE(rootCmd, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `invalid output format "xml"`)
	assert.Contains(t, err.Error(), OutputFormatTable)
}
