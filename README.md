# Open App Update Engine

`registryctl` is the command-line worker for the
[Open App Update Registry](https://github.com/deploymenttheory/open-app-update-registry).
It runs as a short-lived process in a pipeline or on a developer machine.
The worker provides command help, version reporting, job configuration and cancellation.
Collection and publication commands are tracked in the [implementation backlog](https://github.com/deploymenttheory/open-app-update-engine/issues/1).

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
An empty product array and empty filter strings mean all applicable values. The source filter names planned adapters.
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
