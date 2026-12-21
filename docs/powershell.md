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
between both platforms. A failed history read stops both selectors for the
invocation. Keep the previous cursor until every page has been read.

## History limits

GitHub can return links using the repository name or its numeric ID
`49609581`. The worker requires the approved HTTPS endpoint, 30 releases
per page and consecutive page numbers. A skipped page or a second next link
invalidates the history.

The reviewed profile allows 16 pages and 16 requests. Each decoded body
is limited to 8 MiB by `limits.bytes`. The complete GitHub history uses
`limits.github_bytes`, capped at 16 MiB. Eight observed pages totalled
11,315,892 bytes, with the largest under 2 MiB. The separate limit leaves
room for growth while retaining the per-request cap. Omitting the GitHub
limit uses `limits.bytes` for the whole history as well.

Live responses and recorded pages count the JSON body once per page.
The recording envelope has a separate 32 MiB file limit. Other sources
retain their original limits. A profile change alters the profile digest,
so generate a fresh dispatch before collecting observations.
