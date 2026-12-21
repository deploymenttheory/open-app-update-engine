# Verify a local preview

Run the verifier on a complete, isolated [build output](build.md).
It expects a generation directory containing both `v0/index.json` and
`records/`. Keep job inputs, reports and credentials outside that directory.

```sh
registryctl verify --preview --input build/preview-43
```

The command reads local files only. The URLs in the Index describe the
layout and are never fetched. Successful verification prints one JSON
object to stdout. For example, a preview inside its validity period gives

```json
{
  "trusted": false,
  "sequence": 43,
  "expired": false,
  "warning": "unsigned preview is untrusted and has no authenticated origin"
}
```

An expired preview can still be inspected. At or after `expires_at` the
report contains `"expired":true` and a historical inspection warning.
Reject it for current selection. A generation dated in the future fails
verification.

## What the result means

The verifier checks canonical JSON, schemas, exact annual inventories,
record digests, revision chains and retained Product manifests. It follows
the Index pins to freshness and ProductViews, then the version lines to
ReleaseViews. It reconstructs checks, flags, notices, version order and
latest entries from the records. Where multiple check contexts apply, a
published statement must match an applicable recorded context and its
latest attempt. The private review profile stays outside the generation.

A missing file, unexpected file, symlink, mixed generation or failed
comparison produces a nonzero exit status and an error on stderr. The
command leaves the input untouched. The verifier reads the JSON tree into
memory, so use it on bounded local pilot outputs.

The `--preview` flag is required. An internally consistent replacement can
pass every check. The command cannot authenticate the publisher, confirm
review authority or establish that this sequence is the newest one.
Never use this result to authorize installation or publication.
