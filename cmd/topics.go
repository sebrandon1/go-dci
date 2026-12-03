package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/sebrandon1/go-toolbox/cliout"
	"github.com/spf13/cobra"
)

// Variables for topic command flags
var (
	getTopicIDFlag            string
	createTopicName           string
	createTopicProductID      string
	createTopicComponentTypes string
	updateTopicIDFlag         string
	updateTopicName           string
	deleteTopicIDFlag         string
	topicComponentsIDFlag     string
)

var getTopicCmd = &cobra.Command{
	Use:   "topic",
	Short: "Get a specific topic by ID",
	Long:  `Retrieve detailed information about a single DCI topic by its UUID.`,
	Example: `  dci topic --id <topic-uuid>
  dci topic --id <topic-uuid> -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(getTopicIDFlag, "topic"); err != nil {
			return err
		}

		printStatus("Getting topic with ID: %s\n", getTopicIDFlag)

		response, err := dciClient.GetTopic(cmd.Context(), getTopicIDFlag)
		if err != nil {
			return fmt.Errorf("failed to get topic: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printTopicJSON(response)
		}

		printTopicStdout(response)

		return nil
	},
}

var createTopicCmd = &cobra.Command{
	Use:   "create-topic",
	Short: "Create a new topic in DCI",
	Long: `Create a new topic in DCI associated with a product. Optionally specify
component types that are valid for components under this topic.`,
	Example: `  dci create-topic --name OCP-4.18 --product-id <product-uuid>
  dci create-topic --name OCP-4.18 --product-id <product-uuid> --component-types ocp,rhcos
  dci create-topic --name OCP-4.18 --product-id <product-uuid> --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {

		// Parse component types if provided
		var componentTypes []string
		if createTopicComponentTypes != "" {
			componentTypes = strings.Split(createTopicComponentTypes, ",")
			for i := range componentTypes {
				componentTypes[i] = strings.TrimSpace(componentTypes[i])
			}
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would create topic: name=%s, product-id=%s, component-types=%v\n", createTopicName, createTopicProductID, componentTypes)
			return nil
		}

		printStatus("Creating topic: %s\n", createTopicName)

		response, err := dciClient.CreateTopic(cmd.Context(), createTopicName, createTopicProductID, componentTypes)
		if err != nil {
			return fmt.Errorf("failed to create topic: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printTopicJSON(response)
		}

		printStatus("Topic created successfully!")
		printTopicStdout(response)

		return nil
	},
}

var updateTopicCmd = &cobra.Command{
	Use:   "update-topic",
	Short: "Update an existing topic in DCI",
	Long:  `Update mutable fields of a DCI topic identified by its UUID.`,
	Example: `  dci update-topic --id <topic-uuid> --name OCP-4.18-GA
  dci update-topic --id <topic-uuid> --name OCP-4.18-GA --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(updateTopicIDFlag, "topic"); err != nil {
			return err
		}

		updates := lib.UpdateTopicRequest{}
		if updateTopicName != "" {
			updates.Name = updateTopicName
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would update topic: id=%s, name=%s\n", updateTopicIDFlag, updateTopicName)
			return nil
		}

		printStatus("Updating topic: %s\n", updateTopicIDFlag)

		response, err := dciClient.UpdateTopic(cmd.Context(), updateTopicIDFlag, updates, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to update topic: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			return printTopicJSON(response)
		}

		printStatus("Topic updated successfully!")
		printTopicStdout(response)

		return nil
	},
}

var deleteTopicCmd = &cobra.Command{
	Use:   "delete-topic",
	Short: "Delete a topic from DCI",
	Long: `Permanently delete a DCI topic by its UUID. Prompts for confirmation
unless --yes is set or output is JSON (automation mode).`,
	Example: `  dci delete-topic --id <topic-uuid>
  dci delete-topic --id <topic-uuid> --yes
  dci delete-topic --id <topic-uuid> --dry-run`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(deleteTopicIDFlag, "topic"); err != nil {
			return err
		}

		if dryRunFlag {
			printStatus("[DRY RUN] Would delete topic: id=%s\n", deleteTopicIDFlag)
			return nil
		}

		// Confirm deletion
		confirmed, err := confirmDeletion("topic", deleteTopicIDFlag)
		if err != nil {
			return err
		}
		if !confirmed {
			printStatus("Deletion canceled")
			return nil
		}

		printStatus("Deleting topic: %s\n", deleteTopicIDFlag)

		err = dciClient.DeleteTopic(cmd.Context(), deleteTopicIDFlag, ifMatchOptions(cmd)...)
		if err != nil {
			return fmt.Errorf("failed to delete topic: %w", err)
		}

		if outputFormat == OutputFormatJSON {
			result := map[string]string{"status": "deleted", "id": deleteTopicIDFlag}
			_ = cliout.PrintJSONCompact(os.Stdout, result)
		} else {
			printStatus("Topic deleted successfully!")
		}

		return nil
	},
}

var getTopicComponentsCmd = &cobra.Command{
	Use:   "topic-components",
	Short: "Get all components for a specific topic",
	Long:  `Retrieve all components associated with a DCI topic by its UUID.`,
	Example: `  dci topic-components --id <topic-uuid>
  dci topic-components --id <topic-uuid> -o json | jq '.components[].name'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := validateResourceID(topicComponentsIDFlag, "topic"); err != nil {
			return err
		}
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		printStatus("Getting components for topic ID: %s\n", topicComponentsIDFlag)

		componentsResponses, err := dciClient.GetTopicComponents(cmd.Context(), topicComponentsIDFlag, limits...)
		if err != nil {
			return fmt.Errorf("failed to get topic components: %w", err)
		}

		totalComponents := 0
		for _, cr := range componentsResponses {
			totalComponents += len(cr.Components)
		}

		if outputFormat == OutputFormatJSON {
			return printComponentsJSON(componentsResponses)
		}

		printComponentsStdout(componentsResponses)
		fmt.Printf("Total Components: %d\n", totalComponents)

		return nil
	},
}

