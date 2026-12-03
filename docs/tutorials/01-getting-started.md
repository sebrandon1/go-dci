# Getting Started with go-dci

This tutorial walks you through the basics of using the go-dci library to interact with the Red Hat Distributed CI (DCI) API.

## Prerequisites

- Go 1.27 or later
- DCI RemoteCI credentials (access key and secret key)
- Access to the DCI platform

## Step 1: Install the Library

Add go-dci to your Go project:

```bash
go get github.com/sebrandon1/go-dci
```

## Step 2: Obtain DCI Credentials

DCI uses AWS Signature Version 4 for authentication. You need:

1. **Access Key** - Your DCI client ID
2. **Secret Key** - Your DCI API secret

To get these credentials:

1. Log in to the [DCI Dashboard](https://www.distributed-ci.io/)
2. Navigate to your RemoteCI configuration
3. Download or copy your credentials

## Step 3: Configure Credentials

You can provide credentials in two ways:

### Option A: Environment Variables (Recommended)

```bash
export GO_DCI_ACCESSKEY="your-access-key"
export GO_DCI_SECRETKEY="your-secret-key"
```

### Option B: Config File (CLI only)

The CLI stores credentials at `$XDG_CONFIG_HOME/go-dci/config.yaml` (default
`~/.config/go-dci/config.yaml`) with the keys `accesskey` and `secretkey`. Write
to it with `go-dci config set`:

```bash
go-dci config set --accesskey "your-access-key" --secretkey "your-secret-key"
```

The library does not read this file itself; `lib.NewClient` takes the
credentials as arguments, so pass the values from the environment (Option A) or
from your own configuration loader.

## Step 4: Initialize the Client

Create a new Go file and initialize the client:

```go
package main

import (
    "fmt"
    "log"
    "os"

    "github.com/sebrandon1/go-dci/lib"
)

func main() {
    // Get credentials from environment
    accessKey := os.Getenv("GO_DCI_ACCESSKEY")
    secretKey := os.Getenv("GO_DCI_SECRETKEY")

    if accessKey == "" || secretKey == "" {
        log.Fatal("Credentials not set")
    }

    // Initialize the client
    client := lib.NewClient(accessKey, secretKey)

    fmt.Println("Client initialized!")
}
```

Run your program:

```bash
go run main.go
```

## Step 5: Verify Authentication

Test your credentials by getting your identity:

```go
package main

import (
    "context"
    "fmt"
    "log"
    "os"

    "github.com/sebrandon1/go-dci/lib"
)

func main() {
    accessKey := os.Getenv("GO_DCI_ACCESSKEY")
    secretKey := os.Getenv("GO_DCI_SECRETKEY")

    client := lib.NewClient(accessKey, secretKey)

    // Verify authentication
    ctx := context.Background()
    identity, err := client.GetIdentity(ctx)
    if err != nil {
        log.Fatalf("Authentication failed: %v", err)
    }

    fmt.Printf("Authenticated as: %s\n", identity.Identity.Name)
    fmt.Printf("ID: %s\n", identity.Identity.ID)
    fmt.Printf("Type: %s\n", identity.Identity.Type)
}
```

## Step 6: List Topics

Topics represent test suites or certification programs:

```go
// Get all topics
ctx := context.Background()
topicsResp, err := client.GetTopics(ctx)
if err != nil {
    log.Fatalf("Failed to get topics: %v", err)
}

for _, resp := range topicsResp {
    for _, topic := range resp.Topics {
        fmt.Printf("Topic: %s\n", topic.Name)
        fmt.Printf("  ID: %s\n", topic.ID)
        fmt.Printf("  State: %s\n", topic.State)
    }
}
```

## Step 7: Explore Components

Components represent test artifacts (e.g., OCP versions, test tools):

```go
// Get all components
ctx := context.Background()
componentsResp, err := client.GetComponents(ctx)
if err != nil {
    log.Fatalf("Failed to get components: %v", err)
}

for _, resp := range componentsResp {
    for _, comp := range resp.Components {
        fmt.Printf("Component: %s\n", comp.Name)
        fmt.Printf("  Type: %s\n", comp.Type)
        fmt.Printf("  Version: %s\n", comp.Version)
    }
}

// Get components for a specific topic
topicComponents, err := client.GetTopicComponents(ctx, "topic-uuid-here")
```

## Understanding DCI Concepts

### Topics
Topics are certification programs or test suites (e.g., "OCP-4.14", "OCP-4.15").

### Components
Components are the artifacts being tested:
- **ocp** - OpenShift Container Platform version
- **certsuite** - Certification test suite version

### Jobs
Jobs represent test runs. Each job:
- Belongs to a topic
- Uses specific components
- Has a lifecycle (new → pre-run → running → success/failure)

### JobStates
Track the progress of a job through its lifecycle.

### Files
Attach test results and logs to jobs.

## Error Handling

```go
ctx := context.Background()
identity, err := client.GetIdentity(ctx)
if err != nil {
    // Check error type
    if strings.Contains(err.Error(), "401") {
        fmt.Println("Invalid credentials")
    } else if strings.Contains(err.Error(), "403") {
        fmt.Println("Access denied")
    } else {
        fmt.Printf("Unexpected error: %v\n", err)
    }
    return
}
```

## Environment Variables

| Variable | Description |
|----------|-------------|
| `GO_DCI_ACCESSKEY` | Your DCI client ID / access key |
| `GO_DCI_SECRETKEY` | Your DCI API secret key |

## Managing Resources

### Creating and Managing Teams

```go
// Create a team
ctx := context.Background()
teamResp, err := client.CreateTeam(ctx, "my-certification-team")
if err != nil {
    log.Fatalf("Failed to create team: %v", err)
}
fmt.Printf("Created team: %s (ID: %s)\n", teamResp.Team.Name, teamResp.Team.ID)

// Update team
updateReq := lib.UpdateTeamRequest{
    Name: "Updated Team Name",
}
updatedTeam, err := client.UpdateTeam(ctx, teamResp.Team.ID, updateReq)
if err != nil {
    log.Fatalf("Failed to update team: %v", err)
}

// List all teams
teamsResp, err := client.GetTeams(ctx)
if err != nil {
    log.Fatalf("Failed to get teams: %v", err)
}
for _, team := range teamsResp.Teams {
    fmt.Printf("Team: %s (ID: %s)\n", team.Name, team.ID)
}
```

### Managing Remote CI Systems

```go
// Create a remote CI
remoteCI, err := client.CreateRemoteCI(ctx, "ci-system-1", teamResp.Team.ID)
if err != nil {
    log.Fatalf("Failed to create remote CI: %v", err)
}

// Update remote CI
updateCI := lib.UpdateRemoteCIRequest{
    Name: "Updated CI Name",
}
updatedCI, err := client.UpdateRemoteCI(ctx, remoteCI.RemoteCI.ID, updateCI)

// List all remote CIs
remoteCIsResp, err := client.GetRemoteCIs(ctx)
for _, ci := range remoteCIsResp.RemoteCIs {
    fmt.Printf("RemoteCI: %s (Team: %s)\n", ci.Name, ci.TeamID)
}
```

### Managing Users

```go
// Create a user
userResp, err := client.CreateUser(ctx, 
    "jdoe",                    // username
    "jdoe@example.com",        // email
    "John Doe",                // full name
    teamResp.Team.ID,          // team ID
    "your-secure-password",    // password (use environment variable in production)
)
if err != nil {
    log.Fatalf("Failed to create user: %v", err)
}

// Update user
updateUser := lib.UpdateUserRequest{
    Email: "john.doe@example.com",
    Fullname: "John Q. Doe",
}
updatedUser, err := client.UpdateUser(ctx, userResp.User.ID, updateUser)

// List all users
usersResp, err := client.GetUsers(ctx)
for _, user := range usersResp.Users {
    fmt.Printf("User: %s (%s)\n", user.Name, user.Email)
}
```

## Complete Example

See the [basic-usage example](../../examples/basic-usage/main.go) for a complete working program.

## Next Steps

- [Certification Workflow](./02-certification-workflow.md) - Create and manage certification jobs
- [Component Analysis](./03-component-analysis.md) - Query and analyze components
