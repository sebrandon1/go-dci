#!/usr/bin/env bash

set -euo pipefail

run_smoke() {
	local command="$*"

	printf 'Verifying go-dci %s...\n' "$command"
	if ! ./go-dci "$@" > /dev/null; then
		printf 'Failed to verify go-dci %s\n' "$command" >&2
		exit 1
	fi
}

# first_id prints the first resource ID from a JSON list command.
first_id() {
	./go-dci "$@" -o json | sed -n 's/.*"id": "\([^"]*\)".*/\1/p' | head -n 1
}

run_smoke identity
run_smoke topics --name go-dci-nightly-smoke-probe
run_smoke components --name go-dci-nightly-smoke-probe
# Multiple filters must be sent as one comma-separated where parameter.
run_smoke components --type ocp --name go-dci-nightly-smoke-probe
run_smoke products
run_smoke teams --name go-dci-nightly-smoke-probe
# RemoteCI credentials are not authorized to list users (HTTP 401).
run_smoke remotecis
run_smoke jobs --age 1
run_smoke ocpcount --age 1

# Detail commands need a real ID; discover one from each list endpoint.
topic_id=$(first_id topics --limit 1)
if [ -n "$topic_id" ]; then
	run_smoke topic --id "$topic_id"
	run_smoke topic-components --id "$topic_id"
fi

component_id=$(first_id components --limit 1)
if [ -n "$component_id" ]; then
	run_smoke component --id "$component_id"
fi

product_id=$(first_id products --limit 1)
if [ -n "$product_id" ]; then
	run_smoke product --id "$product_id"
fi

team_id=$(first_id teams --limit 1)
if [ -n "$team_id" ]; then
	run_smoke team --id "$team_id"
fi

remoteci_id=$(first_id remotecis --limit 1)
if [ -n "$remoteci_id" ]; then
	run_smoke remoteci --id "$remoteci_id"
fi

job_id=$(first_id jobs --age 1 --limit 1)
if [ -n "$job_id" ]; then
	run_smoke job --id "$job_id"
	run_smoke jobstates --job-id "$job_id"
	file_id=$(first_id job-files --id "$job_id")
	if [ -n "$file_id" ]; then
		run_smoke file --id "$file_id"
	fi
fi
