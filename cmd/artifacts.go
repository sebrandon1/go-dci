package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/sebrandon1/go-dci/lib"
)

type downloadSummary struct {
	Directory  string `json:"directory"`
	Total      int    `json:"total"`
	Downloaded int    `json:"downloaded"`
	Skipped    int    `json:"skipped"`
	Failed     int    `json:"failed"`
	DryRun     bool   `json:"dry_run,omitempty"`
}

// safeArtifactName turns a DCI file name into a single path-safe component.
// DCI names often contain slashes (for example "skipped/TASK [Monitor ...]"),
// so separators and control characters are replaced before joining the name to
// the destination directory.
func safeArtifactName(name, fileID string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	name = strings.NewReplacer("/", "_", "\\", "_").Replace(name)
	if name == "" || name == "." || name == ".." {
		name = "file"
		if fileID != "" {
			name += "-" + fileID
		}
	}
	if len(name) > 200 {
		name = name[:200]
	}
	return name
}

// uniqueArtifactName appends a short file-ID suffix when two files sanitize to
// the same name, so one download never overwrites another.
func uniqueArtifactName(name, fileID string, used map[string]bool) string {
	candidate := name
	if used[candidate] {
		ext := filepath.Ext(name)
		base := strings.TrimSuffix(name, ext)
		shortID := fileID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		candidate = base + "-" + shortID + ext
		for i := 2; used[candidate]; i++ {
			candidate = fmt.Sprintf("%s-%s-%d%s", base, shortID, i, ext)
		}
	}
	used[candidate] = true
	return candidate
}

func downloadJobFiles(ctx context.Context, response *lib.FilesResponse, dir string, overwrite, dryRun bool) (downloadSummary, error) {
	summary := downloadSummary{
		Directory: dir,
		Total:     len(response.Files),
		DryRun:    dryRun,
	}

	if err := os.MkdirAll(dir, 0700); err != nil {
		return summary, fmt.Errorf("failed to create download directory: %w", err)
	}

	used := make(map[string]bool, len(response.Files))
	for _, file := range response.Files {
		name := uniqueArtifactName(safeArtifactName(file.Name, file.ID), file.ID, used)
		destination := filepath.Join(dir, name)

		if !overwrite {
			if _, err := os.Stat(destination); err == nil {
				summary.Skipped++
				continue
			}
		}

		if dryRun {
			summary.Downloaded++
			continue
		}

		if err := downloadFileAtomic(ctx, file.ID, destination); err != nil {
			summary.Failed++
			printStatus("Failed to download %s: %v\n", name, err)
			continue
		}
		summary.Downloaded++
		printStatus("Saved %s\n", name)
	}

	if summary.Failed > 0 {
		return summary, fmt.Errorf("%d file(s) failed to download", summary.Failed)
	}
	return summary, nil
}
