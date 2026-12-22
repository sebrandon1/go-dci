package cmd

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sebrandon1/go-dci/lib"
	"github.com/spf13/cobra"
)

var ageInDays string
var topicID string
var startDate string
var endDate string
var nameFilter string
var typeFilter string
var certsuiteFilter bool

const (
	dateFormat    = "2006-01-02T15:04:05.999999"
	dateFormatDay = "2006-01-02"
)

var (
	// ocpVersionFilter holds exact MAJOR.MINOR versions requested through
	// OCP_VERSIONS_TO_TRACK. Empty means report every version observed.
	ocpVersionFilter = getOCPVersions()

	// ocpVersionRegex matches the MAJOR.MINOR[.PATCH] token in an OCP component name.
	ocpVersionRegex = regexp.MustCompile(`\b\d+\.\d+(?:\.\d+)?\b`)
)

var getTopicsCmd = &cobra.Command{
	Use:   "topics",
	Short: "Get all topics from DCI, optionally filtered by name",
	Long: `Retrieve all topics from DCI. Topics group components and jobs under a named
release or product version (e.g., OCP-4.17). Use --name to filter by substring match.`,
	Example: `  # List all topics
  dci topics

  # Filter topics by name
  dci topics --name OCP-4.17

  # Output as JSON for scripting
  dci topics -o json | jq '.topics[].name'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		if nameFilter != "" {
			printStatus("Getting topics matching name: %s\n", nameFilter)
		} else {
			printStatus("Getting all topics from DCI")
		}

		topicsResponses, err := dciClient.GetTopicsByName(cmd.Context(), nameFilter, limits...)
		if err != nil {
			return fmt.Errorf("failed to get topics: %w", err)
		}

		totalTopics := 0
		for _, tr := range topicsResponses {
			totalTopics += len(tr.Topics)
		}

		if isMachineReadable() {
			return printTopicsJSON(topicsResponses)
		}

		printTopicsStdout(topicsResponses)
		printStatus("Total Topics: %d", totalTopics)

		return nil
	},
}

var getComponentTypesCmd = &cobra.Command{
	Use:   "componenttypes",
	Short: "Get all component types from DCI, optionally filtered by name",
	Long: `Retrieve all component types from DCI. Component types classify components
within a topic (e.g., "ocp", "rhcos"). Use --name to filter by substring match.`,
	Example: `  # List all component types
  dci componenttypes

  # Filter by name
  dci componenttypes --name ocp

  # Output as JSON
  dci componenttypes -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		if nameFilter != "" {
			printStatus("Getting component types matching name: %s\n", nameFilter)
		} else {
			printStatus("Getting all component types from DCI")
		}

		componentTypesResponses, err := dciClient.GetComponentTypesByName(cmd.Context(), nameFilter, limits...)
		if err != nil {
			return fmt.Errorf("failed to get component types: %w", err)
		}

		totalComponentTypes := 0
		for _, ctr := range componentTypesResponses {
			totalComponentTypes += len(ctr.ComponentTypes)
		}

		if isMachineReadable() {
			return printComponentTypesJSON(componentTypesResponses)
		}

		printComponentTypesStdout(componentTypesResponses)
		printStatus("Total Component Types: %d", totalComponentTypes)

		return nil
	},
}

