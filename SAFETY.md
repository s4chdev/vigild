# vigild safety rules for shared machines

Sachdev's VPSs run multiple real apps. vigild must never touch them.

## Hard rules

1. **Demo isolation.** The demo app runs in its own Docker container
   (`vigild-demo-app`), own port, own network. Breaking it cannot affect
   other apps. Never demo by breaking a real service.
2. **Nginx demo stays inside the demo container.** The bad-config break
   edits `/etc/nginx/conf.d/default.conf` inside `vigild-demo-app` only,
   with the backup beside it in the container. Never edit host Nginx,
   never `systemctl reload` on the host for the demo: other apps share
   that Nginx. Health includes `docker exec vigild-demo-app nginx -t`
   because HTTP stays 200 on a bad config, the old config keeps serving.
3. **Allowlist is narrow.** Only exact commands naming the demo
   container. No `systemctl` at all in the demo allowlist, no host config
   paths, no generic `docker restart` without the demo container name,
   no `rm`, no `kill` outside the demo.
4. **Approval always on** for shared machines. No auto-execute mode. This
   is structural: the config loader rejects `require_approval: false`
   with an error, and the executor asks per command unconditionally.
5. **Fail closed before and during the plan.** The executor validates
   the whole plan before anything runs, dry-run included: every command
   exact-allowlisted, plan non-empty, Nginx reload only after an
   `nginx -t` in the same plan, config restore before the test/reload
   sequence. An invalid plan runs nothing, not even its valid prefix.
   Mid-plan, if a command fails or is rejected, every later command is
   aborted. Steps that depend on a failed prerequisite (reload after a
   failed `nginx -t`) must never run.
6. **Investigation probes are read-only and hardcoded.** During the
   multi-round investigation the model may request evidence by probe id
   from a fixed list (deeper logs, container state, nginx test, df,
   free, uptime). It cannot author commands, and probes that name a
   container only run for containers configured as targets.
7. **Secrets are redacted before anything leaves the machine.** Logs,
   probe output, and prior command output are scrubbed (bearer tokens,
   provider key shapes, JWTs, URL credentials, password/token/key
   assignments) before they are sent to Nexus. Incident reports keep the
   raw evidence for forensics and are gitignored.
8. **Dry-run first** on any new machine or config change. Watch one full
   detect-diagnose-plan cycle before allowing execution.
9. **Read-only collection.** Logs and status only. Collector never writes.
10. **Blast radius check before recording.** List what else runs on the
    box, confirm demo port and container name collide with nothing,
    confirm health URL points at the demo app only.
11. **Dashboard is display only.** The optional `--dashboard` view binds
    loopback only (non-loopback addresses are rejected at startup),
    answers GET only, and has no endpoint that executes, approves, or
    mutates anything. There is no web approval: approval stays in the
    terminal. The dashboard shows incident state and Nexus rounds, never
    raw evidence logs.
