---
title: Graph schema
description: What the graph schema version means, how sdd summarize --all fills missing titles, and when sdd fills them on its own.
---

`.sdd/meta.json` records the graph's schema version. A binary whose schema is newer than the graph's keeps writing at the graph's schema; a graph newer than the binary is refused until sdd is upgraded.

The graph schema is 1. An entry's `title` is optional at schema 1: older binaries ignore it. A new entry's title is its body's opening `# ` heading, which sdd also stores as `title`; a listing shows the summary's first sentence for an entry with neither. `sdd summarize --all` fills the missing titles: it states what the fill costs in model calls and runs. An entry that already has a summary keeps it, and the title comes from a title-only call. On a terminal a progress bar counts the filled entries; otherwise each entry gets its own line. An interrupted fill continues on the next `sdd summarize --all`.

sdd fills missing titles on its own only where [`titles.backfill`](/sdd/reference/configuration/#titles) is `true`: each start of `sdd serve` titles the 10 newest untitled entries in the background. The switch is off by default. A run that fails is served to every session as a notice until a later run succeeds.