var getIdentityCmd = &cobra.Command{
	Use:   "identity",
	Short: "Verify authentication and display current identity information",
	Long: `Verify that the configured credentials are valid and display the authenticated
identity's details (name, type, team, state). Useful for confirming credentials
before running other commands.`,
	Example: `  # Check current identity
  dci identity

  # Output identity as JSON
  dci identity -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {

		identity, err := dciClient.GetIdentity(cmd.Context())
		if err != nil {
			return fmt.Errorf("authentication failed: %w", err)
		}

		if isMachineReadable() {
			return printIdentityJSON(identity)
		}

		printIdentityStdout(identity)

		return nil
	},
}

var getOcpCountCmd = &cobra.Command{
	Use:   "ocpcount",
	Short: "Get the count of jobs for each OCP version",
	Long: `Summarize certsuite job counts grouped by OCP version for a given time window.
Looks for jobs containing "cnf-certification-test" or "certsuite" components and
extracts the OpenShift version from co-located components.

The OCP versions tracked can be overridden with the OCP_VERSIONS_TO_TRACK
environment variable (comma-separated, e.g. "4.16,4.17,4.18").`,
	Example: `  # Count certsuite jobs from the last 30 days
  dci ocpcount --age 30

  # Output as JSON for scripting
  dci ocpcount --age 7 -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		printStatus("Getting all jobs from DCI that are %s days old\n", ageInDays)

		daysBackLimit, err := parseAge(ageInDays)
		if err != nil {
			return err
		}

		jobsResponses, err := dciClient.GetJobs(cmd.Context(), daysBackLimit)
		if err != nil {
			return fmt.Errorf("getting jobs: %w", err)
		}

		ocpVersionCount := countOcpVersions(jobsResponses)

		if isMachineReadable() {
			return printOcpVersionCountJSON(ocpVersionCount)
		}

		printOcpVersionCount(ocpVersionCount)

		return nil
	},
}

var getComponentsCmd = &cobra.Command{
	Use:   "components",
	Short: "Get all components, optionally filtered by topic, type, or name",
	Long: `Retrieve components from DCI. Components represent versioned artifacts
(e.g., OCP 4.17.3, RHCOS 417.94) associated with a topic. Filters can be
combined to narrow results by topic ID, component type, or name substring.`,
	Example: `  # List all components
  dci components

  # Filter by topic ID
  dci components --topic <topic-uuid>

  # Filter by type and name
  dci components --type ocp --name 4.17

  # Output as JSON
  dci components --topic <topic-uuid> -o json | jq '.components[].name'`,
	RunE: func(cmd *cobra.Command, args []string) error {
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		var statusMsg string
		if topicID != "" || typeFilter != "" || nameFilter != "" {
			statusMsg = "Getting components with filters:"
			if topicID != "" {
				statusMsg += fmt.Sprintf(" topic=%s", topicID)
			}
			if typeFilter != "" {
				statusMsg += fmt.Sprintf(" type=%s", typeFilter)
			}
			if nameFilter != "" {
				statusMsg += fmt.Sprintf(" name=%s", nameFilter)
			}
			printStatus("%s\n", statusMsg)
		} else {
			printStatus("Getting all components from DCI")
		}

		componentsResponses, err := dciClient.GetComponentsFiltered(cmd.Context(), topicID, typeFilter, nameFilter, limits...)
		if err != nil {
			return fmt.Errorf("failed to get components: %w", err)
		}

		totalComponents := 0
		for _, cr := range componentsResponses {
			totalComponents += len(cr.Components)
		}

		if isMachineReadable() {
			return printComponentsJSON(componentsResponses)
		}

		printComponentsStdout(componentsResponses)
		printStatus("Total Components: %d", totalComponents)

		return nil
	},
}

