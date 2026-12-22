package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/spf13/cobra"
)

// Variables for job command flags
var (
	getJobIDFlag        string
	updateJobIDFlag     string
	updateJobComment    string
	updateJobTags       string
	deleteJobIDFlag     string
	scheduleJobTopicID  string
	jobFilesIDFlag      string
	jobFilesDownloadDir string
	jobFilesOverwrite   bool
	waitFlag            bool
	waitInterval        time.Duration
	waitTimeout         time.Duration
)

var getJobCmd = &cobra.Command{
	Use:   "job",
	Short: "Get a specific job by ID, optionally waiting for completion",
	Long: `Retrieve detailed information about a single DCI job by its UUID.

Use --wait to poll until the job reaches a terminal state (success, failure,
killed, or error). The exit code is 0 on success, 2 on a non-success terminal
state, and 1 on timeout or other errors.`,
	Example: `  dci job --id <job-uuid>
  dci job --id <job-uuid> -o json
  dci job --id <job-uuid> --wait --interval 10s --timeout 45m`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(getJobIDFlag, "job"); err != nil {
			return err
		}

		var response *lib.JobResponse
		var err error
		if waitFlag {
			if waitInterval <= 0 {
				return fmt.Errorf("--interval must be greater than 0")
			}
			if waitTimeout <= 0 {
				return fmt.Errorf("--timeout must be greater than 0")
			}
			// A non-success terminal state is a normal outcome; avoid Cobra's
			// usage dump and let Execute map the exit code.
			rootCmd.SilenceErrors = true
			rootCmd.SilenceUsage = true
			response, err = waitForJob(cmd.Context(), getJobIDFlag, waitInterval, waitTimeout)
		} else {
			printStatus("Getting job with ID: %s\n", getJobIDFlag)
			response, err = dciClient.GetJob(cmd.Context(), getJobIDFlag)
		}

		if err != nil {
			var ec exitCoder
			if errors.As(err, &ec) && ec.ExitCode() == 2 && response != nil {
				if isMachineReadable() {
					_ = printJobJSON(response)
				} else {
					printJobStdout(response)
				}
			}
			if waitFlag {
				return err
			}
			return fmt.Errorf("failed to get job: %w", err)
		}

		if isMachineReadable() {
			return printJobJSON(response)
		}

		printJobStdout(response)

		return nil
	},
}

func isTerminalJobStatus(status string) bool {
	switch status {
	case "success", "failure", "killed", "error":
		return true
	default:
		return false
	}
}

func waitForJob(ctx context.Context, jobID string, interval, timeout time.Duration) (*lib.JobResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var last *lib.JobResponse
	lastStatus := ""
	for {
		response, err := dciClient.GetJob(ctx, jobID)
		if err != nil {
			return last, waitContextError(ctx, jobID, timeout, err)
		}
		last = response

		status := response.Job.Status
		if status != lastStatus {
			printStatus("status: %s\n", status)
			lastStatus = status
		}

		if isTerminalJobStatus(status) {
			if status == "success" {
				return response, nil
			}
			return response, &exitError{
				code: 2,
				err:  fmt.Errorf("job %s finished with status %s", jobID, status),
			}
		}

		select {
		case <-ctx.Done():
			return last, waitContextError(ctx, jobID, timeout, ctx.Err())
		case <-time.After(interval):
		}
	}
}

func waitContextError(ctx context.Context, jobID string, timeout time.Duration, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("timed out waiting for job %s after %s", jobID, timeout)
	}
	return err
}

