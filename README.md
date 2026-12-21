# Open App Update Engine

`registryctl` is the command-line worker for the
[Open App Update Registry](https://github.com/deploymenttheory/open-app-update-registry).
It runs as a short-lived process in a pipeline or on a developer machine.
The worker provides command help, version reporting, job configuration and cancellation.
Try the [four-target pilot](docs/run.md) offline with the Firefox and PowerShell examples.
See [pilot qualification](docs/pilot.md) to check a private run against the site.

## Build and run

Use Go 1.27.5 or later. Run these commands from the repository root on macOS or Linux.

```sh
go build -o bin/registryctl ./tools/registryctl
./bin/registryctl --help
./bin/registryctl --version
```

On Windows, build with `go build -o bin/registryctl.exe ./tools/registryctl`.
A source build reports the module build version when available.
GoReleaser injects the packaged version. An unknown flag or command exits unsuccessfully and writes a diagnostic to stderr.
Ctrl+C cancels the running command through its context.

## Inspect a job offline

Run `registryctl config` to print one JSON object to stdout. Use `--format table` for a readable list.
An invalid setting exits unsuccessfully with a diagnostic on stderr. Only the settings below are printed.
Keep credentials out of job settings and paths.

Flags override environment variables, which override the YAML file and then defaults.
The worker reads a file only when selected with `--config` or `REGISTRY_CONFIG`.
For each row use the YAML key as a flag with two leading dashes.

| YAML key | Environment variable | Default | Values |
| --- | --- | --- | --- |
| products | REGISTRY_PRODUCTS | products | Product tree path |
| product | REGISTRY_PRODUCT | All | List of vendor/product IDs |
| platform | REGISTRY_PLATFORM | All | macos, windows |
| channel | REGISTRY_CHANNEL | All | Channel ID such as stable |
| source | REGISTRY_SOURCE | All | json, github, winget, cask, chocolatey |
| output | REGISTRY_OUTPUT | build | Job output directory |
| format | REGISTRY_FORMAT | json | json, table |

A selection replaces the whole list. Repeat `--product` on the command line or separate environment IDs with commas.
An empty product array and empty filter strings mean all applicable values. The source filter selects an adapter.
Inspecting settings never contacts a vendor.

Save this example as `job.yaml` and run the commands below.

```yaml
product:
  - mozilla/firefox
  - microsoft/powershell
channel: stable
platform: macos
```

```sh
./bin/registryctl config --config job.yaml
REGISTRY_PLATFORM=windows ./bin/registryctl config --config job.yaml --format table
./bin/registryctl config --product mozilla/firefox --product microsoft/powershell
```

## Validate local manifests

Point the worker at a local checkout of the registry. The command validates complete v0 Product
documents and reports the selected product IDs. No vendor access is needed.

```sh
./bin/registryctl validate --profile profiles/pilot.json --products ../open-app-update-registry/products
./bin/registryctl validate --profile profiles/pilot.json --products ../open-app-update-registry/products --product mozilla/firefox --format table
```

Validation checks the entire collection before filtering the reported IDs. Keep each manifest under
`<vendor>/<product>.yaml` or the equivalent JSON path. Applications offered on both platforms need
reviewed grouping evidence. The [pilot profile](profiles/pilot.json) shows how to map each product
ID to a publisher reference. Supply `--history <directory>` to check retained manifests for reserved
IDs. Without it, the command writes a warning to stderr and checks the current tree only.

The revision 1 comparator preserves raw labels. It uses numeric dotted components, consistent
calendar precision or SemVer precedence. Tied maxima have no latest entry. For opaque labels,
only a unique newest vendor marker can select a release. Withdrawing it leaves no fallback.

The [input pins](internal/registry/testdata/v0/source.json) identify the exact public commit, checksums and
generator revision. After reviewing changes to the [public contract](https://github.com/deploymenttheory/open-app-update-registry/tree/d522bda7b4c4b4d7e21a95245841cb12e93e3377/docs/v0),
update the pinned files and checksums together. Run `make generate` twice and review the generated diff.
The build checks for drift without writing files. The schema validates each complete document before decoding
the generated Go models. Signature inputs use the original JSON data with RFC 8785 canonicalisation.
Keep version-like strings and timestamps quoted in YAML. Selectors are parsed for explicit locator conflicts. The collector must also check each resolved URL.

See [collect and inspect a target](docs/collection.md) for the private file handoff and version binding rules.

## Replay source discovery

The `sources` command lists the wired capabilities. JSON supports offline replay and opt-in HTTPS discovery.
[WinGet discovery](docs/winget.md) selects installer variants for comparison or explicitly derived feeds.
See [build an unsigned preview](docs/build.md) to generate the offline registry tree and inspect its Index.
Then [verify the local preview](docs/verify.md) before handing it to a reader.

See [append a release revision](docs/append.md) for offline batches, review holds and historical pins.

See [compare installer assertions](docs/compare.md) to review catalogue lag, unavailable sources and digest conflicts.
Run these commands from the engine root with the public registry checked out alongside it.

```sh
go build -o bin/registryctl ./tools/registryctl
./bin/registryctl sources
./bin/registryctl discover --source json --product mozilla/firefox \
  --products ../open-app-update-registry/products --profile profiles/pilot.json \
  --fixture examples/firefox.json --output build/firefox
```

The [synthetic recording](examples/firefox.json) sets Firefox to 120.0. A fresh run selects
one universal macOS PKG and one x64 Windows MSI. The URLs are candidate claims only.
Replay makes no network requests and downloads no installers. Use `--format table` to see
target, version and URL. The default JSON includes observation time, current marker, original
digest when supplied, source reference and the SHA-256 of the exact profile bytes.

Repeat the command with the same output directory to resume. A repeated listing emits no new
candidates. Use a different output directory to compare two fresh runs. Each feed replaces
one private state file under
`<output>/discovery/<vendor>/<product>/<channel>/<platform>/<feed>.json`.
Use one writer at a time per feed. The cursor tracks the newest version per target.
New candidates enter the pending list until binding or removal from the listing. An empty
response preserves state. A malformed page fails that feed and the command exits nonzero.
Successful sibling feeds still save their results and appear on stdout.

### Collector profile

The [pilot profile](profiles/pilot.json) pins policy `json-v1`. This revision uses cel-go
v0.29.2 with standard CEL, Strings 5, Regex 0, Optional types 2, Lists 3 and Bindings 1.
It has no network functions or built-in selector. The JSON strategy requires a manifest
selector. The parser allows 8,192 code points, recursion depth 64 and eight recovery attempts.
The lists range limit is 4,096 and string formatting precision is limited to 100.
The variables are `doc` (dynamic JSON), `final_url` (string), `params` and `headers`
(string maps). This revision exposes no response headers. Change the revision and replay
the examples when changing the module, strategy or expression environment.

- Set positive per-feed limits for fetches including redirects, completed pages, total
  recorded response bytes, candidates and CEL evaluation cost. The local profile and
  recording envelopes are capped at 1 MiB and 32 MiB respectively.
- Approve HTTPS feed origins by strategy and download hosts separately in the Product.
  Record pages by absolute URL under `pages` with a top-level RFC 3339 `seen_at`.
  Each page contains a JSON `body` and optional absolute `next`, or a `redirect`.
  Leave sensitive headers out of recordings. A missing page aborts that feed.
- Key `selections` by `vendor/product/channel/platform/artifact`. For feeds with variants,
  filter rows in CEL using explicit `params.locale` and `params.os` matching the reviewed
  selection. The optional `versions` map translates exact source labels to product versions.
  The result retains the original labels in `reported_versions`.
- A rolling recording needs a `served` map from artifact ID to the observed file version.
  Use synthetic observations for tests. Only the served version advances the rolling cursor.
  Opaque channels require a unique vendor current marker. A tied initial maximum fails closed.
- The source reference hashes the selector inputs, visited addresses, response body digests
  and served versions in traversal order. Keep recordings, profiles and worker state together
  for replay. These are private inputs and work files.

### Vendor JSON

To check Firefox without contacting Mozilla, set `--products tools/registryctl/testdata/firefox`
in the replay command above. Its manifest mirrors the public Firefox selectors. The recording
includes a newer beta so the test can verify that both platforms use the stable field.

For a maintainer-approved live run, replace `--fixture examples/firefox.json` with `--live`
and keep `--source json`. Use a separate output directory. The adapter reads only approved
feed origins with a 30-second request deadline. Redirects, partial responses and incomplete
JSON fail that feed. The worker never follows candidate URLs during discovery.

## Development

Use Python 3.12 or later for the repository checks.

```sh
python3 -m venv .venv
source .venv/bin/activate
make tools
go test -count=1 -v ./...
make check
```

See the [worker design](docs/adr/0001-worker.md), [glossary](GLOSSARY.md),
[contributing guide](CONTRIBUTING.md) and [MIT licence](LICENSE).
