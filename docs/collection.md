# Collect and inspect a target

A pipeline processes one selected target per output directory. Give the worker a private
`RUNNER_TEMP` directory that the runner removes at job exit, including cancellation.
Use the same directory for both steps. Keep the handoff and observations private.

## Input

Build `job.json` from the reviewed checkout and its discovery results. Set `schema` to
`artifact/v1`, `run` to the pipeline run ID, `commit` to the 40-character registry
commit, and `profile` to the discovery profile SHA-256 reference. Put the selected
discovery result objects in `claims`. They must identify one target and locator.
For rolling files retain all original feed claims. The worker fetches the file once.

Supply `pins` as a map from raw version to existing SHA-256 where available.
Only set `checksum` for a verified vendor source. Use its exact claim reference
or the manifest's checksum URL or `owner/repo/asset` name. Explicitly unsigned
products require the named vendor checksum. Never mark a hosting digest as vendor evidence.

## Steps

The first command requests the selected installer over HTTPS. Use only for approved runs.

```sh
registryctl collect --input job.json --output build/job --platform macos \
  --products ../open-app-update-registry/products --profile profiles/pilot.json \
  --max-bytes 536870912 --timeout 2m
registryctl inspect --input build/job/collection.json --output build/result --platform macos \
  --products ../open-app-update-registry/products --profile profiles/pilot.json
```

`collect.json` contains source claims, hashes, availability and the binding status.
A changed pin or mismatched versioned checksum puts the file on hold. A rolling file
without an authoritative digest remains pending until inspection establishes the version.
A bound file still requires native checks before publication. No step executes the installer.

A successful transfer eligible for inspection also creates a private `collection.json`
handoff with a one-use file token valid for 30 minutes. Inspection rechecks SHA-256 and the canonical Product digest,
then removes the temporary file whether the inspector succeeds or fails. An unavailable
inspector fails closed.
For compatibility, collection also writes the same single-use handoff to `inspect.json`.
A successful inspection writes the final observation to the second output directory.

## macOS flat packages

Run both commands on the same macOS worker with Xcode command line tools.
The first inspector supports `pkg` containers with a Developer ID signing policy.
It uses `go-macos-pkg` v0.8.0 to read the XAR table of contents, Distribution
or PackageInfo and the stapled ticket. The table and each XML document have
a 2 MiB limit. The ticket reader sees at most the last 1 MiB. The inspector
does not extract payloads or run scripts.

The Distribution product version takes precedence. Otherwise, exactly one
component must supply a version. The field `pkg.version` supports a reviewed
`version_from` capture pattern. The observation retains the original
`package_version` alongside the value used for binding.

The worker checks the installer certificate chain with `pkgutil` and evaluates
the container with `spctl`. Signature validity and Team ID matching are separate
facts. With `notarized: true`, acceptance must come from Notarized Developer ID.
Other assessments and the separate `stapler validate` result are observations
only. Ticket presence alone cannot establish acceptance. Evidence records in
`metadata.evidence` identify the file digest, Product digest, runner, OS build,
worker version and time. Policy conflicts hold the observation. An unreadable
package or unavailable tool fails inspection.

## Windows MSI packages

Use the same handoff with `--platform windows` on a Windows worker. The
inspector opens the Windows Installer database in read-only mode, reads
ProductVersion, ProductCode, UpgradeCode (when present) and Manufacturer,
then runs Get-AuthenticodeSignature on the container. It never installs the
package or runs custom actions. The signer organisation comes from the
certificate. The publisher comes from the MSI.

Use `version_from.field` set to `msi.product_version` or `msi.comments`.
For comments the worker checks ARPCOMMENTS, Comments and the summary
comments in that order. An optional pattern must capture a single value
exactly once. Keep the raw build in `package_version`. A rolling download
without a reviewed mapping or vendor digest stays pending. A mismatched
signer or invalid signature holds the observation. A timeout or incomplete
tool result stops the inspection without writing a positive claim.
