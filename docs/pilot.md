# Qualify the four-target pilot

Qualification connects one approved workflow run, its private report and the
local website. It never installs software or publishes a snapshot. Only a
maintainer can approve runner costs, dispatch the live jobs and sign off results.

## Check the harness offline

```sh
go test -count=1 -v ./test/acceptance -run '^TestPilotMatrix$'
```

The test builds the CLI and uses controlled observations, comparison results
and synthetic signer evidence. It checks both a complete matrix and independent
failures. The test's `--fixture` flag requires an explicitly marked recording.
Neither this test nor the [offline walkthrough](run.md) qualifies a live run.

## Prepare the approved run

Use a private workspace with Bash, Git, GitHub CLI, jq, Go and the website's
supported Node.js release. Begin in a clean engine checkout with a clean
registry checkout beside it. Use the same shell throughout. Check the two
main revisions against the reviewed changes before dispatch. The engine must
be private for the workflow to run. Never post live findings in a public issue.

```sh
set -euo pipefail
umask 077
PUBLIC="$(cd ../open-app-update-registry && pwd)"
REPO=deploymenttheory/open-app-update-engine
test "$(gh repo view "$REPO" --json visibility --jq .visibility)" = PRIVATE
git fetch origin main
git -C "$PUBLIC" fetch origin main
ENGINE_SHA="$(git rev-parse origin/main)"
PRODUCTS_SHA="$(git -C "$PUBLIC" rev-parse origin/main)"
KEY="$(uuidgen | tr '[:upper:]' '[:lower:]')"
WORK="$(mktemp -d)"
git worktree add --detach "$WORK/engine" "$ENGINE_SHA"
git -C "$PUBLIC" worktree add --detach "$WORK/registry" "$PRODUCTS_SHA"
cd "$WORK/engine"
printf '%s\n' "$KEY" "$ENGINE_SHA" "$PRODUCTS_SHA" | tee "$WORK/inputs.txt"
```

Only after approval, submit **one** full dispatch. Omit filters so both native
jobs and every applicable comparison source are selected.

```sh
gh workflow run pilot.yml --repo "$REPO" --ref main \
  -f correlation="$KEY" -f products_commit="$PRODUCTS_SHA"
```

Wait for the run to appear. If listing is delayed repeat the lookup only.
Require exactly one match on the correlation UUID and the recorded engine SHA.
A missing or ambiguous match needs investigation.

```sh
RUN_ID="$(gh run list --repo "$REPO" --workflow pilot.yml --event workflow_dispatch \
  --limit 100 --json databaseId,displayTitle,headSha |
  jq -er --arg key "$KEY" --arg sha "$ENGINE_SHA" '
    [.[] | select(.displayTitle == $key and .headSha == $sha)] |
    if length == 1 then .[0].databaseId else error("expected exactly one run") end')"
gh run view "$RUN_ID" --repo "$REPO" --json url --jq .url | tee "$WORK/run-url.txt"
gh run watch "$RUN_ID" --repo "$REPO" --exit-status
gh run view "$RUN_ID" --repo "$REPO" --log > "$WORK/private-run.log"
gh run download "$RUN_ID" --repo "$REPO" --name pilot-preview --dir "$WORK/preview"
```

On failure, examine the safe diagnostic artifacts and the private job log.
A skipped job, missing download, timeout or unavailable source leaves the run
inconclusive. Keep previous runs separate. Never fill a missing target with an
example, another attempt or a different product revision.

## Verify exact files and native evidence

```sh
export REGISTRY_SNAPSHOT="$WORK/preview/registry"
go run ./tools/registryctl verify --preview --input "$REGISTRY_SNAPSHOT"
go run ./tools/registryctl qualify --input "$WORK/preview" \
  --products "$WORK/registry/products" --profile profiles/pilot.json \
  --engine-commit "$ENGINE_SHA" --products-commit "$PRODUCTS_SHA" \
  --run-id "$RUN_ID" --correlation "$KEY" > "$WORK/checked.json"
jq -r '.results[] | [.target,.version,.sha256,(.sources | tostring)] | @tsv' "$WORK/checked.json"
```

Inspect the archive inventory. Expect only registry JSON and the three report
files `summary.md`, `summary.json` and `verification.json`. Stop on unexpected
files, credentials, temporary URLs, logs or installer content. Keep all reports
and logs outside the site.

The checker matches the full dispatch, canonical product tree and profile. It
recomputes the registry integrity checks, rejects expired generations and joins
each bound outcome to a stable latest entry and its exact release file. Compare
the file SHA-256 with the digest inside the release. The version line's SHA-256
pins a JSON document and serves a different purpose.

| Product | macOS PKG and Team ID | Windows x64 MSI and signer organisation |
| --- | --- | --- |
| Firefox | universal · `43AQ936H96` | Mozilla Corporation |
| PowerShell | arm64 · `UBF8T346G9` | Microsoft Corporation |

Use the pinned manifests for signer policy. Signature evidence must identify
the same file, product manifest and native platform. On macOS inspect the
separate spctl assessment and stapler observation in the evidence records.
Their distinct contexts can leave the release's notarization summary empty.
A stapler observation alone cannot establish acceptance.

Compare Firefox against Cask on macOS and both products against WinGet and
Chocolatey on Windows. Review every verdict alongside the original vendor
statement. Lag, ahead and incomparable results remain visible for review.
A successful structural check cannot resolve a discrepancy, establish
publisher trust or replace maintainer approval.

## Compare the website

In the same shell, with the absolute snapshot path still exported, run

```sh
cd "$WORK/registry"
npm --prefix web ci --ignore-scripts
npm --prefix web run build
diff -r "$REGISTRY_SNAPSHOT/v0" web/dist/v0
npm --prefix web run preview -- --host 127.0.0.1
```

At the displayed localhost URL, filter by each product and platform. Follow
each of the four catalogue rows through its release to the raw JSON. Compare
the displayed architecture, version and full file digest to the checked report.
Confirm the API page resolves the same generation. Stop the server after review.

Record the run URL, UUID, run ID, both commits, profile digest, four outcomes,
verification and site results in [private issue #26](https://github.com/deploymenttheory/open-app-update-engine/issues/26)
only after confirming its visibility. Redact paths, raw responses and sensitive
URLs. Link separate upstream follow-ups. Keep the issue open until the maintainer
has reviewed the live evidence and all unresolved discrepancies.