var getJobsCmd = &cobra.Command{
	Use:   "jobs",
	Short: "Get all jobs with a specific age in days or date range",
	Long: `Retrieve DCI jobs filtered by a time window. By default all jobs are listed
with basic information (ID, name, status, state, topic, created).

Use --certsuite to filter to only certsuite jobs and display the certsuite
component version alongside each job.

Use --age for a rolling window from today, or --start-date/--end-date for a
specific range. The two approaches are mutually exclusive.`,
	Example: `  # List all jobs from the last 7 days
  dci jobs --age 7

  # List only certsuite jobs from the last 7 days
  dci jobs --age 7 --certsuite

  # List jobs in a date range, output as JSON
  dci jobs --start-date 2026-01-01 --end-date 2026-01-31 -o json`,
	RunE: func(cmd *cobra.Command, args []string) error {
		limits, err := listLimit(cmd)
		if err != nil {
			return err
		}

		if ageInDays != "" && (startDate != "" || endDate != "") {
			return fmt.Errorf("--age and --start-date/--end-date are mutually exclusive")
		}

		if ageInDays == "" && startDate == "" && endDate == "" {
			return fmt.Errorf("either --age or --start-date/--end-date is required")
		}

		startRun := time.Now()
		var jobsResponses []lib.JobsResponse

		if startDate != "" && endDate != "" {
			parsedStart, err := time.Parse(dateFormatDay, startDate)
			if err != nil {
				return fmt.Errorf("invalid start-date '%s' (expected YYYY-MM-DD): %v", startDate, err)
			}

			parsedEnd, err := time.Parse(dateFormatDay, endDate)
			if err != nil {
				return fmt.Errorf("invalid end-date '%s' (expected YYYY-MM-DD): %v", endDate, err)
			}

			// Include the entire end date by advancing to the start of the next day
			parsedEnd = parsedEnd.AddDate(0, 0, 1)

			printStatus("Getting all jobs from DCI between %s and %s\n", startDate, endDate)

			jobsResponses, err = dciClient.GetJobsByDate(cmd.Context(), parsedStart, parsedEnd, limits...)
			if err != nil {
				return fmt.Errorf("failed to get jobs: %w", err)
			}
		} else if startDate != "" || endDate != "" {
			return fmt.Errorf("both --start-date and --end-date must be provided together")
		} else {
			printStatus("Getting all jobs from DCI that are %s days old\n", ageInDays)

			daysBackLimit, err := parseAge(ageInDays)
			if err != nil {
				return err
			}

			jobsResponses, err = dciClient.GetJobs(cmd.Context(), daysBackLimit, limits...)
			if err != nil {
				return fmt.Errorf("failed to get jobs: %w", err)
			}
		}

		if certsuiteFilter {
			return runCertsuiteJobsOutput(jobsResponses, startRun)
		}
		return runGeneralJobsOutput(jobsResponses)
	},
}

func runGeneralJobsOutput(jobsResponses []lib.JobsResponse) error {
	type jobRow struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		Status    string `json:"status"`
		State     string `json:"state"`
		TopicID   string `json:"topic_id"`
		TopicName string `json:"topic_name"`
		CreatedAt string `json:"created_at"`
	}

	var rows []jobRow
	for _, page := range jobsResponses {
		for _, j := range page.Jobs {
			rows = append(rows, jobRow{
				ID:        j.ID,
				Name:      j.Name,
				Status:    j.Status,
				State:     j.State,
				TopicID:   j.TopicID,
				TopicName: j.Topic.Name,
				CreatedAt: j.CreatedAt,
			})
		}
	}

	if isMachineReadable() {
		return printStructured(map[string]any{"jobs": rows, "total": len(rows)})
	}

	for _, r := range rows {
		topicLabel := r.TopicID
		if r.TopicName != "" {
			topicLabel = r.TopicName
		}
		fmt.Printf("ID: %s | Name: %s | Status: %s | State: %s | Topic: %s | Created: %s\n",
			r.ID, r.Name, r.Status, r.State, topicLabel, r.CreatedAt)
	}
	printStatus("Total Jobs: %d", len(rows))
	return nil
}

