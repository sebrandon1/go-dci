package cmd

import (
	"fmt"
	"os"

	"github.com/sebrandon1/go-toolbox/cliout"
	"github.com/spf13/cobra"
)

// Variables for file command flags
var (
	getFileIDFlag     string
	getFileOutputPath string
	deleteFileIDFlag  string
)

var getFileCmd = &cobra.Command{
	Use:   "file",
	Short: "Download a file by ID",
	Long: `Download a file from DCI by its UUID. Without --output-path the command prints
file metadata (ID, content type, size). Use --output-path to write the content
to disk.`,
	Example: `  # Print file metadata
  dci file --id <file-uuid>

  # Save file to disk
  dci file --id <file-uuid> --output-path /tmp/results.xml

  # Metadata as JSON
  dci file --id <file-uuid> -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(getFileIDFlag, "file"); err != nil {
			return err
		}

		printStatus("Downloading file with ID: %s\n", getFileIDFlag)

		content, contentType, err := dciClient.GetFile(cmd.Context(), getFileIDFlag)
		if err != nil {
			return fmt.Errorf("failed to get file: %w", err)
		}

		if getFileOutputPath != "" {
			if err := os.WriteFile(getFileOutputPath, content, 0600); err != nil {
				return fmt.Errorf("failed to write file: %w", err)
			}
			fmt.Printf("File saved to: %s\n", getFileOutputPath)
		} else if outputFormat == OutputFormatJSON {
			result := map[string]any{
				"id":           getFileIDFlag,
				"content_type": contentType,
				"size":         len(content),
			}
			_ = cliout.PrintJSONCompact(os.Stdout, result)
		} else {
			fmt.Printf("File ID:       %s\n", getFileIDFlag)
			fmt.Printf("Content-Type:  %s\n", contentType)
			fmt.Printf("Size:          %d bytes\n", len(content))
			fmt.Println("Use --output-path <path> to save the file content")
		}

		return nil
	},
}

var deleteFileCmd = &cobra.Command{
	Use:   "delete-file",
	Short: "Delete a file from DCI",
	Long: `Permanently delete a DCI file by its UUID. Prompts for confirmation
unless --yes is set or output is JSON (automation mode).`,
	Example: `  dci delete-file --id <file-uuid>
  dci delete-file --id <file-uuid> --yes`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(deleteFileIDFlag, "file"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would delete file: id=%s\n", deleteFileIDFlag)
			return nil
		}

		// Confirm deletion
		confirmed, err := confirmDeletion("file", deleteFileIDFlag)
		if err != nil {
			return err
		}
		if !confirmed {
			printStatus("Deletion canceled")
			return nil
		}

		printStatus("Deleting file: %s\n", deleteFileIDFlag)

		err = dciClient.DeleteFile(cmd.Context(), deleteFileIDFlag, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to delete file: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			result := map[string]string{"status": "deleted", "id": deleteFileIDFlag}
			_ = cliout.PrintJSONCompact(os.Stdout, result)
		} else {
			printStatus("File deleted successfully!")
		}

		return nil
	},
}

func init() {
	rootCmd.AddCommand(getFileCmd)
	rootCmd.AddCommand(deleteFileCmd)

	// get file flags
	getFileCmd.PersistentFlags().StringVar(&getFileIDFlag, "id", "", "File ID")
	_ = getFileCmd.MarkPersistentFlagRequired("id")
	getFileCmd.PersistentFlags().StringVar(&getFileOutputPath, "output-path", "", "Path to save the file content")

	// delete file flags
	deleteFileCmd.PersistentFlags().StringVar(&deleteFileIDFlag, "id", "", "File ID to delete")
	_ = deleteFileCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(deleteFileCmd)
}