func printTopicStdout(response *lib.TopicResponse) {
	fmt.Println("---")
	fmt.Printf("ID:            %s\n", response.Topic.ID)
	fmt.Printf("Name:          %s\n", response.Topic.Name)
	fmt.Printf("Product ID:    %s\n", response.Topic.ProductID)
	fmt.Printf("State:         %s\n", response.Topic.State)
	fmt.Printf("Export Control: %t\n", response.Topic.ExportControl)
	if len(response.Topic.ComponentTypes) > 0 {
		fmt.Printf("Component Types: %s\n", strings.Join(response.Topic.ComponentTypes, ", "))
	}
	fmt.Printf("Created:       %s\n", response.Topic.CreatedAt)
	fmt.Printf("Updated:       %s\n", response.Topic.UpdatedAt)
}

func printTopicJSON(response *lib.TopicResponse) error {
	return cliout.PrintJSONCompact(os.Stdout, response)
}

func init() {
	rootCmd.AddCommand(getTopicCmd)
	rootCmd.AddCommand(createTopicCmd)
	rootCmd.AddCommand(updateTopicCmd)
	rootCmd.AddCommand(deleteTopicCmd)
	rootCmd.AddCommand(getTopicComponentsCmd)

	// get topic flags
	getTopicCmd.PersistentFlags().StringVar(&getTopicIDFlag, "id", "", "Topic ID")
	_ = getTopicCmd.MarkPersistentFlagRequired("id")

	// create topic flags
	createTopicCmd.PersistentFlags().StringVar(&createTopicName, "name", "", "Topic name")
	_ = createTopicCmd.MarkPersistentFlagRequired("name")
	createTopicCmd.PersistentFlags().StringVar(&createTopicProductID, "product-id", "", "Product ID")
	_ = createTopicCmd.MarkPersistentFlagRequired("product-id")
	createTopicCmd.PersistentFlags().StringVar(&createTopicComponentTypes, "component-types", "", "Comma-separated list of component type names")

	// update topic flags
	updateTopicCmd.PersistentFlags().StringVar(&updateTopicIDFlag, "id", "", "Topic ID to update")
	_ = updateTopicCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(updateTopicCmd)
	updateTopicCmd.PersistentFlags().StringVar(&updateTopicName, "name", "", "New topic name")

	// delete topic flags
	deleteTopicCmd.PersistentFlags().StringVar(&deleteTopicIDFlag, "id", "", "Topic ID to delete")
	_ = deleteTopicCmd.MarkPersistentFlagRequired("id")
	addIfMatchFlag(deleteTopicCmd)

	// get topic components flags
	getTopicComponentsCmd.PersistentFlags().StringVar(&topicComponentsIDFlag, "id", "", "Topic ID")
	_ = getTopicComponentsCmd.MarkPersistentFlagRequired("id")
	addListLimitFlag(getTopicComponentsCmd)
}
