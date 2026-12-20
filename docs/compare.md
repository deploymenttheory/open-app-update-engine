# Compare installer assertions

Run one offline comparison per selected installer. Use the same Product tree
and exact profile bytes as discovery.

```sh
registryctl compare --products products --profile profiles/pilot.json \
  --input job.json --format json > comparison.json
registryctl compare --products products --profile profiles/pilot.json \
  --input job.json --format table
```

Copy one complete candidate from the discovery output into `selected`.
Use a direct vendor candidate or a candidate from a declared derived WinGet
or Cask feed. Keep the original role, target, observation time, profile
digest, source, reference and provenance. The command leaves the candidate
and discovery cursor unchanged.

For example, given single-candidate vendor and WinGet reports, build a job
that also records a failed Chocolatey lookup.

```sh
jq -n --slurpfile vendor vendor.json --slurpfile winget winget.json '
  {selected: $vendor[0].feeds[0].candidates[0],
   assertions: [
     {catalogue: "winget", claim: $winget[0].feeds[0].candidates[0]},
     {catalogue: "chocolatey", failure: "timeout"}
   ]}' > job.json
```

Each assertion names a registered catalogue and contains exactly one
`claim` or `failure`. Use a short diagnostic for failures and keep logs
and credentials out of the job. The report retains the original assertions.

| Verdict | Meaning |
| --- | --- |
| `lag` or `ahead` | The catalogue reports an older or newer version under the channel scheme. |
| `missing` or `unavailable` | A claim lacks an endpoint or observation, or the lookup failed. |
| `incomparable` | The identity, version, profile, locator or digest does not support a comparison. |
| `agree` | The selected file and a catalogue have equal digest bytes under the same algorithm. |
| `conflict` | The same file has contradictory values for one digest algorithm. |

The worker checks the reviewed external mapping, product, channel, platform,
artifact, architecture, format, scope and selected locale. It resolves raw
catalogue versions using the target's reviewed `versions` map. Before any
download, a digest comparison also requires the exact same installer URL.
Two secondary claims that conflict can trigger a hold even without a vendor
digest. Shared source references, endpoints or explicit `provenance.upstream`
values are marked `shared`. Catalogue counts never increase confidence.

A completed comparison exits successfully even when `hold` is true.
The pipeline must route holds to review before admitting a release.
