# vigild safety rules for shared machines

Sachdev's VPSs run multiple real apps. vigild must never touch them.

## Hard rules

1. **Demo isolation.** The demo app runs in its own Docker container
   (`vigild-demo-app`), own port, own network. Breaking it cannot affect
   other apps. Never demo by breaking a real service.
2. **Nginx demo is config-restore only.** Backup first
   (`nginx.conf.vigild-backup`), break only a vigild-owned server block if
   possible, restore and `nginx -t` before reload. If other apps share the
   same Nginx, test reload impact first or skip live reload in favour of
   dry-run proof.
3. **Allowlist is narrow.** Only commands naming the demo container or the
   vigild backup restore. No generic `systemctl restart`, no `docker restart`
   without the demo container name, no `rm`, no `kill` outside the demo.
4. **Approval always on** for shared machines. No auto-execute mode.
5. **Dry-run first** on any new machine or config change. Watch one full
   detect-diagnose-plan cycle before allowing execution.
6. **Read-only collection.** Logs and status only. Collector never writes.
7. **Blast radius check before recording.** List what else runs on the box,
   confirm demo port and container name collide with nothing, confirm
   health URL points at the demo app only.
