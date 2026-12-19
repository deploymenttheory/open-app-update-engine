# Open App Update Engine

`registryctl` is the command-line worker for the
[Open App Update Registry](https://github.com/deploymenttheory/open-app-update-registry).
It runs as a short-lived process in a pipeline or on a developer machine.
The first release provides command help, version reporting and cancellation.
Collection and publication commands are tracked in the [implementation backlog](https://github.com/deploymenttheory/open-app-update-engine/issues/1).

## Build and run

Use Go 1.27 or later. Run these commands from the repository root on macOS or Linux.

```sh
go build -o bin/registryctl ./tools/registryctl
./bin/registryctl --help
./bin/registryctl --version
```

On Windows, build with `go build -o bin/registryctl.exe ./tools/registryctl`.
A source build reports the module build version when available.
GoReleaser injects the packaged version. An unknown flag or command exits unsuccessfully and writes a diagnostic to stderr.
Ctrl+C cancels the running command through its context.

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
