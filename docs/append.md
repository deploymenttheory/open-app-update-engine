# Append a release revision

Run `registryctl append` offline after [collection and inspection](collection.md)
and [source comparison](compare.md). Keep a persistent **private workspace**
on a local filesystem that supports file locks and hard links. Mount all
record years there. Jobs writing different copies of the workspace cannot
coordinate through the local lock.

## Prepare a batch

Use one product, channel and exact vendor version per batch. Each item pairs
a final observation with the JSON comparison for its first claim. When no
catalogue was queried, run `compare` with an empty `assertions` array.
Pass the same reviewed Product tree and profile to all commands.

For example, after inspecting a Windows installer, prepare a batch with a
fixed UTC issue time supplied by the pipeline.

```sh
jq -n --slurpfile obs build/result/inspect.json \
  --slurpfile report comparison.json --arg at "$ISSUED_AT" '
  {schema: "append/v1",
   key: {product: "vendor/app", channel: "stable", version: $obs[0].version},
   at: $at,
   items: [{observation: $obs[0], comparison: $report[0]}]}' > batch.json

registryctl append --products ../open-app-update-registry/products \
  --profile profiles/pilot.json --input batch.json --output build/workspace
```

Use the version established by the file for a rolling download. Preserve
the original discovery claims, including versions that differ from the
served installer. A pending or held item has no authority to create a
release. For a pin mismatch the collector clears the version. Supply the
exact prior version from the job's pin map as the batch key. The worker
checks the binding again before applying a review.

The command prints a summary such as
`{"revision":1,"held":0,"pending":0}`. A successful command can report
outstanding work. Revision zero means the workspace has no release for this
key. Keep the original input for retries. Rerun an interrupted batch to
finish staging or reconcile the cursor against the complete record.

## Review a changed digest

The current pin stays in force until the reviewed file
`build/workspace/reviews/replacements.json` includes an exact match.
Use a JSON array. This illustrative entry covers one Windows target.

```json
[
  {
    "reviewer": "example-maintainer",
    "reference": "review/123",
    "product": "vendor/app",
    "channel": "stable",
    "version": "102",
    "target": "vendor/app/stable/windows/msi-x64",
    "old_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
    "new_sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
  }
]
```

Restrict write access to reviews to trusted maintainers. Retry the observation
with the approved issue time. The approval only covers the specified change
of bytes. Native inspection and catalogue holds remain in effect.

## Inspect the results

- `records/<year>/manifests/<sha256>.json` retains canonical Product bytes.
- `records/<year>/releases/vendor/app/stable/102/r1.json` contains a complete
  release. Later revisions use their own UTC issue year. The writer refuses
  new records in a year older than the newest year present.
- `private/` holds the writer lock, staging files and per-release progress.
  Keep it and `reviews/` outside any publication.

Only the release file commits a new revision. A stopped job can leave an
unreferenced manifest. The reader checks canonical bytes, historical
manifest references, contiguous numbers and predecessor hashes across years.
Exact pins still address their original revision. This operation produces
unsigned local records. Native evidence, notices, views and publication are
separate steps.
