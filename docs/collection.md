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
registryctl collect --input job.json --output build/job --platform windows \
  --products ../open-app-update-registry/products --profile profiles/pilot.json \
  --max-bytes 536870912 --timeout 2m
registryctl inspect --input build/job/inspect.json --output build/result --platform windows \
  --products ../open-app-update-registry/products --profile profiles/pilot.json
```

`collect.json` contains source claims, hashes, availability and the binding status.
A changed pin or mismatched versioned checksum puts the file on hold. A rolling file
without an authoritative digest remains pending until inspection establishes the version.
A bound file still requires native checks before publication. No step executes the installer.

A successful transfer eligible for inspection also creates a private `inspect.json`
handoff with a one-use file token valid for 30 minutes. Inspection rechecks SHA-256,
then removes the temporary file whether the inspector succeeds or fails. Native inspectors
are registered per platform in follow-up changes. An unavailable inspector fails closed.
A successful inspection writes the final observation to the second output directory.
