# Homebrew Cask discovery

Use `discover --source cask --platform macos` with a reviewed profile, the products
tree and either a fixture or explicitly approved live access. The adapter requests
only `https://formulae.brew.sh/api/cask/<token>.json` through the pinned Homebrew SDK.

Set `origins.cask` to `["https://formulae.brew.sh"]` and configure the target's
`selections` entry with an OS release name such as `sonoma` and a locale.
A recording uses the existing pages envelope. Key the page by that exact URL and
put the per-token API document under `body`. Use `status` for an HTTP error.

Comparison uses a single external Cask token and leaves vendor cursors alone.
A derived feed declares `strategy: derived` with `params.catalogue` set to
`cask` and `params.id` set to the token. Only a versioned URL on an approved
product host can advance that cursor. A rolling locator needs file evidence.

The SDK resolves the token and tap revision. The adapter overlays one applicable
OS and architecture variation. Ambiguous languages and variants fail closed.
The original response digest and tap revision identify the input independently
of the optional installer SHA-256. A missing SHA-256 or `no_check` conveys no
digest assertion. A missing Cask never triggers a Formula lookup.
