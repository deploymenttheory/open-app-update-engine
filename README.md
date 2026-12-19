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