var updateJobCmd = &cobra.Command{
	Use:   "update-job",
	Short: "Update an existing job in DCI",
	Long:  `Update a DCI job's comment and/or tags by its UUID.`,
	Example: `  dci update-job --id <job-uuid> --comment "nightly run"
  dci update-job --id <job-uuid> --tags "ocp,certsuite,4.17"
  dci update-job --id <job-uuid> --comment "retry" --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(updateJobIDFlag, "job"); err != nil {
			return err
		}

		updates := lib.UpdateJobRequest{}
		if updateJobComment != "" {
			updates.Comment = updateJobComment
		}
		if updateJobTags != "" {
			tags := strings.Split(updateJobTags, ",")
			for i := range tags {
				tags[i] = strings.TrimSpace(tags[i])
			}
			updates.Tags = tags
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would update job: id=%s, comment=%q, tags=%v\n", updateJobIDFlag, updateJobComment, updates.Tags)
			return nil
		}

		printStatus("Updating job: %s\n", updateJobIDFlag)

		response, err := dciClient.UpdateJob(cmd.Context(), updateJobIDFlag, updates, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to update job: %w", err)
		}

		if isMachineReadable() {
			return printJobJSON(response)
		}

		printStatus("Job updated successfully!")
		printJobStdout(response)

		return nil
	},
}

var deleteJobCmd = &cobra.Command{
	Use:   "delete-job",
	Short: "Delete a job from DCI",
	Long: `Permanently delete a DCI job by its UUID. Prompts for confirmation
unless --yes is set or output is JSON (automation mode).`,
	Example: `  dci delete-job --id <job-uuid>
  dci delete-job --id <job-uuid> --yes
  dci delete-job --id <job-uuid> --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(deleteJobIDFlag, "job"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would delete job: id=%s\n", deleteJobIDFlag)
			return nil
		}

		// Confirm deletion
		confirmed, err := confirmDeletion("job", deleteJobIDFlag)
		if err != nil {
			return err
		}
		if !confirmed {
			printStatus("Deletion canceled")
			return nil
		}

		printStatus("Deleting job: %s\n", deleteJobIDFlag)

		err = dciClient.DeleteJob(cmd.Context(), deleteJobIDFlag, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to delete job: %w", err)
		}

		if isMachineReadable() {
			result := map[string]string{"status": "deleted", "id": deleteJobIDFlag}
			_ = printStructured(result)
		} else {
			printStatus("Job deleted successfully!")
		}

		return nil
	},
}

var scheduleJobCmd = &cobra.Command{
	Use:   "schedule-job",
	Short: "Schedule a job with auto-selected components",
	Long: `Schedule a new DCI job for a topic. DCI automatically selects the latest
available components for the topic. Use create-job to specify component IDs
explicitly.`,
	Example: `  dci schedule-job --topic-id <topic-uuid>
  dci schedule-job --topic-id <topic-uuid> -o json
  dci schedule-job --topic-id <topic-uuid> --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(scheduleJobTopicID, "topic"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would schedule job: topic-id=%s\n", scheduleJobTopicID)
			return nil
		}

		printStatus("Scheduling job for topic: %s\n", scheduleJobTopicID)

		response, err := dciClient.ScheduleJob(cmd.Context(), scheduleJobTopicID)
		if err != nil {
			return fmt.Errorf("failed to schedule job: %w", err)
		}

		if isMachineReadable() {
			return printCreateJobJSON(response)
		}

		printStatus("Job scheduled successfully!")
		printCreateJobStdout(response)

		return nil
	},
}

var getJobFilesCmd = &cobra.Command{
	Use:   "job-files",
	Short: "Get all files for a specific job",
	Long: `List all files (e.g., test results, logs) attached to a DCI job by its UUID.

Use --download-dir to fetch every file into a local directory. File names are
sanitized to stay inside that directory, and existing files are skipped unless
--overwrite is set.`,
	Example: `  dci job-files --id <job-uuid>
  dci job-files --id <job-uuid> -o json | jq '.files[].name'

  # Download all artifacts for a job
  dci job-files --id <job-uuid> --download-dir ./artifacts

  # Preview downloads without writing files
  dci job-files --id <job-uuid> --download-dir ./artifacts --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(jobFilesIDFlag, "job"); err != nil {
			return err
		}
		if jobFilesOverwrite && jobFilesDownloadDir == "" {
			return fmt.Errorf("--overwrite requires --download-dir")
		}

		printStatus("Getting files for job ID: %s\n", jobFilesIDFlag)

		response, err := dciClient.GetJobFiles(cmd.Context(), jobFilesIDFlag)
		if err != nil {
			return fmt.Errorf("failed to get job files: %w", err)
		}

		if jobFilesDownloadDir != "" {
			summary, downloadErr := downloadJobFiles(cmd.Context(), response, jobFilesDownloadDir, jobFilesOverwrite, dryRunFlag)
			if isMachineReadable() {
				if err := printStructured(summary); err != nil {
					return err
				}
			} else if dryRunFlag {
				printStatus("[DRY RUN] Would download %d of %d files to %s (%d already exist)\n",
					summary.Downloaded, summary.Total, summary.Directory, summary.Skipped)
			} else {
				printStatus("Downloaded %d/%d files to %s (%d skipped, %d failed)\n",
					summary.Downloaded, summary.Total, summary.Directory, summary.Skipped, summary.Failed)
			}
			return downloadErr
		}

		if isMachineReadable() {
			return printFilesJSON(response)
		}

		printFilesStdout(response)

		return nil
	},
}

