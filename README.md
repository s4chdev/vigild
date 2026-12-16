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

## Architecture

```text
Watcher --failure--> Collector --evidence--> Brain (Nexus Auto)
   ^                    |    ^                  |  |
   |                    |    +-- probes <------+  |  (up to 2 extra evidence rounds)
   |                    v                        v
   |              fresh evidence <--------- reinvestigation (once, if recovery fails)
   |                                            |
Verifier <--recovered?-- Executor <--approved plan (allowlist only)
   |
   +--> Report (timeline, Nexus rounds + latency, served model, postmortem)
```

1. **Watcher** (`internal/watcher`) polls the HTTP health endpoint and, for
   `docker-nginx` targets, runs `nginx -t` inside the container. The config
   test matters: a bad Nginx config does not take a running server down, the
   old config keeps serving and HTTP stays 200, so HTTP alone would miss it.
2. **Collector** (`internal/collector`) grabs read-only evidence on failure:
   container logs, exit state, service status, and the `nginx -t` output for
   bad-config breaks. It also exposes a fixed set of read-only **probes**
   (deeper logs, container state, nginx test, disk, memory, load) that the
   brain may request during an investigation. Probes are hardcoded: the
   model picks from a list by id, it can never invent a command.
3. **Brain** (`internal/brain`) runs an **iterative investigation**, not a
   single call: it sends the evidence, targets, and the exact allowlist to
   Nexus, and the model may request additional probes (up to 2 rounds,
   stating a working hypothesis each time) before it must return structured
   JSON: ranked root-cause hypotheses, diagnosis, confidence, commands,
   per-command risks, and a postmortem draft. Commands must be copied
   exactly from the allowlist. If recovery later fails, vigild
   **reinvestigates once** with fresh evidence plus what was already tried,
   so the model does not repeat a fix that failed.
4. **Executor** (`internal/executor`) validates the whole plan before
   anything runs, including in dry-run: every command must be a literal
   allowlist match (a prefix trick such as
   `docker restart vigild-demo-app-evil` invalidates the plan), the plan
   must not be empty, an Nginx reload requires an earlier `nginx -t` in
   the same plan, and a config restore must come before the test/reload
   sequence. An invalid plan runs nothing at all, not even its valid
   prefix. Valid plans run only after explicit approval per command:
   approval is structural, there is no config that turns it off. The plan
   is a sequence: if a command fails or is rejected, every later command
   is aborted, so a failed config test can never be followed by a
   reload. Dry-run mode shows the plan and executes nothing.
5. **Verifier** (`internal/verifier`) re-checks full health, HTTP plus the
   in-container config test, for up to 30 seconds after a fix.
6. **Report** (`internal/report`) writes an incident markdown file with a
   timestamped timeline, every Nexus round with the model that served it
   and its latency, detection-to-recovery duration when recovery is
   verified, ranked root causes, actions taken/skipped/aborted, any retry
   after failed recovery, and the evidence. Report filenames carry
   nanosecond timestamps so incidents never overwrite each other, and
   each incident also appends one JSON line to `index.jsonl` in the
   report dir for persistent history.
7. **Dashboard** (`internal/dashboard`, opt-in with
   `--dashboard 127.0.0.1:8787`) is a read-only live view: status,
   timeline, Nexus rounds with served model and latency, ranked
   hypotheses, plan and per-command results, and recovery state,
   streamed over SSE. It binds loopback only (non-loopback addresses are
   rejected), serves GET only, and has no endpoint that can execute,
   approve, or mutate anything. Approval stays in the terminal.

A 60 second cooldown between diagnosis attempts stops the loop from
spamming Nexus on every poll while a service stays down. Permanent
Nexus errors stop the watcher instead of retrying: a missing API key
fails fast at startup, and a 401 or 403 from Nexus exits with a clear
message rather than writing an incident report per retry.

## Safety model

The demo VPS runs multiple real apps, so vigild is built to be unable to
touch them. See [SAFETY.md](SAFETY.md) for the full rules. In short:

- **Demo isolation.** The demo app is its own container, `vigild-demo-app`,
  bound to `127.0.0.1:18080` only, with `--restart=no` so Docker does not
  heal it before vigild can. Breaking it cannot affect other apps.
- **Nginx demo stays inside the container.** The bad-config break edits
  `/etc/nginx/conf.d/default.conf` inside `vigild-demo-app`, with the backup
  beside it in the container. Host Nginx is never edited and host
  `systemctl` never appears in the demo allowlist, because other apps share
  that Nginx.
- **Exact-match allowlist.** Every allowlisted command names the demo
  container. Anything else is blocked and explained, never executed. A
  config test guards this: every allowlist entry must name the demo
  container and none may contain `systemctl`.
