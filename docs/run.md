# Run the four-target pilot

## Try the offline example

Use a clean checkout of the registry beside the engine. From the engine root
run the following commands in Bash. The generated inputs use synthetic
installer content and recorded versions. The worker never contacts a vendor
or invokes native package tools in fixture mode.

```sh
set -eu
go build -o bin/registryctl ./tools/registryctl
registry=../open-app-update-registry
export REGISTRY_PRODUCTS="$registry/products"
export RUNNER_TEMP="$(mktemp -d)"
out="$(mktemp -d)"
bin/registryctl dispatch --offline --run-id 42 \
  --engine-commit "$(git rev-parse HEAD)" \
  --products-commit "$(git -C "$registry" rev-parse HEAD)" \
  --correlation fc498949-12d7-4b46-9c3b-3c4c19b93d66 \
  --output "$out"
for platform in macos windows; do
  bin/registryctl run --expected "$out/dispatch.json" --fixture examples/pilot \
    --platform "$platform" --job-only --output "$out"
done
bin/registryctl build --input "$out/jobs" --expected "$out/dispatch.json" \
  --profile profiles/pilot.json --output "$out/preview/registry"
bin/registryctl verify --preview --input "$out/preview/registry"
cat "$out/preview/reports/summary.md"
cat "$out/preview/reports/summary.json"
echo "$out/preview"
```

Expect four file pins. The synthetic PowerShell MSI agrees with WinGet.
The Firefox Cask lags the primary feed. Missing catalogue recordings such as
Chocolatey appear as unavailable. No synthetic check counts as native evidence.
The worker records `fixture: true` and `trusted: false` in the report.
The preview uses sequence 1, an inert HTTPS base and a 24-hour lifetime.
Keep the two temporary directories private and discard them after evaluation.

To inspect just Firefox on macOS add `--product mozilla/firefox --platform macos`
to dispatch and run only the macOS iteration. For a single-platform plan,
omitting `--job-only` builds and verifies the local preview in the worker itself.
Use a fresh output directory for each selection.

## Select reviewed inputs

The manual workflow runs on engine main in a private repository. Anyone with
[repository read access](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/download-workflow-artifacts)
can download its Actions artifacts. While the engine is public the dispatch
job is skipped. A skipped run supplies no qualification evidence.

Only a maintainer-approved live pilot should request vendor files or use
hosted native runners. Use a fresh correlation UUID for the run name and
supply `products_commit` as 40 lowercase hex digits. The workflow checks
ancestry on registry main, reads only the two product files from that commit
and records the engine SHA, product SHA, run ID, target list, profile digest and canonical product
tree digest in a separate dispatch document. Local runs rely on the caller
to supply accurate Git IDs. The dispatch job passes the two YAML files as base64 job outputs.
Workers verify the canonical product tree and profile digest before collection.
They never check out the registry as executable code.

| Product | Stable macOS | Stable Windows | Comparison sources |
| --- | --- | --- | --- |
| Firefox | Universal PKG | x64 MSI | Cask on macOS, WinGet and Chocolatey on Windows |
| PowerShell | arm64 PKG | x64 MSI | WinGet and Chocolatey on Windows |

All three filters default to `all`. Choose a single product, platform or
source to narrow the selection. The `json` and `github` options select
only the respective vendor feed. A catalogue filter retains the applicable
vendor feed for comparison. An empty intersection fails dispatch.

## Inspect the private outputs and recover

The native jobs run independently. Each runs `registryctl run --live --job-only`
with its own platform and the dispatch document. For each target it invokes
`collect --output work` then `inspect --input work/collection.json --output work`
in a fresh temporary directory. Keep `RUNNER_TEMP` local to each job. Ensure the
runner discards it even after cancellation. No job executes a vendor installer.

- Only `jobs/<platform>/observations.json` travels from a successful worker
  to the aggregate job. Failed steps retain only `reports/summary.json` and
  `reports/summary.md`. Inspect the status and outstanding stage for each target.
- A failed feed leaves its cursor unchanged. Other targets still run. Pending
  means the worker could not bind a version. A hold requires investigation.
  A missing comparison stays visible. None of these outcomes proves vendor
  qualification. Keep the previous good preview separate.
- Aggregate checks require exactly the selected jobs, matching dispatch
  metadata, source assertions and target identities. The worker rechecks
  bindings and evidence, stages the tree and runs offline verification.
  Only a successful join creates a new preview directory. Never reuse a
  previous preview as evidence of a successful retry.
- Download `pilot-preview` within one day. Its root contains `registry/`
  and `reports/`. Look at `summary.json` for comparison verdicts and
  `verification.json` for integrity results. Only `registry/` is suitable
  for local website import. This workflow never signs or publishes a build.

On failure use a fresh dispatch after correcting the input or upstream issue.
The workflow scopes job artifacts to one attempt. A partial rerun cannot
reuse observations from a previous attempt. Preserve only the safe reports
when investigating failures. Never upload work directories or raw responses.
