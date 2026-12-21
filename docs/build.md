# Build an unsigned preview

Use `registryctl build` after [appending release revisions](append.md).
This offline step reads completed records, joins native checks and creates
a self-contained directory for a local reader. It makes no requests to
the advertised URLs. Treat the output as untrusted.

## Inputs

Choose a stable copy of the private workspace containing all record years.
Stop appending to it during the build. The workspace can also be a copy of
an earlier generation with its Index and freshness file intact. Retain
earlier generations separately. Choose a new destination for every build.

Save the following as `build.json` and supply the actual Product commit,
times, sequence and HTTPS site root. The root includes any hosting subpath
and ends in a slash. The worker appends `v0/builds/<sequence>/` for views
and `records/<year>/` for inventories.

```json
{
  "schema": "build/v1",
  "workspace": "build/workspace",
  "generated_at": "2027-01-02T12:00:00Z",
  "expires_at": "2027-01-03T12:00:00Z",
  "sequence": 43,
  "products_commit": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "comparator_revision": 1,
  "base_url": "https://registry.example/",
  "observations": [],
  "evidence": [],
  "notices": []
}
```

- Put final `inspect.json` observations in `observations`. Use the inspection
  output containing `metadata.evidence`, never the one-use file handoff.
- Supply additional complete v0 Evidence documents in `evidence`. The
  worker preserves the original statement on an identical recheck and
  advances its confirmation time in `freshness.json`. A new attempt that
  times out leaves the last conclusive failure flags in effect.
- Supply new v0 Notices in `notices`. Retained notices already in the
  workspace are read automatically. A reinstatement must identify an
  earlier withdrawal on the same product by its exact canonical digest.

## Review profile

Keep the profile under review independently of job inputs. Use `grouping`
for products spanning platforms. Each new notice requires an entry in
`reviews` mapping its full canonical SHA-256 to the exact `issued_by`
value. A signer transition must also reference both saved manifests.
Include the current Product in the reviewed tree.

If two checks could apply, the builder omits that check from the summary
and lists the ambiguity in the private report. To select one, key
`contexts` by the full discovery target and check name. Copy the entire
Evidence context, including the Product digest when applicable.

```json
{
  "grouping": {"google/chrome": "https://example.org/reviews/chrome"},
  "reviews": {},
  "contexts": {
    "google/chrome/stable/macos/pkg": {
      "notarization": {
        "target": "container",
        "tool": "spctl",
        "product_manifest_sha256": "73767b18543fde0e210a7c49f0b1885170b56fa7b7deb290d87ad085ddea578a"
      }
    }
  }
}
```

## Run and inspect

```sh
registryctl build --input build.json --profile build-profile.json \
  --products ../open-app-update-registry/products --output build/preview-43 \
  > build/report-43.json
```

The private report includes `"trusted":false`, the sequence and any
ambiguous checks. It stays outside the generated directory. The worker
stages a complete tree and renames it into place after validation.

Run [preview verification](verify.md) against the complete output.
Start at `v0/index.json`. Resolve ProductView paths, ReleaseView paths
and the freshness file against the Index generation base. Each version
line pins its ReleaseView. A latest entry links to that same path.
Annual inventories pin the exact stored record bytes. The public tree
excludes private state, reviews, installers and detached signing bundles.

When building from a prior generation, increase the sequence and keep
the retained freshness file. Rechecks can refresh archived statements
without rewriting their year. A changed record that would modify a
closed inventory fails the build. Signing and distribution happen separately.
