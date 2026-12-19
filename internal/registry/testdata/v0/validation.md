# Validating registry data

The [specification](../schema-v0.md) defines the behaviour of a registry. The [bundled JSON Schema](registry.schema.json) has one dispatch rule over the seven kinds, with supporting definitions in `$defs`. Validate a whole document against the root. Use the definitions for diagnostics and code generation. `FreshnessMap` describes the freshness file, which is not a document kind.

## Run the schema tests

Use Node.js 22 or later. Run `npm --prefix contract ci --ignore-scripts` once to install the locked dependencies.
Run `npm --prefix contract test` offline to check the documents, mutations, and the four committed preview files.
After intentionally revising the linked examples, run `npm --prefix contract run preview`, review the generated JSON and repeat the tests.

## Check the fixtures with Python

[Cases](cases.json) contains independent examples and one snapshot. The snapshot consists of `product`, `release`, the checks embedded in `release_view`, `product_view`, `index` and the freshness file under `auxiliary`. The withdrawal and
replacement are later events. The product and artifact identifiers are illustrative. The fixture hashes for the documents are linked, while the binary digests, inventory roots and Git commit are placeholders.
Do not fetch the example URLs.

`rolling_lag` files a rolling download under the version the file states while its feed claims a newer one. The three `opaque_` cases show a latest entry taken from a vendor's current marker. Their ReleaseView digest is a placeholder.

Use Python 3.12 or later with `jsonschema[format-nongpl]` 4.26 installed. Run the following from the repository root. It works offline and makes no changes. Other implementations can consume the same vectors.

```bash
python3 - <<'PY'
import hashlib
import json
from copy import deepcopy
from pathlib import Path

from jsonschema import Draft202012Validator, FormatChecker

root = Path("docs/v0")
schema = json.loads((root / "registry.schema.json").read_text())
cases = json.loads((root / "cases.json").read_text())
Draft202012Validator.check_schema(schema)
validator = Draft202012Validator(schema, format_checker=FormatChecker())
valid = cases["valid"]
for document in valid.values():
    validator.validate(document)

def key(parent, part):
    return int(part) if isinstance(parent, list) else part

for mutation in cases["invalid"]:
    document = deepcopy(valid[mutation["case"]])
    parent = document
    for part in mutation["path"][:-1]:
        parent = parent[key(parent, part)]
    last = key(parent, mutation["path"][-1])
    if "value" in mutation:
        parent[last] = mutation["value"]
    else:
        del parent[last]
    if validator.is_valid(document):
        raise ValueError(f"Accepted invalid mutation {mutation}")

# Only for these fixtures with ASCII keys and small integers. Use JCS in production.
def digest(document):
    data = json.dumps(document, ensure_ascii=False, sort_keys=True, separators=(",", ":"))
    return hashlib.sha256(data.encode()).hexdigest()

def check(condition, message):
    if not condition:
        raise ValueError(message)

auxiliary = cases["auxiliary"]
freshness = auxiliary["freshness"]
Draft202012Validator(
    {"$ref": "#/$defs/FreshnessMap", "$defs": schema["$defs"]}, format_checker=FormatChecker()
).validate(freshness)

index = valid["index"]
views = {entry["path"]: entry["sha256"] for entry in index["views"]}
product = valid["product_view"]
release = valid["release_view"]
check(views == {"google/chrome.json": digest(product)}, "Index lists ProductViews only")
check(index["freshness"]["sha256"] == digest(freshness), "freshness file digest")
lines = {line["release"]: line["sha256"] for line in product["channels"][0]["versions"]}
check(valid["replacement"]["revision"]["previous_sha256"] == digest(valid["release"]), "chain")
check(valid["reinstate"]["withdrawal_sha256"] == digest(valid["withdrawal"]), "notice")
check(valid["gated"]["artifacts"][0]["product_manifest_sha256"] == digest(valid["manual_product"]),
      "manual manifest")
items = {(a["platform"], a["id"]): a for a in release["artifacts"]}
check(len(items) == len(release["artifacts"]), "duplicate artifact")
for latest in product["channels"][0]["latest"]:
    check(lines[latest["release"]] == digest(release), "ReleaseView digest")
    artifact = items[latest["platform"], latest["artifact"]]
    check(artifact["product_manifest_sha256"] == digest(valid["product"]), "manifest")
    check(latest["sha256"] == artifact["digests"]["sha256"], "pin")
    check(latest["revision"] == release["revision"]["number"], "revision")
    check(latest["basis"] == "computed", "basis")
    check(latest["checks"] == {k: v["result"] for k, v in artifact["checks"].items()},
          "summary")
    for name, evidence in artifact["checks"].items():
        check(evidence["subject"]["sha256"] == latest["sha256"], "evidence subject")
        checked = freshness.get(digest(evidence), evidence["checked_at"])
        check(artifact["last_checked_at"][name] == checked, "freshness")
        if name in ("signature", "notarization"):
            check(evidence["context"]["product_manifest_sha256"] ==
                  artifact["product_manifest_sha256"], "manifest context")
        if name == "availability":
            check(evidence["context"]["url"] == latest["url"], "availability context")
            check(evidence["availability"]["served_sha256"] == latest["sha256"], "served file")

lag = valid["rolling_lag"]
served = lag["artifacts"][0]
check(served["version_binding"]["observed_version"] == lag["version"], "file states the version")
check(served["sources"][0]["version"] != lag["version"], "feed claim kept as a source statement")

stated = valid["opaque_release"]["artifacts"][0]
entry = valid["opaque_view"]["channels"][0]["latest"][0]
check(stated["product_manifest_sha256"] == digest(valid["opaque_product"]), "opaque manifest")
check(any(source.get("current") for source in stated["sources"]), "vendor marker")
check(entry["basis"] == "vendor_stated" and entry["sha256"] == stated["digests"]["sha256"],
      "vendor-stated latest")
print(len(valid), "documents accepted,", len(cases["invalid"]), "mutations rejected, links OK")
PY
```

