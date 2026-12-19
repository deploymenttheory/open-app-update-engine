# Contributing

Thank you for helping. Please follow the [code of conduct](CODE_OF_CONDUCT.md).

## Report a problem or suggest a change

Open an [issue](https://github.com/deploymenttheory/Template/issues) using one of the forms. Do not report security problems there; see [SECURITY.md](SECURITY.md).

Issues close after 37 days without activity. Issues labelled `pinned` or `security`, and those with an assignee or milestone, stay open.

## Open a pull request

1. Set up your environment as described in the [README](README.md#develop).
2. Make the change, with tests.
3. Run `make fmt check`.
4. Open a pull request with a title in the format below.

`CI passed` must be green before you can merge. The Go linter fails a pull request only for issues that it adds.

## Pull request titles

Pull requests are squash-merged, and the title becomes the commit message. release-please reads it to choose the next version and write the changelog, so titles follow [Conventional Commits](https://www.conventionalcommits.org):

```text
type(optional scope): description
```

| Title | Release after 1.0 | Release before 1.0 |
| --- | --- | --- |
| `fix: correct query timeout` | Patch | Patch |
| `feat(api): add new endpoint` | Minor | Minor |
| `feat(api)!: remove old endpoint` | Major | Minor |
| `refactor: simplify retry logic` | Patch | Patch |
| `chore(deps): update modules` | Patch | Patch |
| `docs: explain authentication` | None | None |

`perf` and `revert` also release a patch. `style`, `test`, `build` and `ci` do not trigger a release.

Do not edit `CHANGELOG.md` or create tags by hand. To release, merge the pull request that release-please keeps open.