func runCertsuiteJobsOutput(jobsResponses []lib.JobsResponse, startRun time.Time) error {
	var jsonOutput lib.JobsJsonOutput
	certsuiteJobsCtr := 0
	totalJobsCtr := 0

	for _, job := range jobsResponses {
		for _, j := range job.Jobs {
			totalJobsCtr++

			if !isCertsuiteJob(j.Components) {
				continue
			}

			commit := "unknown"
			for _, c := range j.Components {
				if isCertsuiteComponent(c.Name) {
					commit = extractCommitVersion(c.Name)
					break
				}
			}

			daysSince, err := calculateDaysSince(j.CreatedAt)
			if err != nil {
				return err
			}
			printStatus("Job ID: %s  -  Certsuite Version: %s (Days Since: %.1f)\n", j.ID, commit, daysSince)

			jsonOutput.Jobs = append(jsonOutput.Jobs, lib.JsonCertsuiteInfo{
				ID:               j.ID,
				CertsuiteVersion: commit,
			})
			certsuiteJobsCtr++
		}
	}

	if !isMachineReadable() {
		printStatus("Total Certsuite Jobs: %d", certsuiteJobsCtr)
		printStatus("Total DCI Jobs: %d", totalJobsCtr)
		printStatus("Total go-dci runtime: %v", time.Since(startRun))
	} else {
		return printStructured(map[string]any{
			"jobs":  jsonOutput.Jobs,
			"total": len(jsonOutput.Jobs),
		})
	}

	return nil
}

func isCertsuiteComponent(name string) bool {
	return strings.Contains(name, "cnf-certification-test") || strings.Contains(name, "certsuite")
}

func isCertsuiteJob(components []lib.Components) bool {
	for _, c := range components {
		if isCertsuiteComponent(c.Name) {
			return true
		}
	}

	return false
}

func findOcpVersionFromComponents(components []lib.Components) string {
	for _, c := range components {
		if !strings.Contains(c.Name, "OpenShift") {
			continue
		}

		// Names vary ("OpenShift 4.14.2", "OpenShift-4.19.0", "OpenShift Container
		// Platform 4.20.1"), so extract the version token instead of splitting on
		// spaces. Fall back to the component Version field only when the name has none.
		if version := ocpVersionRegex.FindString(c.Name); version != "" {
			return version
		}

		if version := ocpVersionRegex.FindString(c.Version); version != "" {
			return version
		}
	}

	return ""
}

// getOCPVersions reads OCP_VERSIONS_TO_TRACK and returns the exact
// MAJOR.MINOR versions to report. Empty means every version observed in the
// jobs is reported, so new OCP releases are picked up automatically.
func getOCPVersions() []string {
	envVersions := strings.TrimSpace(os.Getenv("OCP_VERSIONS_TO_TRACK"))
	if envVersions == "" {
		return nil
	}

	var versions []string
	for _, v := range strings.Split(envVersions, ",") {
		if v = strings.TrimSpace(v); v != "" {
			versions = append(versions, v)
		}
	}
	return versions
}

// majorMinorVersion reduces a MAJOR.MINOR[.PATCH] token to MAJOR.MINOR.
func majorMinorVersion(version string) string {
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return ""
	}
	return parts[0] + "." + parts[1]
}

func countOcpVersions(jobsResponses []lib.JobsResponse) map[string]int {
	ocpVersionCount := make(map[string]int)
	for _, job := range jobsResponses {
		for _, j := range job.Jobs {
			if !isCertsuiteJob(j.Components) {
				continue
			}

			version := majorMinorVersion(findOcpVersionFromComponents(j.Components))
			if version == "" {
				continue
			}
			if len(ocpVersionFilter) > 0 && !slices.Contains(ocpVersionFilter, version) {
				continue
			}
			ocpVersionCount[version]++
		}
	}
	return ocpVersionCount
}

// orderedOcpVersions returns the versions both printers must use. With an
// explicit OCP_VERSIONS_TO_TRACK filter it preserves the requested order and
// includes zero counts; otherwise it returns observed versions in numeric
// order, so new releases appear automatically and empty versions are omitted.
func orderedOcpVersions(ocpVersionCount map[string]int) []string {
	if len(ocpVersionFilter) > 0 {
		return ocpVersionFilter
	}

	versions := make([]string, 0, len(ocpVersionCount))
	for version := range ocpVersionCount {
		versions = append(versions, version)
	}
	sort.Slice(versions, func(i, j int) bool { return versionLess(versions[i], versions[j]) })
	return versions
}