- **Approval always on.** No auto-execute mode, and the config loader
  rejects `require_approval: false` instead of honouring it. Each command
  needs a `y`, and rejecting a step aborts the rest of the plan.
- **Fail closed.** The whole plan is validated before anything runs:
  allowlist, non-empty, reload only after a config test in the same plan,
  restore before test/reload. An invalid plan runs nothing. Mid-plan, if
  an approved command fails or is rejected, every later command is
  aborted. A failed `nginx -t` is never followed by a reload.
- **Dashboard is read-only and loopback-only.** `--dashboard` rejects
  non-loopback bind addresses, answers GET only (anything else is 405),
  and exposes no execute, approve, or mutate endpoint. It shows incident
  state, never raw evidence logs, and approval remains terminal-only.
- **Dry-run first** on any new machine or config change.
- **Secrets stay out.** The Fireworks key comes from the environment only.
  Evidence, probe output, and prior command output are scrubbed for
  common secret shapes (bearer tokens, provider keys, JWTs, URL
  credentials, `password=`/`token=` assignments) before anything is sent
  to Nexus. Local config, the built binary, and incident reports are
  gitignored, because reports contain raw evidence logs from the machine.

## How Nexus is used

Two ways, both on Nexus Auto with open weights only:

- **Runtime investigation.** vigild calls the Fireworks chat completions
  endpoint (`https://api.fireworks.ai/inference/v1/chat/completions`) with
  model `auto`. With only a Fireworks key, Auto stays on Fireworks-hosted
  open models. An incident is no longer one call: the brain runs an
  iterative loop: diagnose, request missing evidence via read-only probes,
  rank candidate root causes, produce a plan, and reinvestigate once if
  recovery fails. That is up to 5 Nexus calls per incident, so inference
  latency compounds directly into downtime. Every incident report records
  each round's served model and latency plus the total Nexus time, so the
  speed claim is measured in the output, not just asserted. Ultra-fast open
  models are what make a multi-round investigation affordable inside a
  detect, fix, verify cycle.
- **Build agent.** vigild itself was built during build week with a coding
  agent connected through Nexus, which is also how the executor, collector,
  report, and `--once` work was tested and committed.

## Demo

Two failure modes, both inside the isolated demo container:

1. **Docker container crash.** `scripts/break-docker.sh` kills
   `vigild-demo-app`. vigild detects connection refused, reads container
   logs and exit state, Nexus proposes exactly
   `docker start vigild-demo-app`, approval, restart, verifier confirms 200.
2. **Nginx bad config.** `scripts/break-nginx.sh` appends an invalid
   directive to the config inside the container. HTTP still returns 200,
   but the watcher's in-container `nginx -t` fails. Nexus proposes restore
   backup, test config, reload, in that order, all via `docker exec`.
   Verifier confirms full health, not HTTP alone.

### Run it

```bash
# 1. Isolated demo container with pristine config backup inside it
./scripts/setup-demo.sh

# 2. Config: copy the example, keep targets and allowlist as shipped
cp examples/vigild.example.yaml vigild.yaml

# 3. Key from the environment only, never in the file
export FIREWORKS_API_KEY=your_key_here

# 4. Build and test
go test ./...
go build -o vigild ./cmd/vigild

# 5. Dry run first: watch, break, see the plan, nothing executes
./vigild --config vigild.yaml --dry-run
./scripts/break-docker.sh        # second terminal

# 6. Single cycle preview, then exit without executing
./vigild --config vigild.yaml --once

# 7. Real heal: set dry_run: false in vigild.yaml, approval stays on
./vigild --config vigild.yaml
./scripts/break-nginx.sh         # second terminal, approve each command
```

Incident reports land in `./incidents/`, with one JSON line per incident
in `./incidents/index.jsonl`.

Optional live view and recorded history:

```bash
# Read-only dashboard (loopback only). Approval stays in this terminal.
./vigild --config vigild.yaml --dashboard 127.0.0.1:8787
# then open http://127.0.0.1:8787/

# Benchmark summary from the recorded incident reports: incidents,
# recovered count, Nexus calls, total and median round latency,
# median detection to recovery. Recorded numbers only.
./vigild stats --config vigild.yaml        # or: ./vigild stats --dir ./incidents

# Incident history, newest first (index.jsonl, with a fallback scan
# of incident reports for older report dirs).
./vigild history --config vigild.yaml      # or: ./vigild history --dir ./incidents
```

## Status

Buildathon build in progress, December 16 to 20, 2026. Both demo heals
were verified live with approved execution on December 16, 2026: the
Docker container crash (detected, diagnosed, approved
`docker start vigild-demo-app`, recovery verified) and the in-container
Nginx bad config (HTTP stayed 200, the in-container config test caught
it, approved restore, test, reload, full health verified).
