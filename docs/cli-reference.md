# CLI Reference

## Global Flags

These persistent flags are accepted by every command:

```
  -y, --yes                     Skip confirmation prompts
  -q, --quiet                   Suppress non-essential output
  -v, --verbose                 Show verbose output (HTTP requests, timing)
      --dry-run                 Show what would happen without executing
  -o, --output string           Output format: stdout, json, yaml, or table (default "stdout")
      --request-timeout duration  HTTP request timeout (default 30s)
      --max-retries int         Maximum retry attempts for retryable requests (default 3)
```

`--request-timeout` must be greater than zero and `--max-retries` must be zero or
greater. Both default to the library defaults, so omitting them changes nothing.

## Output Formats

`--output` accepts four values; any other value is rejected before a request is
made.

| Value | Description |
|-------|-------------|
| `stdout` | Default human-readable output. |
| `json` | Indented JSON, suitable for inspection and parsing. |
| `yaml` | YAML with the same structure as the JSON output. |
| `table` | Aligned columns for list results; single resources render as a field/value table. |

```bash
go-dci topics -o json
go-dci topics -o yaml
go-dci topics -o table
go-dci job --id <job-id> -o table
```

Table rendering flattens nested values into compact JSON cells and prints map
metadata (such as `total`) below the table.

`--age` must be a positive integer.

```bash
# Allow slow queries more time, and fail fast instead of retrying
go-dci jobs -d 30 --request-timeout 2m --max-retries 1
```

## Configuration Commands

Credentials are stored at `$XDG_CONFIG_HOME/go-dci/config.yaml` (default
`~/.config/go-dci/config.yaml`).

```bash
# Store one or both credentials
go-dci config set --accesskey <key> --secretkey <secret>

# Show the configuration (credential values are masked to the last 4 characters)
go-dci config view

# Remove a key
go-dci config unset --key accesskey
```

See [Authentication](authentication.md) for environment-variable alternatives.

## `doctor` — Diagnose Setup

Run read-only checks for config, credentials, network, clock skew, and API
authentication. Doctor never creates or modifies the config file.

```bash
dci doctor
dci doctor -o json
```

Checks report `pass`, `warn`, or `fail`. The command exits 0 when no check
fails and 1 otherwise. Environment variables that override the config file,
config permissions other than 0600, and clock skew beyond SigV4's 5-minute
tolerance are called out explicitly.

## Optimistic Concurrency (`--if-match`)

Every `update-*` and `delete-*` command (except `update-job-state`) accepts
`--if-match <etag>`. The flag sends an `If-Match` header, so the server rejects
the change if the resource changed since you read it. Omit it to overwrite
unconditionally, as before. A `409 Conflict` or `412 Precondition Failed`
response prints guidance to re-read the resource and retry with a fresh etag.

```bash
# Reject the update if the topic changed since you read it
go-dci update-topic --id <topic-id> --name "New Name" --if-match <etag>
```

## `topics` — List Topics

Get all available topics from DCI.

```bash
# Get all topics
go-dci topics

# Output as JSON
go-dci topics --output json

# List at most 10 topics
go-dci topics --limit 10
```

```
Usage:
  dci topics [flags]

Flags:
  -h, --help            help for topics
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

Example output:

```
Getting all topics from DCI
ID: topic-123 | Name: OCP-4.14 | Product: OpenShift Container Platform | State: active
ID: topic-456 | Name: OCP-4.15 | Product: OpenShift Container Platform | State: active
Total Topics: 2
```

## `identity` — Verify Authentication

Verify your DCI credentials are configured correctly and display identity information.

```bash
# Check authentication
go-dci identity

# Output as JSON
go-dci identity --output json
```

```
Usage:
  dci identity [flags]

Flags:
  -h, --help            help for identity
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

Example output:

```
Authentication successful!
---
ID:       abc123-def456-ghi789
Name:     my-remoteci
Type:     remoteci
Team:     My Team
Team ID:  team-123
State:    active
```