func versionLess(a, b string) bool {
	aParts, bParts := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < len(aParts) && i < len(bParts); i++ {
		aNum, aErr := strconv.Atoi(aParts[i])
		bNum, bErr := strconv.Atoi(bParts[i])
		if aErr != nil || bErr != nil {
			return a < b
		}
		if aNum != bNum {
			return aNum < bNum
		}
	}
	return len(aParts) < len(bParts)
}

func printOcpVersionCount(ocpVersionCount map[string]int) {
	for _, ocpVersion := range orderedOcpVersions(ocpVersionCount) {
		fmt.Printf("OCP Version: %s - Run Count: %d\n", ocpVersion, ocpVersionCount[ocpVersion])
	}
}

func printOcpVersionCountJSON(ocpVersionCount map[string]int) error {
	var jsonOutput lib.OcpJsonOutput
	for _, ocpVersion := range orderedOcpVersions(ocpVersionCount) {
		jsonOutput.OcpVersions = append(jsonOutput.OcpVersions, lib.JsonOcpVersionCount{
			OcpVersion: ocpVersion,
			RunCount:   ocpVersionCount[ocpVersion],
		})
	}

	return printStructured(jsonOutput)
}

func extractCommitVersion(componentName string) string {
	parts := strings.Split(componentName, " ")
	if len(parts) > 1 {
		return parts[1]
	}
	return "unknown"
}

func calculateDaysSince(createdAt string) (float64, error) {
	createdTime, err := time.Parse(dateFormat, createdAt)
	if err != nil {
		return 0, fmt.Errorf("failed to parse timestamp '%s': %w", createdAt, err)
	}
	return time.Since(createdTime).Hours() / 24, nil
}

func printComponentsStdout(componentsResponses []lib.ComponentsResponse) {
	for _, cr := range componentsResponses {
		for _, c := range cr.Components {
			fmt.Printf("ID: %s | Name: %s | Type: %s | Version: %s | TopicID: %s\n",
				c.ID, c.Name, c.Type, c.Version, c.TopicID)
		}
	}
}

func printComponentsJSON(componentsResponses []lib.ComponentsResponse) error {
	// Flatten all components into a single slice
	var allComponents []lib.Components
	for _, cr := range componentsResponses {
		allComponents = append(allComponents, cr.Components...)
	}

	return printStructured(map[string]any{
		"components": allComponents,
		"total":      len(allComponents),
	})
}

func printIdentityStdout(identity *lib.IdentityResponse) {
	fmt.Println("Authentication successful!")
	fmt.Println("---")
	fmt.Printf("ID:       %s\n", identity.Identity.ID)
	fmt.Printf("Name:     %s\n", identity.Identity.Name)
	fmt.Printf("Type:     %s\n", identity.Identity.Type)
	if identity.Identity.Email != "" {
		fmt.Printf("Email:    %s\n", identity.Identity.Email)
	}
	if identity.Identity.Fullname != "" {
		fmt.Printf("Fullname: %s\n", identity.Identity.Fullname)
	}
	if identity.Identity.TeamName != "" {
		fmt.Printf("Team:     %s\n", identity.Identity.TeamName)
	}
	if identity.Identity.TeamID != "" {
		fmt.Printf("Team ID:  %s\n", identity.Identity.TeamID)
	}
	if identity.Identity.State != "" {
		fmt.Printf("State:    %s\n", identity.Identity.State)
	}
}

func printIdentityJSON(identity *lib.IdentityResponse) error {
	return printStructured(identity)
}

func printComponentTypesStdout(componentTypesResponses []lib.ComponentTypesResponse) {
	for _, ctr := range componentTypesResponses {
		for _, ct := range ctr.ComponentTypes {
			fmt.Printf("ID: %s | Name: %s | State: %s\n", ct.ID, ct.Name, ct.State)
		}
	}
}

