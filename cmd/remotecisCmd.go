package cmd

import (
	"fmt"
	"os"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/sebrandon1/go-toolbox/cliout"
	"github.com/spf13/cobra"
)

// Variables for remoteci command flags
var (
	getRemoteCIsCmd_IDFlag   string
	createRemoteCINameFlag   string
	createRemoteCITeamIDFlag string
	updateRemoteCIIDFlag     string
	updateRemoteCINameFlag   string
	updateRemoteCIStateFlag  string
	deleteRemoteCIIDFlag     string
	remoteCIsNameFilter      string
)

var getRemoteCIsCmd = &cobra.Command{
	Use:   "remotecis",
	Short: "Get all remote CIs from DCI",
	Long: `Retrieve all remote CI agents registered in DCI. Remote CIs represent the
CI systems (e.g., Jenkins agents, test runners) that execute DCI jobs.
API credentials are redacted from JSON output.`,
	Example: `  dci remotecis
  dci remotecis -o json | jq '.remotecis[].name'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		if remoteCIsNameFilter != "" {
			printStatus("Getting remote CIs matching name: %s\n", remoteCIsNameFilter)
		} else {
			printStatus("Getting remote CIs...")
		}

		responses, err := dciClient.GetRemoteCIsByName(cmd.Context(), remoteCIsNameFilter, limits...)
		if err != nil {
			return fmt.Errorf("failed to get remote CIs: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printRemoteCIsJSON(responses)
		}

		printRemoteCIsStdout(responses)

		return nil
	},
}

var getRemoteCICmd = &cobra.Command{
	Use:   "remoteci",
	Short: "Get a specific remote CI by ID",
	Long:  `Retrieve detailed information about a single DCI remote CI by its UUID. API credentials are redacted.`,
	Example: `  dci remoteci --id <remoteci-uuid>
  dci remoteci --id <remoteci-uuid> -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(getRemoteCIsCmd_IDFlag, "remote CI"); err != nil {
			return err
		}

		printStatus("Getting remote CI with ID: %s\n", getRemoteCIsCmd_IDFlag)

		response, err := dciClient.GetRemoteCI(cmd.Context(), getRemoteCIsCmd_IDFlag)
		if err != nil {
			return fmt.Errorf("failed to get remote CI: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printRemoteCIJSON(response)
		}

		printRemoteCIStdout(response)

		return nil
	},
}

var createRemoteCICmd = &cobra.Command{
	Use:   "create-remoteci",
	Short: "Create a new remote CI in DCI",
	Long:  `Register a new remote CI agent in DCI, associated with a team.`,
	Example: `  dci create-remoteci --name my-lab-runner --team-id <team-uuid>
  dci create-remoteci --name my-lab-runner --team-id <team-uuid> --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {

		if dryRunFlag {
			printStatus("[DRY RUN] Would create remote CI: name=%s, team-id=%s\n", createRemoteCINameFlag, createRemoteCITeamIDFlag)
			return nil
		}

		printStatus("Creating remote CI: %s\n", createRemoteCINameFlag)

		response, err := dciClient.CreateRemoteCI(cmd.Context(), createRemoteCINameFlag, createRemoteCITeamIDFlag)
		if err != nil {
			return fmt.Errorf("failed to create remote CI: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printRemoteCIJSON(response)
		}

		printStatus("Remote CI created successfully!")
		printRemoteCIStdout(response)

		return nil
	},
}

var updateRemoteCICmd = &cobra.Command{
	Use:   "update-remoteci",
	Short: "Update an existing remote CI in DCI",
	Long:  `Update the name or state of a DCI remote CI by its UUID.`,
	Example: `  dci update-remoteci --id <remoteci-uuid> --name new-lab-name
  dci update-remoteci --id <remoteci-uuid> --state inactive --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(updateRemoteCIIDFlag, "remote CI"); err != nil {
			return err
		}

		updates := lib.UpdateRemoteCIRequest{}
		if updateRemoteCINameFlag != "" {
			updates.Name = updateRemoteCINameFlag
		}
		if updateRemoteCIStateFlag != "" {
			updates.State = lib.ResourceState(updateRemoteCIStateFlag)
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would update remote CI: id=%s, name=%s, state=%s\n", updateRemoteCIIDFlag, updateRemoteCINameFlag, updateRemoteCIStateFlag)
			return nil
		}

		printStatus("Updating remote CI: %s\n", updateRemoteCIIDFlag)

		response, err := dciClient.UpdateRemoteCI(cmd.Context(), updateRemoteCIIDFlag, updates, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to update remote CI: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printRemoteCIJSON(response)
		}

		printStatus("Remote CI updated successfully!")
		printRemoteCIStdout(response)

		return nil
	},
}

