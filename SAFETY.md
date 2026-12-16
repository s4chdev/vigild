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
4. **Approval always on** for shared machines. No auto-execute mode.
5. **Dry-run first** on any new machine or config change. Watch one full
   detect-diagnose-plan cycle before allowing execution.
6. **Read-only collection.** Logs and status only. Collector never writes.
7. **Blast radius check before recording.** List what else runs on the box,
   confirm demo port and container name collide with nothing, confirm
   health URL points at the demo app only.