func printComponentTypesJSON(componentTypesResponses []lib.ComponentTypesResponse) error {
	// Flatten all component types into a single slice
	var allComponentTypes []lib.ComponentType
	for _, ctr := range componentTypesResponses {
		allComponentTypes = append(allComponentTypes, ctr.ComponentTypes...)
	}

	return printStructured(map[string]any{
		"componenttypes": allComponentTypes,
		"total":          len(allComponentTypes),
	})
}

func printTopicsStdout(topicsResponses []lib.TopicsResponse) {
	for _, tr := range topicsResponses {
		for _, t := range tr.Topics {
			fmt.Printf("ID: %s | Name: %s | Product: %s | State: %s\n",
				t.ID, t.Name, t.Product.Name, t.State)
		}
	}
}

func printTopicsJSON(topicsResponses []lib.TopicsResponse) error {
	// Flatten all topics into a single slice using the Topic struct
	type Topic struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		ProductID     string `json:"product_id"`
		ProductName   string `json:"product_name"`
		State         string `json:"state"`
		ExportControl bool   `json:"export_control"`
		CreatedAt     string `json:"created_at,omitempty"`
		UpdatedAt     string `json:"updated_at,omitempty"`
	}

	var allTopics []Topic
	for _, tr := range topicsResponses {
		for _, t := range tr.Topics {
			allTopics = append(allTopics, Topic{
				ID:            t.ID,
				Name:          t.Name,
				ProductID:     t.ProductID,
				ProductName:   t.Product.Name,
				State:         t.State,
				ExportControl: t.ExportControl,
				CreatedAt:     t.CreatedAt,
				UpdatedAt:     t.UpdatedAt,
			})
		}
	}

	return printStructured(map[string]any{
		"topics": allTopics,
		"total":  len(allTopics),
	})
}

// parseAge parses the --age flag into a positive number of days.
func parseAge(value string) (int, error) {
	days, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("invalid age value '%s': %v", value, err)
	}
	if days <= 0 {
		return 0, fmt.Errorf("--age must be a positive integer")
	}
	return days, nil
}

func init() {
	rootCmd.AddCommand(getJobsCmd)
	rootCmd.AddCommand(getOcpCountCmd)
	rootCmd.AddCommand(getComponentsCmd)
	rootCmd.AddCommand(getIdentityCmd)
	rootCmd.AddCommand(getComponentTypesCmd)
	rootCmd.AddCommand(getTopicsCmd)

	getJobsCmd.PersistentFlags().StringVarP(&ageInDays, "age", "d", "", "Age in days")
	getJobsCmd.PersistentFlags().StringVarP(&startDate, "start-date", "s", "", "Start date for job query (YYYY-MM-DD)")
	getJobsCmd.PersistentFlags().StringVarP(&endDate, "end-date", "e", "", "End date for job query (YYYY-MM-DD)")
	getJobsCmd.PersistentFlags().BoolVar(&certsuiteFilter, "certsuite", false, "Filter to certsuite jobs only and show certsuite version")
	addListLimitFlag(getJobsCmd)

	getOcpCountCmd.PersistentFlags().StringVarP(&ageInDays, "age", "d", "", "Age in days")

	getComponentsCmd.PersistentFlags().StringVarP(&topicID, "topic", "t", "", "Filter components by topic ID")
	getComponentsCmd.PersistentFlags().StringVar(&typeFilter, "type", "", "Filter components by type")
	getComponentsCmd.PersistentFlags().StringVarP(&nameFilter, "name", "n", "", "Filter components by name")
	addListLimitFlag(getComponentsCmd)

	getComponentTypesCmd.PersistentFlags().StringVarP(&nameFilter, "name", "n", "", "Filter component types by name")
	addListLimitFlag(getComponentTypesCmd)

	getTopicsCmd.PersistentFlags().StringVarP(&nameFilter, "name", "n", "", "Filter topics by name")
	addListLimitFlag(getTopicsCmd)
}