## `jobs` — Query Jobs

Get recent jobs, optionally filtered by time window, status, topic, remoteci, or
name substring. With no arguments, the latest 20 jobs are listed. Filters for
jobs running the [certsuite](https://github.com/redhat-best-practices-for-k8s/certsuite)
are available with `--certsuite`.

```bash
# List the latest 20 jobs
go-dci jobs

# Get jobs from the last 30 days
go-dci jobs -d 30

# Failed jobs for a topic
go-dci jobs --status failure --topic <topic-id>

# Jobs whose name contains "nightly"
go-dci jobs --name nightly --age 7

# Output as JSON
go-dci jobs -d 30 --output json

# List at most 50 jobs from the last 7 days
go-dci jobs --age 7 --limit 50
```

```
Usage:
  dci jobs [flags]

Flags:
  -d, --age string       Age in days
      --certsuite        Filter to certsuite jobs only and show certsuite version
  -e, --end-date string  End date for job query (YYYY-MM-DD)
  -h, --help             help for jobs
      --limit int        Maximum records to return (must be positive; omitted means unlimited)
  -n, --name string      Filter jobs by name substring
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --remoteci string  Filter jobs by remoteci ID
  -s, --start-date string Start date for job query (YYYY-MM-DD)
      --status string    Filter jobs by status (e.g. success, failure)
      --topic string     Filter jobs by topic ID
```

Example output:

```
Getting all jobs from DCI that are 30 days old
Job ID: 78ed13e1-841f-4c04-a1c6-8df9028c67cd  -  Certsuite Version: tnf-v5.1.3 (Days Since: 11.249845)
Job ID: eb491abd-ec8b-42cc-aa8b-98adf741b236  -  Certsuite Version: tnf-v5.1.3 (Days Since: 11.305408)
```

Queries stop at a 50000-record safety cap. If a query would exceed it, the
command exits non-zero with `record cap reached ...; narrow the query (filters,
date range) or pass --limit` instead of printing a truncated list. Use
`--limit` to bound the request explicitly.

## `ocpcount` — OCP Version Statistics

Get the count of certsuite jobs for each OCP version.

```bash
# Get OCP version counts for the last 30 days
go-dci ocpcount -d 30

# Output as JSON
go-dci ocpcount -d 30 --output json
```

```
Usage:
  dci ocpcount [flags]

Flags:
  -d, --age string      Age in days
  -h, --help            help for ocpcount
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

## `components` — Query Components

Get all components, optionally filtered by topic ID.

```bash
# Get all components
go-dci components

# Get components for a specific topic
go-dci components --topic <topic-id>

# Output as JSON
go-dci components --output json

# List at most 10 components
go-dci components --limit 10
```

```
Usage:
  dci components [flags]

Flags:
  -h, --help            help for components
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
  -t, --topic string    Filter components by topic ID
```

Example output:

```
Getting all components from DCI
ID: abc123 | Name: OpenShift 4.14.1 | Type: ocp | Version: 4.14.1 | TopicID: topic-456
ID: def456 | Name: certsuite v5.1.3 | Type: certsuite | Version: v5.1.3 | TopicID: topic-456
Total Components: 2
```

## `create-job` — Create a New Job

Create a new job in DCI for a given topic.

```bash
# Create a job for a topic
go-dci create-job --topic-id <topic-id>

# Create a job with specific components
go-dci create-job --topic-id <topic-id> --components <comp-id-1>,<comp-id-2>

# Create a job with a comment
go-dci create-job --topic-id <topic-id> --comment "Test run for certification"

# Output as JSON
go-dci create-job --topic-id <topic-id> --output json
```

```
Usage:
  dci create-job [flags]

Flags:
      --comment string      Optional comment for the job
      --components string   Comma-separated list of component IDs
  -h, --help                help for create-job
  -o, --output string       Output format: stdout, json, yaml, or table (default "stdout")
      --topic-id string     Topic ID for the job (required)
```

Example output:

```
Creating job for topic ID: topic-123
Job created successfully!
---
Job ID:    job-456
Topic ID:  topic-123
Status:    new
State:     active
Created:   2024-01-01T00:00:00.000000
```

## `update-job-state` — Update Job State

Update the state of a job (pre-run, running, success, failure, etc.).

```bash
# Update job to running state
go-dci update-job-state --job-id <job-id> --status running

# Update job to success with comment
go-dci update-job-state --job-id <job-id> --status success --comment "All tests passed"

# Update job to failure
go-dci update-job-state --job-id <job-id> --status failure --comment "Tests failed"

# Output as JSON
go-dci update-job-state --job-id <job-id> --status success --output json
```

```
Usage:
  dci update-job-state [flags]

Flags:
      --comment string   Optional comment for the state change
  -h, --help             help for update-job-state
      --job-id string    Job ID to update (required)
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --status string    New status (pre-run, running, success, failure, etc.) (required)
```

Valid status values: `new`, `pre-run`, `running`, `post-run`, `success`, `failure`, `killed`, `error`

Example output:

```
Updating job job-123 to status: running
Job state updated successfully!
---
JobState ID: jobstate-789
Job ID:      job-123
Status:      running
Created:     2024-01-01T00:00:00.000000
```

## `upload-file` — Upload File to Job

Upload a file (e.g., test results) to a job in DCI.

```bash
# Upload a JUnit test results file
go-dci upload-file --job-id <job-id> --file /path/to/results.xml

# Upload with custom MIME type
go-dci upload-file --job-id <job-id> --file /path/to/results.json --mime application/json

# Output as JSON
go-dci upload-file --job-id <job-id> --file /path/to/results.xml --output json
```

```
Usage:
  dci upload-file [flags]

Flags:
      --file string     Path to the file to upload (required)
  -h, --help            help for upload-file
      --job-id string   Job ID to attach the file to (required)
      --mime string     MIME type of the file (default "application/junit")
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

Example output:

```
Uploading file results.xml to job job-123
File uploaded successfully!
---
File ID:   file-456
Job ID:    job-123
Name:      results.xml
MIME Type: application/junit
Size:      1024 bytes
Created:   2024-01-01T00:00:00.000000
```

## Topics

### `topic` — Get Topic by ID

Get details for a specific topic.

```bash
# Get a topic by ID
go-dci topic --id <topic-id>

# Output as JSON
go-dci topic --id <topic-id> --output json
```

```
Usage:
  dci topic [flags]

Flags:
  -h, --help            help for topic
      --id string       Topic ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-topic` — Create Topic

Create a new topic in DCI.

```bash
# Create a topic
go-dci create-topic --name "OCP-4.16" --product-id <product-id>

# Create with component types
go-dci create-topic --name "OCP-4.16" --product-id <product-id> --component-types ocp,certsuite

# Output as JSON
go-dci create-topic --name "OCP-4.16" --product-id <product-id> --output json
```

```
Usage:
  dci create-topic [flags]

Flags:
      --component-types string   Comma-separated list of component type names
  -h, --help                     help for create-topic
      --name string              Topic name (required)
  -o, --output string            Output format: stdout, json, yaml, or table (default "stdout")
      --product-id string        Product ID (required)
```

### `update-topic` — Update Topic

Update an existing topic.

```bash
# Update topic name
go-dci update-topic --id <topic-id> --name "OCP-4.16.1"

# Update topic state
go-dci update-topic --id <topic-id> --state inactive

# Output as JSON
go-dci update-topic --id <topic-id> --name "New Name" --output json

# Conditional update: fail if the topic changed since you read its etag
go-dci update-topic --id <topic-id> --name "New Name" --if-match <etag>
```

```
Usage:
  dci update-topic [flags]

Flags:
  -h, --help             help for update-topic
      --id string        Topic ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
      --name string      New topic name
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --state string     New state (active/inactive)
```

### `delete-topic` — Delete Topic

Delete a topic from DCI.

```bash
# Delete a topic
go-dci delete-topic --id <topic-id>

# Output as JSON
go-dci delete-topic --id <topic-id> --output json
```

```
Usage:
  dci delete-topic [flags]

Flags:
  -h, --help             help for delete-topic
      --id string        Topic ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

### `topic-components` — List Topic Components

Get all components associated with a topic.

```bash
# Get components for a topic
go-dci topic-components --id <topic-id>

# Output as JSON
go-dci topic-components --id <topic-id> --output json

# List at most 10 components for a topic
go-dci topic-components --id <topic-id> --limit 10
```

```
Usage:
  dci topic-components [flags]

Flags:
  -h, --help            help for topic-components
      --id string       Topic ID
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

## Components

### `component` — Get Component by ID

Get details for a specific component.

```bash
# Get a component by ID
go-dci component --id <component-id>

# Output as JSON
go-dci component --id <component-id> --output json
```

```
Usage:
  dci component [flags]

Flags:
  -h, --help            help for component
      --id string       Component ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-component` — Create Component

Create a new component.

```bash
# Create a component
go-dci create-component --name "OCP 4.16.0" --type ocp --topic-id <topic-id> --version "4.16.0"

# Output as JSON
go-dci create-component --name "OCP 4.16.0" --type ocp --topic-id <topic-id> --version "4.16.0" --output json
```

```
Usage:
  dci create-component [flags]

Flags:
  -h, --help             help for create-component
      --name string      Component name (required)
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --topic-id string  Topic ID (required)
      --type string      Component type (required)
      --version string   Component version
```

### `update-component` — Update Component

Update an existing component.

```bash
# Update component version
go-dci update-component --id <comp-id> --version "4.16.1"

# Update component state
go-dci update-component --id <comp-id> --state inactive

# Output as JSON
go-dci update-component --id <comp-id> --version "4.16.1" --output json
```

```
Usage:
  dci update-component [flags]

Flags:
  -h, --help             help for update-component
      --id string        Component ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
      --name string      New component name
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --state string     New state (active/inactive)
      --tags string      Comma-separated list of tags
      --version string   New version
```

### `delete-component` — Delete Component

Delete a component from DCI.

```bash
# Delete a component
go-dci delete-component --id <component-id>

# Output as JSON
go-dci delete-component --id <component-id> --output json
```

```
Usage:
  dci delete-component [flags]

Flags:
  -h, --help             help for delete-component
      --id string        Component ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Component Types

### `componenttype` — Get Component Type by ID

Get details for a specific component type.

```bash
# Get a component type by ID
go-dci componenttype --id <componenttype-id>

# Output as JSON
go-dci componenttype --id <componenttype-id> --output json
```

```
Usage:
  dci componenttype [flags]

Flags:
  -h, --help            help for componenttype
      --id string       Component type ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-componenttype` — Create Component Type

Create a new component type.

```bash
# Create a component type
go-dci create-componenttype --name "helmchart"

# Output as JSON
go-dci create-componenttype --name "helmchart" --output json
```

```
Usage:
  dci create-componenttype [flags]

Flags:
  -h, --help            help for create-componenttype
      --name string     Component type name (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `update-componenttype` — Update Component Type

Update an existing component type.

```bash
# Update component type name
go-dci update-componenttype --id <ct-id> --name "helm-chart"

# Update component type state
go-dci update-componenttype --id <ct-id> --state inactive

# Output as JSON
go-dci update-componenttype --id <ct-id> --name "helm-chart" --output json
```

```
Usage:
  dci update-componenttype [flags]

Flags:
  -h, --help             help for update-componenttype
      --id string        Component type ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
      --name string      New component type name
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --state string     New state (active/inactive)
```

### `delete-componenttype` — Delete Component Type

Delete a component type from DCI.

```bash
# Delete a component type
go-dci delete-componenttype --id <componenttype-id>

# Output as JSON
go-dci delete-componenttype --id <componenttype-id> --output json
```

```
Usage:
  dci delete-componenttype [flags]

Flags:
  -h, --help             help for delete-componenttype
      --id string        Component type ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Jobs

### `job` — Get Job by ID

Get details for a specific job.

```bash
# Get a job by ID
go-dci job --id <job-id>

# Output as JSON
go-dci job --id <job-id> --output json

# Wait for a job to finish, polling every 10 seconds
go-dci job --id <job-id> --wait --interval 10s --timeout 45m
```

`--wait` polls until the job reaches `success`, `failure`, `killed`, or `error`.
The exit code is 0 for success, 2 for a non-success terminal state, and 1 for
timeouts or other errors.

```
Usage:
  dci job [flags]

Flags:
  -h, --help               help for job
      --id string          Job ID (required)
      --interval duration  Polling interval when --wait is set (default 15s)
  -o, --output string      Output format: stdout, json, yaml, or table (default "stdout")
      --timeout duration   Maximum wait time when --wait is set (default 30m0s)
      --wait               Wait for the job to reach a terminal state
```

### `update-job` — Update Job

Update an existing job.

```bash
# Update job comment
go-dci update-job --id <job-id> --comment "Updated test results"

# Update job status
go-dci update-job --id <job-id> --status success

# Output as JSON
go-dci update-job --id <job-id> --comment "Updated" --output json
```

```
Usage:
  dci update-job [flags]

Flags:
      --comment string   New job comment
  -h, --help             help for update-job
      --id string        Job ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --status string    New job status
```

### `delete-job` — Delete Job

Delete a job from DCI.

```bash
# Delete a job
go-dci delete-job --id <job-id>

# Output as JSON
go-dci delete-job --id <job-id> --output json
```

```
Usage:
  dci delete-job [flags]

Flags:
  -h, --help             help for delete-job
      --id string        Job ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

### `schedule-job` — Schedule Job with Component Selection

Schedule a job by automatically selecting the latest components for a topic.

```bash
# Schedule a job for a topic
go-dci schedule-job --topic-id <topic-id>

# Schedule with comment
go-dci schedule-job --topic-id <topic-id> --comment "Nightly certification run"

# Output as JSON
go-dci schedule-job --topic-id <topic-id> --output json
```

```
Usage:
  dci schedule-job [flags]

Flags:
      --comment string    Optional comment for the job
  -h, --help              help for schedule-job
  -o, --output string     Output format: stdout, json, yaml, or table (default "stdout")
      --topic-id string   Topic ID for the job (required)
```

### `job-files` — List Job Files

Get all files attached to a job. Results are paginated automatically and returned newest first.

```bash
# List files for a job
go-dci job-files --id <job-id>

# Output as JSON
go-dci job-files --id <job-id> --output json

# Download all artifacts into a directory
go-dci job-files --id <job-id> --download-dir ./artifacts

# Preview downloads without writing files
go-dci job-files --id <job-id> --download-dir ./artifacts --dry-run
```

```
Usage:
  dci job-files [flags]

Flags:
      --download-dir string   Download all files to this directory
  -h, --help                  help for job-files
      --id string             Job ID
  -o, --output string         Output format: stdout, json, yaml, or table (default "stdout")
      --overwrite             Overwrite existing files when using --download-dir
```

## Job States

### `jobstates` — List Job States

Get all state transitions for a job.

```bash
# List job states
go-dci jobstates --job-id <job-id>

# Output as JSON
go-dci jobstates --job-id <job-id> --output json

# List at most 10 job states
go-dci jobstates --job-id <job-id> --limit 10
```

```
Usage:
  dci jobstates [flags]

Flags:
  -h, --help            help for jobstates
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
      --job-id string   Job ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

## Files

### `file` — Download File

Download a file from DCI by its ID.

```bash
# Download a file
go-dci file --id <file-id>

# Output as JSON (file ID, content type and size; content is not included)
go-dci file --id <file-id> --output json
```

```
Usage:
  dci file [flags]

Flags:
  -h, --help            help for file
      --id string       File ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `delete-file` — Delete File

Delete a file from DCI.

```bash
# Delete a file
go-dci delete-file --id <file-id>

# Output as JSON
go-dci delete-file --id <file-id> --output json
```

```
Usage:
  dci delete-file [flags]

Flags:
  -h, --help             help for delete-file
      --id string        File ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Remote CIs

### `remotecis` — List Remote CIs

Get all remote CI systems.

```bash
# List all remote CIs
go-dci remotecis

# Output as JSON
go-dci remotecis --output json

# List at most 10 remote CIs
go-dci remotecis --limit 10
```

```
Usage:
  dci remotecis [flags]

Flags:
  -h, --help            help for remotecis
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `remoteci` — Get Remote CI by ID

Get details for a specific remote CI.

```bash
# Get a remote CI by ID
go-dci remoteci --id <remoteci-id>

# Output as JSON
go-dci remoteci --id <remoteci-id> --output json
```

```
Usage:
  dci remoteci [flags]

Flags:
  -h, --help            help for remoteci
      --id string       Remote CI ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-remoteci` — Create Remote CI

Create a new remote CI.

```bash
# Create a remote CI
go-dci create-remoteci --name "my-ci-system" --team-id <team-id>

# Output as JSON
go-dci create-remoteci --name "my-ci-system" --team-id <team-id> --output json
```

```
Usage:
  dci create-remoteci [flags]

Flags:
  -h, --help             help for create-remoteci
      --name string      Remote CI name (required)
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --team-id string   Team ID (required)
```

### `update-remoteci` — Update Remote CI

Update an existing remote CI.

```bash
# Update remote CI name
go-dci update-remoteci --id <remoteci-id> --name "updated-ci-system"

# Update remote CI state
go-dci update-remoteci --id <remoteci-id> --state inactive

# Output as JSON
go-dci update-remoteci --id <remoteci-id> --name "updated-ci-system" --output json
```

```
Usage:
  dci update-remoteci [flags]

Flags:
  -h, --help             help for update-remoteci
      --id string        Remote CI ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
      --name string      New remote CI name
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --state string     New state (active/inactive)
```

### `delete-remoteci` — Delete Remote CI

Delete a remote CI from DCI.

```bash
# Delete a remote CI
go-dci delete-remoteci --id <remoteci-id>

# Output as JSON
go-dci delete-remoteci --id <remoteci-id> --output json
```

```
Usage:
  dci delete-remoteci [flags]

Flags:
  -h, --help             help for delete-remoteci
      --id string        Remote CI ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Teams

### `teams` — List Teams

Get all teams.

```bash
# List all teams
go-dci teams

# Output as JSON
go-dci teams --output json

# List at most 10 teams
go-dci teams --limit 10
```

```
Usage:
  dci teams [flags]

Flags:
  -h, --help            help for teams
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `team` — Get Team by ID

Get details for a specific team.

```bash
# Get a team by ID
go-dci team --id <team-id>

# Output as JSON
go-dci team --id <team-id> --output json
```

```
Usage:
  dci team [flags]

Flags:
  -h, --help            help for team
      --id string       Team ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-team` — Create Team

Create a new team.

```bash
# Create a team
go-dci create-team --name "my-team"

# Output as JSON
go-dci create-team --name "my-team" --output json
```

```
Usage:
  dci create-team [flags]

Flags:
  -h, --help            help for create-team
      --name string     Team name (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `update-team` — Update Team

Update an existing team.

```bash
# Update team name
go-dci update-team --id <team-id> --name "updated-team-name"

# Update team state
go-dci update-team --id <team-id> --state inactive

# Output as JSON
go-dci update-team --id <team-id> --name "updated-team-name" --output json
```

```
Usage:
  dci update-team [flags]

Flags:
  -h, --help             help for update-team
      --id string        Team ID to update (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
      --name string      New team name
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
      --state string     New state (active/inactive)
```

### `delete-team` — Delete Team

Delete a team from DCI.

```bash
# Delete a team
go-dci delete-team --id <team-id>

# Output as JSON
go-dci delete-team --id <team-id> --output json
```

```
Usage:
  dci delete-team [flags]

Flags:
  -h, --help             help for delete-team
      --id string        Team ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Users

### `users` — List Users

Get all users.

```bash
# List all users
go-dci users

# Output as JSON
go-dci users --output json

# List at most 10 users
go-dci users --limit 10
```

```
Usage:
  dci users [flags]

Flags:
  -h, --help            help for users
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `user` — Get User by ID

Get details for a specific user.

```bash
# Get a user by ID
go-dci user --id <user-id>

# Output as JSON
go-dci user --id <user-id> --output json
```

```
Usage:
  dci user [flags]

Flags:
  -h, --help            help for user
      --id string       User ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `create-user` — Create User

Create a new user.

```bash
# Create a user
go-dci create-user --name "jdoe" --email "jdoe@example.com" --fullname "John Doe" --team-id <team-id> --password "secure123"

# Output as JSON
go-dci create-user --name "jdoe" --email "jdoe@example.com" --fullname "John Doe" --team-id <team-id> --password "secure123" --output json
```

```
Usage:
  dci create-user [flags]

Flags:
      --email string      User email address (required)
      --fullname string   User full name (required)
  -h, --help              help for create-user
      --name string       Username (required)
  -o, --output string     Output format: stdout, json, yaml, or table (default "stdout")
      --password string   User password (required)
      --team-id string    Team ID (required)
```

### `update-user` — Update User

Update an existing user.

```bash
# Update user email
go-dci update-user --id <user-id> --email "newemail@example.com"

# Update user full name
go-dci update-user --id <user-id> --fullname "Jane Doe"

# Output as JSON
go-dci update-user --id <user-id> --email "newemail@example.com" --output json
```

```
Usage:
  dci update-user [flags]

Flags:
      --email string      New email address
      --fullname string   New full name
  -h, --help              help for update-user
      --id string         User ID to update (required)
      --if-match string   ETag from a prior read; rejects the change if the resource changed
      --name string       New username
  -o, --output string     Output format: stdout, json, yaml, or table (default "stdout")
      --password string   New password
```

### `delete-user` — Delete User

Delete a user from DCI.

```bash
# Delete a user
go-dci delete-user --id <user-id>

# Output as JSON
go-dci delete-user --id <user-id> --output json
```

```
Usage:
  dci delete-user [flags]

Flags:
  -h, --help             help for delete-user
      --id string        User ID to delete (required)
      --if-match string  ETag from a prior read; rejects the change if the resource changed
  -o, --output string    Output format: stdout, json, yaml, or table (default "stdout")
```

## Products

### `products` — List Products

Get all products.

```bash
# List all products
go-dci products

# Output as JSON
go-dci products --output json

# List at most 10 products
go-dci products --limit 10
```

```
Usage:
  dci products [flags]

Flags:
  -h, --help            help for products
      --limit int       Maximum records to return (must be positive; omitted means unlimited)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```

### `product` — Get Product by ID

Get details for a specific product.

```bash
# Get a product by ID
go-dci product --id <product-id>

# Output as JSON
go-dci product --id <product-id> --output json
```

```
Usage:
  dci product [flags]

Flags:
  -h, --help            help for product
      --id string       Product ID (required)
  -o, --output string   Output format: stdout, json, yaml, or table (default "stdout")
```
