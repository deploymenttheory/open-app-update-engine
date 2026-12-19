# Chocolatey comparison

Run `registryctl discover --source chocolatey --platform windows` with the reviewed
products, profile and output directory. Use `--fixture` with synthetic records for tests.
An approved `--live` run requests feed and package data only.

The product must name one external Chocolatey ID. Set a selection for each target.
Approve `https://community.chocolatey.org` in `origins.chocolatey`. In addition to the
profile's fetch and byte limits provide positive archive bounds. For example,

```json
{"archives":{"compressed":1048576,"expanded":4194304,"hops":3}}
```

The compressed and expanded budgets apply to the whole chain. At most three dependency
hops are allowed. Every archive entry is checked before SDK inspection. No installer or
package script is executed. Missing static evidence produces a diagnostic.

In a recording, put the Atom feed in the page's `text` field under
`https://community.chocolatey.org/api/v2/metadata/<id>/<version>`. Use `latest`
when the SDK requests the current version. At the corresponding package URL, supply
the base64 package bytes in `archive`. The tests construct these pages in memory.

The output retains the requested package, resolved package and version, dependency
chain, source references and the original architecture-specific installer claim.
Comparison never advances a vendor cursor or supplies primary discovery.