Each invalid case starts with a fresh copy of the named valid example. Walk the path through object keys and zero-based array positions. Assign the supplied value, or delete the final key when no value is given. The result must fail structural validation. The examples do not include live signatures, actual vendor binaries or real publication endpoints.

## Semantic validation

JSON Schema validates one document at a time. The following checks also need application logic and, where indicated, state from the entire registry.

| Boundary | Required checks |
| --- | --- |
| Ingress | Reject duplicate keys, ambiguous YAML coercion and non-JSON values before conversion. Check UTC timestamps and dates with format assertions. Preserve the raw version and validate numeric limits. Canonicalise the JSON data model, including extensions. |
| Product collection | Match path to ID. Reserve historical IDs, reject dangling suite members, cyclic membership or moves, and undeclared identity overlaps in either direction. Require positive grouping evidence when the platforms are disjoint. |
| Feed | Require unique channel and feed IDs. Resolve the platform block and template. Reject duplicate artifact IDs per platform, implicit locale selection, conflicting locator sources and missing public download hosts. Validate every URL after selection and redirects. |
| Release | Enforce stable variant IDs, approved source, version binding, first-seen times, correct version keys, full predecessor chain, digest continuity and unique targets. A matching digest alone cannot establish publication rights or the app version. For a rolling locator the observed version must equal the release version, whatever the feed lists. |
| Evidence | Match the digest and typed context. Verify the declared algorithm and entry against the correct bytes. A successful availability check requires byte equality. Keep errors separate from conclusive changes. Compare notarisation only where the referenced manifest states `notarized: true`. |
| Notice | Resolve referenced products, records and manifests. Validate the target, issue order and review authority. An exact withdrawal can be cancelled only once. |
| View | Compare every projected value against the source records and the freshness file. Check the ReleaseView digest on every version line. Resolve path keys under the generation base. Require flag consistency, the `basis` that matches the channel's scheme and one unambiguous latest entry per eligible target. |
| Publication | Enforce unique paths and inventory years. Verify inventory contents, the freshness file digest, the product commit, generation and expiry ordering, clock bounds, record signatures, signer identity and client sequence history. |

## Stateful acceptance scenarios

Use these scenarios when implementing collectors, builders and readers. The fixture check above validates examples of the wire format and selected links. It does not exercise a running collector or a Sigstore service.

| Scenario | Expected outcome |
| --- | --- |
| A rolling URL yields 100 while the feed lists 101 and 102 | One fetch for that target. Record 100 if it is new, with the feed's claims as source statements. Neither 101 nor 102 receives a digest or a queue entry. |
| Arm64 arrives after x64 at the same version | A complete `artifact_added` revision carries both variants. Each file has its own first observation. |
| Identical release and variant acquire different bytes | Hold for review. On confirmation append `artifact_replaced`. A previous digest pin still resolves to the original record and never to the replacement bytes. |
| Two URLs serve identical bytes and one later changes | Only the changed locator loses its availability match. A subsequent timeout does not erase that failure. |
| A signer changes | Hold until the reviewed transition. Preserve old evidence with the old Product hash. Re-evaluate under the new context. |
| An unchanged recheck follows the year boundary | The original Evidence, bundle and archive root stay byte-identical. A new entry in the next generation's freshness file advances the displayed time. |
| A late revision or withdrawal affects last year’s release | Append to this year. Rebuild the current view and preserve the old generation. |
| A contributor supplies only a licensed digest | Require the portal route and contributor attribution. No public URL or registry inspection claim. |
| Ordered candidates tie | Keep distinct raw versions. Omit the ambiguous latest entry. Compare `1.0.0-rc.2` before `1.0.0-rc.10` and both before `1.0.0`. |
| A channel is opaque and its feed marks a current version | Publish that version as latest with `basis: vendor_stated`. Omit the entry if it is withdrawn. Never compute an order or fall back to an earlier marker. |
| Apple revokes a notarisation that the manifest states | Write a new `fail` statement with the raw assessment. The artifact gains `check_failed`. The earlier `pass` stays in the records. |
| A package states its version only in a non-standard field | Read it through the template's `version_from`. Keep the package's own version in `installs`. |
| An unsigned product names no checksum file | Reject the manifest. A digest computed by the hosting service does not satisfy the rule. |
| A client wants one ReleaseView | Verify the Index, then the ProductView against the Index, then the ReleaseView against its version line. Reject a ReleaseView whose digest the ProductView does not carry. |
| A client sees valid sequence 41 after accepting 42 | Reject 41 even before expiry. Reject a different signed digest under 42. Permit an identical unexpired replay of 42. |
| A feed includes multiple locales for a single ID | Enforce a reviewed selector. A conflicting duplicate fails the transaction regardless of source order. |
| A malformed candidate follows a valid candidate | No partial records or cursor movement for that feed. An independent feed may proceed. |
| Build twice using identical inputs, profile and timestamps | Canonical records and view digests match. Detached bundles may differ. |
| A new Index appears before its matching bundle is visible | Reject the mismatched pair and retry the entry point. Never mix view generations. |
| The highest version becomes unavailable | Keep it as latest while non-withdrawn. An unavailable artifact on one platform does not mark a different artifact unavailable. |
| A release uses the same file as another product | Apply a withdrawal only to the identified product, version and optional target. Reinstatement references the specific notice. |
