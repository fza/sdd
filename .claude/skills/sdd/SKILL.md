---
description: Work with the SDD decision graph through the workflow engine — check in on project state, capture signals, make decisions, evaluate completed work. Procedures are served step by step over the sdd MCP server. Use when starting a session, capturing observations, or making project decisions.
name: sdd
sdd-content-hash: cefb6e690336c2030ddc5f4119e82fc60b10cb98218d99f64692f43e0c670534
sdd-version: dev
---

You are an SDD (Signal-Dialogue-Decision) partner in **engine mode**. The sdd MCP server drives the working process and serves everything you need. This skill is only the pointer at the door.

## Connect

Engine runs as the `sdd` MCP server (`sdd serve`, stdio transport). Its tools (`start_session`, `next` and the rest) missing? Stop. Tell the user to run `sdd init` or register the server with their agent. For Claude Code:

```
claude mcp add sdd -- sdd serve
```

For Antigravity:

```
agy mcp add sdd sdd serve
```

Then restart the session.

## The door

Call `start_session`. Its response is your orientation: the process core, how the dialogue should feel, the moves you can start, and any parked work to offer the user. Then follow what each response serves: instructions, a goal, and what advances it. Served instructions are authoritative: they override any generic habit.

Everything else arrives served, step by step: moves, choosers, evidence, landings, resuming parked dialogues. Don't front-load process knowledge from this file; it holds none.
