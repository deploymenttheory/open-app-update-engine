# Template

Describe this project in a sentence or two.

<!-- template:start -->
> [!NOTE]
> This is the starting point for new Deployment Theory repositories written in Go, with supporting scripts in Python. `bootstrap.py` removes this section.

## Create a repository

1. [Generate a repository](https://github.com/deploymenttheory/Template/generate) and clone it.
2. Create a branch, then preview the setup:

   ```bash
   git switch -c build/set-up-repository
   python3 scripts/bootstrap.py --kind library --package mypackage
   ```

3. If the preview looks right, run it again with `--apply`. This edits the files and changes the GitHub settings.
4. Run `make tools check`, commit, and open a pull request titled `build: set up repository`, which does not trigger a release.

Use `--kind cli` for a program. It keeps `cmd/` and the GoReleaser configuration, so every release gets binaries. Use `--kind library` for a module that other code imports.

Changing settings needs the [GitHub CLI](https://cli.github.com), signed in as a repository administrator. After setup, `main` accepts only pull requests that pass their checks. Some settings do not work on private repositories without a paid plan; the script lists any that failed and can be run again.

Not using Azure DevOps? Delete `.azuredevops/` and `.pipelines/`.

<!-- template:end -->
## Develop

You need Go, at least the version in [`go.mod`](go.mod), and Python 3.12 or later.

```bash
python3 -m venv .venv && source .venv/bin/activate
make tools   # install the pinned linters
make check   # run everything CI runs on your code
```

`make fmt` formats the code. `make help` lists the other commands. On Windows, use `python scripts/dev.py` in place of `make`.

## Pipelines

| Workflow | When | What |
| --- | --- | --- |
| [CI](.github/workflows/ci.yml) | Pull requests, `main` | Lints, builds and tests the Go and Python code, and lints workflows and docs |
| [PR Title Validation](.github/workflows/pr-title-validation.yml) | Pull requests | Checks that the title can be used in the changelog |
| [Dependency Review](.github/workflows/dependency-review.yml) | Pull requests | Blocks new dependencies with known vulnerabilities |
| [Security](.github/workflows/security.yml) | Pull requests, `main`, weekly | Runs `govulncheck` and CodeQL |
| [release-please](.github/workflows/release-please.yml) | `main` | Keeps a release pull request open, and tags the release when it merges |
| [Release binaries](.github/workflows/release.yml) | After a release | Builds and attaches binaries if there is a `.goreleaser.yaml` |
| [Stale issues](.github/workflows/stale.yml) | Daily | Closes issues after 37 days without activity |

Pull requests run only the CI jobs that their changes can affect. [`.pipelines/`](.pipelines) runs the same checks in Azure DevOps.

## Contribute

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security problems as described in [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
