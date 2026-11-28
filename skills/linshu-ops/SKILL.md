---
name: linshu-ops
description: >-
  Query live multi-server CPU, memory, disk, temperature, health scores, recent alerts,
  project/Docker/systemd logs, DeepSeek 4.1 log diagnoses, and per-server troubleshooting notes
  from the Linshu-Ops v2 monitoring platform (read-only). Use whenever the user asks to check
  server status, inspect all servers, check alerts/anomalies, read a project or container log,
  or look up server ops notes.
---

# Linshu-Ops Multi-Server Monitoring & Log Inspection Skill

Use this skill to inspect real-time metrics, health scores, alerts, project logs, and troubleshooting notes managed by **Linshu-Ops v2** (`http://127.0.0.1:9003` / `http://ubuntu22:9003`).

All tools and CLI commands below are **strictly read-only** and never expose SSH passwords or private keys. Every `server_ip` argument accepts either the raw `IP[:Port]` or the user's configured **server alias** (e.g. `HomeNAS`, `APIRoute`).

## Preferred Access Methods

### Method 1: Native MCP Tools (if `linshu-ops` MCP server is mounted)
Call these MCP tools directly:
- `linshu_overview()` — All monitored servers at a glance (CPU, RAM, load, disk, temp, 0-100 health score, active alerts, log & note counts). Always start here when asked "how are my servers doing?".
- `linshu_server_metrics(server_ip, time_range="1h")` — Detailed snapshot & historical avg/max for one server.
- `linshu_list_alerts(server_ip?, risk_level?, limit=15)` — Recent high/medium/low alerts and DeepSeek root-cause summaries.
- `linshu_list_log_configs(server_ip?)` — Configured file / `docker:` / `systemd:` log targets.
- `linshu_read_project_log(server_ip, component? | log_path?, lines=120, keyword?)` — Tail live logs from files, `docker:<name>`, or `systemd:<unit>`.
- `linshu_diagnose_log(server_ip, component? | log_path?, lines=150)` — Fetch log and run DeepSeek 4.1 root-cause diagnosis.
- `linshu_server_notes(server_ip, filename?)` — List or read isolated per-server `notes/` markdown files.

### Method 2: Local CLI (`linshu-ctl`) — Works Immediately with Zero Proxy Overhead
`linshu-ctl` automatically reads `/mnt/storage/workspace/linshu-ops/.env` and disables HTTP proxies for local calls:

```bash
# 1. All servers at a glance
linshu-ctl overview

# 2. Single server detailed metrics (15m / 1h / 6h / 24h)
linshu-ctl metrics 186.244.238.93:9178 1h

# 3. Recent alerts (optional --server and --level 高|中|低)
linshu-ctl alerts --level 高 -n 10

# 4. List configured log sources
linshu-ctl configs

# 5. Read live project / Docker / systemd logs (with optional grep filter)
linshu-ctl logs 127.0.0.1 systemd:astrbot -n 80 --grep "error|warn"
linshu-ctl logs 127.0.0.1 docker:snowluma -n 100

# 6. Trigger DeepSeek 4.1 AI diagnosis on a log source
linshu-ctl diagnose 186.244.238.93:9178 docker:new-api -n 150

# 7. Read per-server isolated troubleshooting notes
linshu-ctl notes 127.0.0.1
linshu-ctl notes 127.0.0.1 nginx-502.md
```

## Reporting Guidelines

- Start with `linshu_overview` / `linshu-ctl overview` before drilling into a single server.
- Highlight unhealthy servers (`healthScore < 80` or `highRiskCount > 0`) first with key numbers (CPU%, RAM%, disk%, alert summary).
- When replying in plain-text chat (e.g. mobile QQ), summarize findings in concise plain-text bullet points without raw Markdown tables or huge log dumps unless explicitly requested.
