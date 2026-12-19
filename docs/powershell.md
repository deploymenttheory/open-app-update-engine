# PowerShell discovery

Run this from the engine root for a fully offline replay.

```sh
go run ./tools/registryctl discover --source github --product microsoft/powershell \
  --products tools/registryctl/testdata/powershell --profile profiles/pilot.json \
  --fixture examples/powershell.json --output build/powershell
```

The example uses synthetic release IDs, SHA-256 values and dates. Use a fresh output
directory to repeat the initial selection. Expect a 7.6.0 macOS arm64 PKG and a
Windows x64 MSI. The optional candidate digest comes from the named entry under
the release body's SHA256 Hashes heading. The separate evidence fields retain the
hosting digest, tag, release ID, body hash and asset name. An absent vendor checksum
leaves the version-specific reference available.

For a maintainer-approved GitHub run use the public registry products and replace
the fixture argument with `--live`. The worker reads anonymous release pages from
the PowerShell repository, rejects redirects and shares one successful recording
between both platforms. Use reviewed limits sized for the whole response. The
small replay profile will fail closed if a page or the entire listing exceeds its
limits. A failed or incomplete listing never advances the affected feed cursor.
