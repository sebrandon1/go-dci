package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSafeArtifactName(t *testing.T) {
	tests := []struct {
		name string
		want string
	}{
		{name: "skipped/TASK [Monitor]", want: "skipped_TASK [Monitor]"},
		{name: `..\evil`, want: ".._evil"},
		{name: "../evil", want: ".._evil"},
		{name: "..", want: "file-file-1"},
		{name: "", want: "file-file-1"},
		{name: "  multiple   spaces  ", want: "multiple spaces"},
		{name: "control\x00name", want: "controlname"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, safeArtifactName(tt.name, "file-1"))
		})
	}
}

func TestSafeArtifactNameLongAndEmptyID(t *testing.T) {
	long := strings.Repeat("a", 250)
	assert.Len(t, safeArtifactName(long, ""), 200)
	assert.Equal(t, "file", safeArtifactName("", ""))
	assert.Equal(t, "dup-", uniqueArtifactName("dup", "", map[string]bool{"dup": true}))
}

func TestUniqueArtifactName(t *testing.T) {
	used := map[string]bool{}
	assert.Equal(t, "dup", uniqueArtifactName("dup", "file-1", used))
	assert.Equal(t, "dup-file-2", uniqueArtifactName("dup", "file-2", used))
	assert.Equal(t, "dup-file-2-2", uniqueArtifactName("dup", "file-2", used))
}

func artifactTestClient(t *testing.T, failID string) {
	t.Helper()
	newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/files"):
			_ = json.NewEncoder(w).Encode(lib.FilesResponse{Files: []lib.File{
				{ID: "file-1", Name: "skipped/TASK [Monitor]"},
				{ID: "file-2", Name: "../evil"},
				{ID: "file-3", Name: "dup"},
				{ID: "file-4", Name: "dup"},
			}})
		case strings.Contains(r.URL.Path, "/files/"+failID+"/content"):
			w.WriteHeader(http.StatusInternalServerError)
		case strings.Contains(r.URL.Path, "/files/file-1/content"):
			_, _ = w.Write([]byte("content-file-1"))
		case strings.Contains(r.URL.Path, "/files/file-2/content"):
			_, _ = w.Write([]byte("content-file-2"))
		case strings.Contains(r.URL.Path, "/files/file-3/content"):
			_, _ = w.Write([]byte("content-file-3"))
		case strings.Contains(r.URL.Path, "/files/file-4/content"):
			_, _ = w.Write([]byte("content-file-4"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
}

func artifactResponse() *lib.FilesResponse {
	return &lib.FilesResponse{Files: []lib.File{
		{ID: "file-1", Name: "skipped/TASK [Monitor]"},
		{ID: "file-2", Name: "../evil"},
		{ID: "file-3", Name: "dup"},
		{ID: "file-4", Name: "dup"},
	}}
}

func readArtifact(t *testing.T, dir, name string) string {
	t.Helper()
	// #nosec G304 -- name is sanitized by safeArtifactName and dir is t.TempDir.
	content, err := os.ReadFile(filepath.Join(dir, name))
	require.NoError(t, err)
	return string(content)
}

func TestDownloadJobFiles(t *testing.T) {
	artifactTestClient(t, "")
	dir := t.TempDir()

	summary, err := downloadJobFiles(context.Background(), artifactResponse(), dir, false, false)
	require.NoError(t, err)
	assert.Equal(t, 4, summary.Downloaded)
	assert.Equal(t, "content-file-1", readArtifact(t, dir, "skipped_TASK [Monitor]"))
	assert.Equal(t, "content-file-2", readArtifact(t, dir, ".._evil"))
	assert.Equal(t, "content-file-3", readArtifact(t, dir, "dup"))
	assert.Equal(t, "content-file-4", readArtifact(t, dir, "dup-file-4"))
}

func TestDownloadJobFilesSkipsExisting(t *testing.T) {
	artifactTestClient(t, "")
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "dup"), []byte("original"), 0600))

	summary, err := downloadJobFiles(context.Background(), artifactResponse(), dir, false, false)
	require.NoError(t, err)
	assert.Equal(t, 1, summary.Skipped)
	assert.Equal(t, "original", readArtifact(t, dir, "dup"))
	assert.Equal(t, "content-file-4", readArtifact(t, dir, "dup-file-4"))
}

func TestDownloadJobFilesFailureContinues(t *testing.T) {
	artifactTestClient(t, "file-2")
	dir := t.TempDir()

	summary, err := downloadJobFiles(context.Background(), artifactResponse(), dir, false, false)
	assert.ErrorContains(t, err, "1 file(s) failed")
	assert.Equal(t, 1, summary.Failed)
	assert.Equal(t, "content-file-1", readArtifact(t, dir, "skipped_TASK [Monitor]"))

	entries, readDirErr := os.ReadDir(dir)
	require.NoError(t, readDirErr)
	for _, entry := range entries {
		assert.NotContains(t, entry.Name(), ".tmp-", "failed download must not leave temp files")
	}
}

func TestDownloadJobFilesDryRun(t *testing.T) {
	artifactTestClient(t, "")
	dir := t.TempDir()

	summary, err := downloadJobFiles(context.Background(), artifactResponse(), dir, false, true)
	require.NoError(t, err)
	assert.Equal(t, 4, summary.Downloaded)
	assert.True(t, summary.DryRun)

	entries, readDirErr := os.ReadDir(dir)
	require.NoError(t, readDirErr)
	assert.Empty(t, entries)
}

func TestJobFilesCmd_DownloadDirJSONSummary(t *testing.T) {
	artifactTestClient(t, "")
	dir := t.TempDir()

	jobFilesIDFlag = "550e8400-e29b-41d4-a716-446655440000"
	jobFilesDownloadDir = dir
	outputFormat = OutputFormatJSON
	t.Cleanup(func() { jobFilesIDFlag = "" })

	stdout, _ := captureOutput(t, func() {
		assert.NoError(t, runCommand(getJobFilesCmd))
	})

	var summary downloadSummary
	require.NoError(t, json.Unmarshal([]byte(stdout), &summary))
	assert.Equal(t, 4, summary.Total)
	assert.Equal(t, 4, summary.Downloaded)
	assert.Equal(t, dir, summary.Directory)
}
