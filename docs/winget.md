# WinGet installer discovery

Run `registryctl discover --source winget --platform windows` with products,
a reviewed profile, an output directory and a local fixture. Declare
`https://github.com` in `origins.winget`. Each selection is keyed by
product/channel/platform/artifact and requires an explicit `locale`.

A derived feed sets `strategy` to `derived`, `params.catalogue` to `winget`
and `params.id` to the package identifier. It selects the current indexed
version. A comparison uses the product's single external WinGet ID. To query
an exact comparison version set `exact_version` on that target's selection.
The index supplies the current version first and preserves it in provenance.
A missing exact version reports the current version without selecting it.

The file must match architecture, installer type, scope and locale after
applying manifest defaults. Ambiguous variants produce no claim. A result
retains the original URL, SHA-256 and the checked out Git commit.

For offline replay, the page keyed by `https://github.com/microsoft/winget-pkgs`
contains a 40-character lowercase Git commit in `commit` and a `files` map
from repository-relative paths to YAML text. Include version and installer
manifests. See TestWinGetVariant for a synthetic tree.

An explicitly approved live run uses a single temporary depth-one checkout
and a shared index, with refresh disabled. The worker closes the SDK and
removes that checkout when discovery finishes.
