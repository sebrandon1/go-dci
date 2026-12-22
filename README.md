# go-dci

[![Pre-Main Checks](https://github.com/sebrandon1/go-dci/actions/workflows/pre-main.yml/badge.svg)](https://github.com/sebrandon1/go-dci/actions/workflows/pre-main.yml)
[![Go Version](https://img.shields.io/github/go-mod/go-version/sebrandon1/go-dci)](https://golang.org/)
[![License](https://img.shields.io/github/license/sebrandon1/go-dci)](https://github.com/sebrandon1/go-dci/blob/main/LICENSE)

A Go wrapper around the [Red Hat Distributed CI (DCI) API](https://doc.distributed-ci.io/dci-control-server/docs/API/). Can be used as a standalone CLI tool or imported as a Go library.

## Quick Start

```bash
go install github.com/sebrandon1/go-dci@latest
```

Configure credentials and verify:

```bash
go-dci config set --accesskey <key> --secretkey <secret>
go-dci identity
go-dci topics
```

Run the DCI API smoke checks locally with configured credentials:

```bash
make verify-dci
```

This builds `go-dci` and checks authentication plus supported read-only list commands.

### Library Usage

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
    client := lib.NewClient(
        os.Getenv("GO_DCI_ACCESSKEY"),
        os.Getenv("GO_DCI_SECRETKEY"),
    )

    identity, err := client.GetIdentity(context.Background())
    if err != nil {
        log.Fatalf("Authentication failed: %v", err)
    }
    fmt.Printf("Authenticated as: %s\n", identity.Identity.Name)

    topics, err := client.GetTopics(context.Background())
    if err != nil {
        log.Fatal(err)
    }
    for _, resp := range topics {
        for _, topic := range resp.Topics {
            fmt.Printf("Topic: %s (%s)\n", topic.Name, topic.ID)
        }
    }
}
```

## Guides

| Guide | Description |
|-------|-------------|
| [Installation](docs/installation.md) | Prebuilt binaries, container image, go install, build from source |
| [Authentication](docs/authentication.md) | Config file and environment variable setup |
| [CLI Reference](docs/cli-reference.md) | All commands with flags and example output |
| [Library Guide](docs/library-guide.md) | Complete API reference for using go-dci as a library |
| [Tutorials](docs/tutorials/) | Step-by-step guides for common workflows |
| [Troubleshooting](docs/troubleshooting/) | Common issues and solutions |
| [Doctor](docs/cli-reference.md#doctor--diagnose-setup) | Diagnose config, credentials, network, and clock |
| [Examples](examples/) | Runnable example programs |

## Cryptography

go-dci speaks TLS to the DCI API over Go's standard library and relies on the
Go 1.27 TLS defaults:

- **Key establishment:** TLS 1.3 with the hybrid `X25519MLKEM768` group
  (post-quantum ML-KEM-768 combined with X25519). The client does not set
  `TLSClientConfig` or `CurvePreferences`, so this default applies.
- **Symmetric crypto:** SHA-256 payload hashing and HMAC-SHA256 request
  signing (AWS SigV4). These remain quantum-resistant.
- **No application-managed asymmetric crypto** (no RSA, ECDSA, or JWT
  signing) and **no certificates managed by this client**.

`lib/pqc_test.go` is a regression guard: it fails if a custom
`TLSClientConfig` is introduced or if the default TLS handshake stops
negotiating `X25519MLKEM768` (for example after a `go` directive downgrade
or `GODEBUG=tlsmlkem=0`).

## Common Usage Examples

### Query Recent Jobs
```bash
# Get the latest 20 jobs
go-dci jobs

# Get jobs from last 7 days
go-dci jobs --age 7

# Failed jobs for a topic
go-dci jobs --status failure --topic <topic-id>

# Jobs whose name contains "nightly"
go-dci jobs --name nightly --age 7

# Get jobs in specific date range
go-dci jobs --start-date 2026-06-01 --end-date 2026-06-15

# Get OCP version statistics
go-dci ocpcount --age 30
```

### Work with Components
```bash
# List all components
go-dci components

# Filter by topic
go-dci components --topic <topic-id>

# Get specific component
go-dci component --id <component-id>

# Create a new component
go-dci create-component --name "My Component" --type ocp --topic-id <topic-id> --version 4.15.0
```

### Manage Jobs
```bash
# Get specific job
go-dci job --id <job-id>

# Wait for a job to reach a terminal state
go-dci job --id <job-id> --wait --interval 10s --timeout 45m

# Create a job
go-dci create-job --topic-id <topic-id> --components <component-id1>,<component-id2>

# Update job state
go-dci update-job-state --job-id <job-id> --status success --comment "All tests passed"

# Upload a file to a job
go-dci upload-file --job-id <job-id> --file results.xml --mime application/xml
```

### File Operations
```bash
# List files for a job
go-dci job-files --id <job-id>

# Download all artifacts for a job
go-dci job-files --id <job-id> --download-dir ./artifacts

# Download a specific file
go-dci file --id <file-id> --output-path downloaded-file.xml

# Delete a file
go-dci delete-file --id <file-id>
```

## Supported DCI API Endpoints

| Endpoint | CLI Commands |
|----------|--------------|
| `/api/v1/identity` | `identity` |
| `/api/v1/topics` | `topics`, `topic`, `create-topic`, `update-topic`, `delete-topic`, `topic-components` |
| `/api/v1/jobs` | `jobs`, `job`, `ocpcount`, `create-job`, `update-job`, `delete-job`, `schedule-job`, `job-files` |
| `/api/v1/components` | `components`, `component`, `create-component`, `update-component`, `delete-component` |
| `/api/v1/jobstates` | `jobstates`, `update-job-state` |
| `/api/v1/files` | `file`, `delete-file`, `upload-file`, `job-files` |
| `/api/v1/remotecis` | `remotecis`, `remoteci`, `create-remoteci`, `update-remoteci`, `delete-remoteci` |
| `/api/v1/teams` | `teams`, `team`, `create-team`, `update-team`, `delete-team` |
| `/api/v1/users` | `users`, `user`, `create-user`, `update-user`, `delete-user` |
| `/api/v1/products` | `products`, `product` |

## Development

```bash
make build    # Build binary
make test     # Run tests
make lint     # Run linters
make vet      # Run go vet
make clean    # Remove binary
```

## Contributing

Contributions are welcome! Please feel free to submit issues and pull requests.