func printJobStdout(response *lib.JobResponse) {
	fmt.Println("---")
	fmt.Printf("ID:           %s\n", response.Job.ID)
	fmt.Printf("Name:         %s\n", response.Job.Name)
	fmt.Printf("Status:       %s\n", response.Job.Status)
	fmt.Printf("State:        %s\n", response.Job.State)
	fmt.Printf("Topic ID:     %s\n", response.Job.TopicID)
	fmt.Printf("RemoteCI ID:  %s\n", response.Job.RemoteciID)
	fmt.Printf("Team ID:      %s\n", response.Job.TeamID)
	if response.Job.Comment != "" {
		fmt.Printf("Comment:      %s\n", response.Job.Comment)
	}
	if len(response.Job.Tags) > 0 {
		fmt.Printf("Tags:         %s\n", strings.Join(response.Job.Tags, ", "))
	}
	fmt.Printf("Duration:     %d seconds\n", response.Job.Duration)
	fmt.Printf("Created:      %s\n", response.Job.CreatedAt)
	fmt.Printf("Updated:      %s\n", response.Job.UpdatedAt)
}

func printJobJSON(response *lib.JobResponse) error {
	lib.RedactJob(&response.Job)
	return printStructured(response)
}

func printFilesStdout(response *lib.FilesResponse) {
	if len(response.Files) == 0 {
		fmt.Println("No files found.")
		return
	}
	fmt.Println("---")
	for _, file := range response.Files {
		fmt.Printf("ID: %s | Name: %s | MIME: %s | Size: %d bytes\n",
			file.ID, file.Name, file.Mime, file.Size)
	}
	fmt.Printf("Total Files: %d\n", len(response.Files))
}

func printFilesJSON(response *lib.FilesResponse) error {
	return printStructured(response)
}

func init() {
	rootCmd.AddCommand(getJobCmd)
	rootCmd.AddCommand(updateJobCmd)
	rootCmd.AddCommand(deleteJobCmd)
	rootCmd.AddCommand(scheduleJobCmd)
	rootCmd.AddCommand(getJobFilesCmd)

	// get job flags
	getJobCmd.PersistentFlags().StringVar(&getJobIDFlag, "id", "", "Job ID")
	_ = getJobCmd.MarkPersistentFlagRequired("id")
	getJobCmd.PersistentFlags().BoolVar(&waitFlag, "wait", false, "Wait for the job to reach a terminal state")
	getJobCmd.PersistentFlags().DurationVar(&waitInterval, "interval", 15*time.Second, "Polling interval when --wait is set")
	getJobCmd.PersistentFlags().DurationVar(&waitTimeout, "timeout", 30*time.Minute, "Maximum wait time when --wait is set")

	// update job flags
	updateJobCmd.PersistentFlags().StringVar(&updateJobIDFlag, "id", "", "Job ID to update")
	_ = updateJobCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(updateJobCmd)
	updateJobCmd.PersistentFlags().StringVar(&updateJobComment, "comment", "", "New comment for the job")
	updateJobCmd.PersistentFlags().StringVar(&updateJobTags, "tags", "", "Comma-separated list of tags")

	// delete job flags
	deleteJobCmd.PersistentFlags().StringVar(&deleteJobIDFlag, "id", "", "Job ID to delete")
	_ = deleteJobCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(deleteJobCmd)

	// schedule job flags
	scheduleJobCmd.PersistentFlags().StringVar(&scheduleJobTopicID, "topic-id", "", "Topic ID for the job")
	_ = scheduleJobCmd.MarkPersistentFlagRequired("topic-id")

	// get job files flags
	getJobFilesCmd.PersistentFlags().StringVar(&jobFilesIDFlag, "id", "", "Job ID")
	_ = getJobFilesCmd.MarkPersistentFlagRequired("id")
	getJobFilesCmd.PersistentFlags().StringVar(&jobFilesDownloadDir, "download-dir", "", "Download all files to this directory")
	getJobFilesCmd.PersistentFlags().BoolVar(&jobFilesOverwrite, "overwrite", false, "Overwrite existing files when using --download-dir")
}
