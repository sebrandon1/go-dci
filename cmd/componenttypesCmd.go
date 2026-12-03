package cmd

import (
	"fmt"
	"os"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/sebrandon1/go-toolbox/cliout"
	"github.com/spf13/cobra"
)

// Variables for component type command flags
var (
	getComponentTypeIDFlag    string
	createComponentTypeName   string
	updateComponentTypeIDFlag string
	updateComponentTypeName   string
	updateComponentTypeState  string
	deleteComponentTypeIDFlag string
)

var getComponentTypeCmd = &cobra.Command{
	Use:   "componenttype",
	Short: "Get a specific component type by ID",
	Long:  `Retrieve detailed information about a single DCI component type by its UUID.`,
	Example: `  dci componenttype --id <componenttype-uuid>
  dci componenttype --id <componenttype-uuid> -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(getComponentTypeIDFlag, "component type"); err != nil {
			return err
		}

		printStatus("Getting component type with ID: %s\n", getComponentTypeIDFlag)

		response, err := dciClient.GetComponentType(cmd.Context(), getComponentTypeIDFlag)
		if err != nil {
			return fmt.Errorf("failed to get component type: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printComponentTypeJSON(response)
		}

		printComponentTypeStdout(response)

		return nil
	},
}

var createComponentTypeCmd = &cobra.Command{
	Use:   "create-componenttype",
	Short: "Create a new component type in DCI",
	Long:  `Create a new component type classifier in DCI (e.g., "ocp", "rhcos", "certsuite").`,
	Example: `  dci create-componenttype --name ocp
  dci create-componenttype --name certsuite --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {

		if dryRunFlag {
			printStatus("[DRY RUN] Would create component type: name=%s\n", createComponentTypeName)
			return nil
		}

		printStatus("Creating component type: %s\n", createComponentTypeName)

		response, err := dciClient.CreateComponentType(cmd.Context(), createComponentTypeName)
		if err != nil {
			return fmt.Errorf("failed to create component type: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printComponentTypeJSON(response)
		}

		printStatus("Component type created successfully!")
		printComponentTypeStdout(response)

		return nil
	},
}

var updateComponentTypeCmd = &cobra.Command{
	Use:   "update-componenttype",
	Short: "Update an existing component type in DCI",
	Long:  `Update the name or state of a DCI component type by its UUID.`,
	Example: `  dci update-componenttype --id <componenttype-uuid> --name ocp-stable
  dci update-componenttype --id <componenttype-uuid> --state inactive --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(updateComponentTypeIDFlag, "component type"); err != nil {
			return err
		}

		updates := lib.UpdateComponentTypeRequest{}
		if updateComponentTypeName != "" {
			updates.Name = updateComponentTypeName
		}
		if updateComponentTypeState != "" {
			updates.State = lib.ResourceState(updateComponentTypeState)
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would update component type: id=%s, name=%s, state=%s\n", updateComponentTypeIDFlag, updateComponentTypeName, updateComponentTypeState)
			return nil
		}

		printStatus("Updating component type: %s\n", updateComponentTypeIDFlag)

		response, err := dciClient.UpdateComponentType(cmd.Context(), updateComponentTypeIDFlag, updates, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to update component type: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printComponentTypeJSON(response)
		}

		printStatus("Component type updated successfully!")
		printComponentTypeStdout(response)

		return nil
	},
}

var deleteComponentTypeCmd = &cobra.Command{
	Use:   "delete-componenttype",
	Short: "Delete a component type from DCI",
	Long: `Permanently delete a DCI component type by its UUID. Prompts for confirmation
unless --yes is set or output is JSON (automation mode).`,
	Example: `  dci delete-componenttype --id <componenttype-uuid>
  dci delete-componenttype --id <componenttype-uuid> --yes`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(deleteComponentTypeIDFlag, "component type"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would delete component type: id=%s\n", deleteComponentTypeIDFlag)
			return nil
		}

		// Confirm deletion
		confirmed, err := confirmDeletion("component type", deleteComponentTypeIDFlag)
		if err != nil {
			return err
		}
		if !confirmed {
			printStatus("Deletion canceled")
			return nil
		}

		printStatus("Deleting component type: %s\n", deleteComponentTypeIDFlag)

		err = dciClient.DeleteComponentType(cmd.Context(), deleteComponentTypeIDFlag, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to delete component type: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			result := map[string]string{"status": "deleted", "id": deleteComponentTypeIDFlag}
			_ = cliout.PrintJSONCompact(os.Stdout, result)
		} else {
			printStatus("Component type deleted successfully!")
		}

		return nil
	},
}

func printComponentTypeStdout(response *lib.ComponentTypeResponse) {
	fmt.Println("---")
	fmt.Printf("ID:       %s\n", response.ComponentType.ID)
	fmt.Printf("Name:     %s\n", response.ComponentType.Name)
	fmt.Printf("State:    %s\n", response.ComponentType.State)
	fmt.Printf("Created:  %s\n", response.ComponentType.CreatedAt)
	fmt.Printf("Updated:  %s\n", response.ComponentType.UpdatedAt)
}

func printComponentTypeJSON(response *lib.ComponentTypeResponse) error {
	return cliout.PrintJSONCompact(os.Stdout, response)
}

func init() {
	rootCmd.AddCommand(getComponentTypeCmd)
	rootCmd.AddCommand(createComponentTypeCmd)
	rootCmd.AddCommand(updateComponentTypeCmd)
	rootCmd.AddCommand(deleteComponentTypeCmd)

	// get component type flags
	getComponentTypeCmd.PersistentFlags().StringVar(&getComponentTypeIDFlag, "id", "", "Component Type ID")
	_ = getComponentTypeCmd.MarkPersistentFlagRequired("id")

	// create component type flags
	createComponentTypeCmd.PersistentFlags().StringVar(&createComponentTypeName, "name", "", "Component type name")
	_ = createComponentTypeCmd.MarkPersistentFlagRequired("name")

	// update component type flags
	updateComponentTypeCmd.PersistentFlags().StringVar(&updateComponentTypeIDFlag, "id", "", "Component Type ID to update")
	_ = updateComponentTypeCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(updateComponentTypeCmd)
	updateComponentTypeCmd.PersistentFlags().StringVar(&updateComponentTypeName, "name", "", "New component type name")
	updateComponentTypeCmd.PersistentFlags().StringVar(&updateComponentTypeState, "state", "", "New component type state")

	// delete component type flags
	deleteComponentTypeCmd.PersistentFlags().StringVar(&deleteComponentTypeIDFlag, "id", "", "Component Type ID to delete")
	_ = deleteComponentTypeCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(deleteComponentTypeCmd)
}