var deleteRemoteCICmd = &cobra.Command{
	Use:   "delete-remoteci",
	Short: "Delete a remote CI from DCI",
	Long: `Permanently delete a DCI remote CI by its UUID. Prompts for confirmation
unless --yes is set or output is JSON (automation mode).`,
	Example: `  dci delete-remoteci --id <remoteci-uuid>
  dci delete-remoteci --id <remoteci-uuid> --yes`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(deleteRemoteCIIDFlag, "remote CI"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would delete remote CI: id=%s\n", deleteRemoteCIIDFlag)
			return nil
		}

		// Confirm deletion
		confirmed, err := confirmDeletion("remote CI", deleteRemoteCIIDFlag)
		if err != nil {
			return err
		}
		if !confirmed {
			printStatus("Deletion canceled")
			return nil
		}

		printStatus("Deleting remote CI: %s\n", deleteRemoteCIIDFlag)

		err = dciClient.DeleteRemoteCI(cmd.Context(), deleteRemoteCIIDFlag, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to delete remote CI: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			result := map[string]string{"status": "deleted", "id": deleteRemoteCIIDFlag}
			_ = cliout.PrintJSONCompact(os.Stdout, result)
		} else {
			printStatus("Remote CI deleted successfully!")
		}

		return nil
	},
}

func printRemoteCIsStdout(responses []lib.RemoteCIsResponse) {
	total := 0
	for _, resp := range responses {
		total += len(resp.RemoteCIs)
	}
	if total == 0 {
		fmt.Println("No remote CIs found.")
		return
	}
	fmt.Println("---")
	for _, resp := range responses {
		for _, rci := range resp.RemoteCIs {
			fmt.Printf("ID: %s | Name: %s | Team ID: %s | State: %s\n",
				rci.ID, rci.Name, rci.TeamID, rci.State)
		}
	}
	fmt.Printf("Total Remote CIs: %d\n", total)
}

func printRemoteCIsJSON(responses []lib.RemoteCIsResponse) error {
	var all []lib.RemoteCI
	for _, resp := range responses {
		for i := range resp.RemoteCIs {
			lib.RedactRemoteCI(&resp.RemoteCIs[i])
		}
		all = append(all, resp.RemoteCIs...)
	}
	return cliout.PrintJSONCompact(os.Stdout, map[string]any{
		"remotecis": all,
		"total":     len(all),
	})
}

func printRemoteCIStdout(response *lib.RemoteCIResponse) {
	fmt.Println("---")
	fmt.Printf("ID:       %s\n", response.RemoteCI.ID)
	fmt.Printf("Name:     %s\n", response.RemoteCI.Name)
	fmt.Printf("Team ID:  %s\n", response.RemoteCI.TeamID)
	fmt.Printf("State:    %s\n", response.RemoteCI.State)
	fmt.Printf("Created:  %s\n", response.RemoteCI.CreatedAt)
	fmt.Printf("Updated:  %s\n", response.RemoteCI.UpdatedAt)
}

func printRemoteCIJSON(response *lib.RemoteCIResponse) error {
	lib.RedactRemoteCI(&response.RemoteCI)
	return cliout.PrintJSONCompact(os.Stdout, response)
}

func init() {
	rootCmd.AddCommand(getRemoteCIsCmd)
	rootCmd.AddCommand(getRemoteCICmd)
	rootCmd.AddCommand(createRemoteCICmd)
	rootCmd.AddCommand(updateRemoteCICmd)
	rootCmd.AddCommand(deleteRemoteCICmd)

	// get remote CIs flags
	getRemoteCIsCmd.PersistentFlags().StringVarP(&remoteCIsNameFilter, "name", "n", "", "Filter remote CIs by name")
	addListLimitFlag(getRemoteCIsCmd)

	// get remote CI flags
	getRemoteCICmd.PersistentFlags().StringVar(&getRemoteCIsCmd_IDFlag, "id", "", "Remote CI ID")
	_ = getRemoteCICmd.MarkPersistentFlagRequired("id")

	// create remote CI flags
	createRemoteCICmd.PersistentFlags().StringVar(&createRemoteCINameFlag, "name", "", "Remote CI name")
	_ = createRemoteCICmd.MarkPersistentFlagRequired("name")
	createRemoteCICmd.PersistentFlags().StringVar(&createRemoteCITeamIDFlag, "team-id", "", "Team ID")
	_ = createRemoteCICmd.MarkPersistentFlagRequired("team-id")

	// update remote CI flags
	updateRemoteCICmd.PersistentFlags().StringVar(&updateRemoteCIIDFlag, "id", "", "Remote CI ID to update")
	_ = updateRemoteCICmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(updateRemoteCICmd)
	updateRemoteCICmd.PersistentFlags().StringVar(&updateRemoteCINameFlag, "name", "", "New remote CI name")
	updateRemoteCICmd.PersistentFlags().StringVar(&updateRemoteCIStateFlag, "state", "", "New remote CI state")

	// delete remote CI flags
	deleteRemoteCICmd.PersistentFlags().StringVar(&deleteRemoteCIIDFlag, "id", "", "Remote CI ID to delete")
	_ = deleteRemoteCICmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(deleteRemoteCICmd)
}
