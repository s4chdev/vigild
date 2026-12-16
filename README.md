# vigild

A self-healing agent for your VPS. It watches a service, detects failure,
reads the evidence, diagnoses the cause with Fireworks Nexus, proposes a fix,
executes it with your approval, and verifies recovery.

Detect. Diagnose. Fix. Verify.

Built solo for the Fireworks Ultra-fast Buildathon, December 2026, Indie track.
Nexus Auto, open weights only.

## Why

Small teams and solo builders run real services on VPSs with no on-call team.
When something breaks at 3 AM, the first 30 minutes are always the same:
check if it is down, read logs, guess the cause, try a fix, verify.
vigild automates that loop, with a human approving every command.

## How it works

1. **Watcher** polls an HTTP health endpoint and service state (Docker, systemd).
2. **Collector** grabs evidence on failure: recent logs, service status, exit codes.
3. **Brain** sends evidence to a Nexus agent and gets back a structured
   diagnosis and fix plan, each command labelled with risk.
4. **Executor** runs only allowlisted commands, only after explicit approval.
   Dry-run mode shows the plan without executing.
5. **Verifier** re-checks health. Recovered, or loop again with new evidence.
6. **Report** writes an incident timeline: detection, diagnosis, actions,
   verification, postmortem draft.

## Safety model

- No command runs without explicit approval.
- Allowlist first: restart, restore config backup, and similar safe actions.
  Destructive commands are blocked and explained, never executed.
- Every action is logged with timestamp, command, and output.
- Dry-run mode is a first-class citizen.

## Demo failure modes

- Docker container crash: agent reads container logs, restarts, verifies.
- Nginx bad config: agent reads error logs, restores last good config, reloads, verifies.

## Quick start

```bash
cp examples/vigild.example.yaml vigild.yaml
# edit targets, health URL, and Nexus settings
go build -o vigild ./cmd/vigild
./vigild --config vigild.yaml --dry-run
```

## Status

Buildathon build in progress, December 16 to 20, 2026.
