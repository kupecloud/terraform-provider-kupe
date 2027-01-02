---
title: "Testing"
description: "Two-layer test strategy for the kupe terraform provider — mock-backed acceptance tests for fast CI coverage, plus manual smoke against the live dev API for release validation."
owner: platform-team
lastReviewed: "2026-12-04"
---

## Overview

The provider has two test layers — one runs every PR, one runs once before each release.

| Layer | Lives in | Backed by | Speed | What it catches |
|---|---|---|---|---|
| Mock-backed acceptance | `internal/provider/*_test.go` | In-process stateful mock kupe API ([testutil_test.go](../internal/provider/testutil_test.go)) | ~seconds | Provider code: HCL→API translation, plan diffs, drift detection, ETag handling, schema, validators, import roundtrip |
| Manual smoke | `test/manual/` | Real deployed dev API + kupe-test tenant | ~10-15 min, human-driven | Mock drift from live contract, real auth/ratelimit, operator reconcile, the human-eye "this UX is weird" check |

```
                   confidence ↑
                              │  Manual smoke (real cluster)
                              │  Mock-backed acceptance (fast, deterministic)
                              │  Unit tests on helpers (provider_test.go, normalizeHost etc)
                              └──→ speed
```

There is no live-acceptance-test layer (the "automated `terraform apply` against real dev API" pattern). Rationale at the end of this doc.

## Layer 1 — mock-backed acceptance tests

Every resource has a `*_test.go` next to it that exercises full plan+apply+update+destroy lifecycle using `terraform-plugin-testing`'s `resource.UnitTest()` against an in-process stateful mock API. Fast, deterministic, runs on every PR.

### Run

```bash
make test                           # all tests
go test ./internal/provider/...     # only provider tests
go test -run TestAccCluster ./internal/provider/...   # narrow to one
```

### Terraform and OpenTofu runtime matrix

The existing gate workflow runs the complete unit and mock-backed acceptance suite on OpenTofu 1.11.0 and 1.13.13, and Terraform 1.11.1 and 1.17.3. Each entry invokes `.github/hooks/go-unit-tests.sh` with its exact CLI and provider registry host. The App tests check image resolution, moving tags, unchanged applies, state retention and rendered deployment warnings on each runtime.

For the same local matrix, set `TF_ACC_TERRAFORM_PATH` to the exact installed binary and `TF_ACC_PROVIDER_HOST` to `registry.opentofu.org` for OpenTofu or `registry.terraform.io` for Terraform, then run `.github/hooks/go-unit-tests.sh`. Record the actual binary version and result for each entry before claiming compatibility.

To bump a latest entry, verify the stable release and its published checksums, update the exact version in `.github/workflows/gates.yaml`, and update the default OpenTofu setup version there when applicable. Keep setup actions pinned by full commit SHA with their release tag in a comment. Update the version list on this page and run all four entries again. Changing a floor entry changes the supported minimum and needs an explicit compatibility decision.

The write-only secret tests inspect real saved-plan and state JSON, enforce the planned source version, and count PUTs across refused, uncertain and confirmed writes.

### Coverage today

| Resource | Test file | Lifecycle | Import | Notes |
|---|---|---|---|---|
| All eight taggable resources | [resource_tags_test.go](../internal/provider/resource_tags_test.go), [tags_test.go](../internal/provider/tags_test.go), client wire tests | tags create, in-place value update, removal clears; tags-only PATCH carries only tags with If-Match | cluster and secret verify and clean imported plan; no writes | whole-map remote drift and concurrent tag conflicts on cluster/secret; no readiness polling on cluster/secret/app environment; 50-pair, byte-length and null-value plan validation; database no-wait every-field guard; legacy secret/binding state refresh gains an empty tag map without writes; cluster/database/registry data sources read tags |
| `kupe_app` | [resource_app_test.go](../internal/provider/resource_app_test.go) | create, protection update, protected destroy refusal, deletion confirmation | ✓ verify | app identity waits only for observed generation; switched-off create hint and unavailable refresh keep state; explicit empty reviewed environment set prevents unmanaged namespace cascade |
| `kupe_app_environment` | [resource_app_environment_acceptance_test.go](../internal/provider/resource_app_environment_acceptance_test.go), [resource_app_environment_wait_test.go](../internal/provider/resource_app_environment_wait_test.go), [resource_app_environment_test.go](../internal/provider/resource_app_environment_test.go) | create, complete settings update, revision retry, guarded deletion | ✓ verify (`app/environment`) | first failure/timeout warns with untainted state; `runtime.autoscaling` sent on create and PATCH, removed as an explicit null, `replicas` alone under autoscaling makes no release, a min_pods above max_pods fails at validate, a response or state without it reads as null; failed updates keep accepted settings with no unchanged resend; recovery remains a failed request; revision plan checks and PATCH-before-retry ETags; immutable protected replacement; digest-only images; domain-only updates skip release waits; requested-release history and UID verification; conservative unverified outcome before pin; independent namespace delivery guard; apps-off cleanup and coded unavailable refresh; parallel for_each ETag retry; delete timeout continues cleanup |
| `kupe_run_name` | [resource_run_name_test.go](../internal/provider/resource_run_name_test.go) | claim, move, release, import | ✓ verify by name | idempotent claim, throttling and busy retries, in-use retries and state retention, released and missing refresh, environment destroy ordering |
| `kupe_cluster` | [resource_cluster_test.go](../internal/provider/resource_cluster_test.go) | create, update version | ✓ verify | display_name updates not yet covered; name validator (starts with a letter, no `--`, at most 63 characters); the Create/Update wait, ETag retry and delete ([resource_cluster_wait_test.go](../internal/provider/resource_cluster_wait_test.go)): resources update waits for the post-PATCH generation and through Upgrading, rides out Degraded at the new generation within the 2 minute grace (the order the platform produces when the change heals a Degraded cluster), fails on Degraded beyond the grace and at once on Terminating, a timeout while Degraded fails, a timeout before the change is seen warns, a timeout while the platform fails to apply the change fails, a Degraded create is tainted and replaced, a stale ETag is retried once when only status moved and a concurrent spec change is reported, a delete is retried on 409 and times out with the delete hint; high_availability kept when unset ([resource_database_wait_test.go](../internal/provider/resource_database_wait_test.go)) |
| `kupe_secret` | [resource_secret_test.go](../internal/provider/resource_secret_test.go), [resource_secret_wait_test.go](../internal/provider/resource_secret_wait_test.go), [resource_secret_validation_test.go](../internal/provider/resource_secret_validation_test.go) | create, update targets and selected keys in place | ✓ verify with keys and delivery status | waits for the current generation and every target, including withdrawal; stale conflicts after a rename are retried; current conflicts and deletion end the wait; failed create is tracked and tainted; accepted updates remain in state after failure or timeout; ETag retry allows status changes and refuses concurrent target or key changes; key names and per-target/aggregate limits; key ordering, omitted keys, and pre-addition schema state refresh with no diff; delete waits for 404 and warns on timeout; sorted status excludes delivery tokens and timestamps |
| `kupe_api_key` | [resource_apikey_test.go](../internal/provider/resource_apikey_test.go) | create (admin + expires_at) | ✓ verify (key field skipped — write-once on create) | readonly role + no-expires-at variants not covered |
| `kupe_tenant_member` | [resource_member_test.go](../internal/provider/resource_member_test.go) | create, role update | ✓ verify | — |
| `kupe_alertmanager_receiver` | [resource_alertmanager_test.go](../internal/provider/resource_alertmanager_test.go) | create, body update | ✓ (body_json verify skipped — see below) | — |
| `kupe_alertmanager_routes` | same file | initial + mutate | ✓ (routes_json verify skipped) | — |
| `kupe_alertmanager_global` | same file | initial + mutate | ✓ (body_json verify skipped) | — |
| `kupe_database` | [resource_database_test.go](../internal/provider/resource_database_test.go) | create, update resources, HA on and off, deletion protection off | ✓ verify | plan-time errors for engine change, storage shrink and version change; name (at most 44 characters, a 44-character name created) and quantity validators; update retried once on a stale ETag when only status changed, concurrent setting changes reported; creation paused; coded refusals with their hints (payment method missing and credit exhausted on create, being deleted and spend cap reached on update); delete refused while protected, naming the connected App environments when the API does and otherwise unchanged; delete retried on 409 and the timeout message; databases disabled still allows unprotect and destroy; the Create/Update wait ([resource_database_wait_test.go](../internal/provider/resource_database_wait_test.go)): waits while the instances roll, rides out Degraded within the grace, fails on Degraded beyond it and on Terminating, a timeout while Degraded fails, a timeout while the platform fails to apply the change fails, a timeout while rolling or provisioning warns, a failed create is tainted and replaced, a deletion_protection-only change is not waited for |
| `kupe_database_binding` | [resource_database_binding_test.go](../internal/provider/resource_database_binding_test.go) | create, `namespaces` added and removed in place (the complete sorted list, with If-Match), replace on role / secret_name / name / cluster change | ✓ verify | removing name or secret_name keeps the current one, default name `{database}-{cluster}-{role}` and too long for 63 characters, role validator (`app` refused like any other value), 1 to 10 namespaces, reserved namespace, `--` in database or cluster, a database name over 44 characters still bindable; the Create/Update wait: Update waits until the status describes the new list (added and removed), a Failed namespace ends Create (tainted, replaced) and Update (recorded) with its name, a removed namespace still Failed does not fail the Update, a stale ETag is retried once when only status moved and a concurrent namespaces change is reported, an update while databases are disabled is refused |
| `kupe_database_backup` | [resource_database_backup_test.go](../internal/provider/resource_database_backup_test.go) | create (waits through Pending and Running to Completed; POST without a name records the platform's name, with one sends it), a `timeouts` change in place, a new name replaces (DELETE then POST) | ✓ verify | Failed ends Create with the status message (tainted, replaced); the backup survives its database's destroy and reads `database_deleted = true`; deleted outside Terraform is created again; refresh and destroy while databases are off; refusals with their hints: backups off, no manual backups on the platform (404), the 20-backup limit, past the free allowance with overage for databases off, database not running, database being deleted; plan-time name, database and missing-argument checks; `kupe_database_backup` (data) read and not found |
| `kupe_database` `source` | [resource_database_restore_test.go](../internal/provider/resource_database_restore_test.go) | restore from a backup and from a database at a point (POST carries `source` and no version; state keeps the echo and the source's version), removing `source` plans nothing, changing or adding `source` replaces | ✓ verify (source from the API) | plan-time: both or neither of backup and database, `point_in_time` with a backup, not RFC 3339, an offset or fractional seconds, bad names; refusals with their hints: version mismatch, source not found, point outside the window, storage too small, backup not completed, backups off (`spec.source`), no manual backups on the platform (404); `source` in the `kupe_database` data source; `TestMapDatabaseSource` round trip |
| `kupe_job` | [resource_job_test.go](../internal/provider/resource_job_test.go) | create with defaults or all settings, update each setting with If-Match, replace on name, cluster or namespace change, destroy | ✓ verify | validation, clearing optional settings and lists, tags alone, pausing after adding a schedule, stale ETags, replacement during retry or readiness checks, readiness by generation, failure and timeout, refresh and destroy while jobs are off |
| `kupe_registry` | [resource_registry_test.go](../internal/provider/resource_registry_test.go) | create, `storage_limit` set and cleared in place, deletion protection off (a PATCH that is not waited for) | ✓ verify | `name` defaults to `registry` and any other name, an import ID other than `registry`, a decimal or sub-Mi unit and zero are refused at plan; POST carries `deletionProtection: true`; destroy refused while protected and the registry kept in state; a second registry gets the import hint; registry switched off: refresh keeps state with an empty plan, a storage change fails with the hint, protection can be lifted and the registry destroyed, create fails with the hint; `registries_unavailable` on a read and a kupe API without registry routes fail the refresh and keep state; delete waits until gone; Terminating fails the create; the delete notice is in the docs |
| `kupe_registry_binding` | [resource_registry_binding_test.go](../internal/provider/resource_registry_binding_test.go) | create pull-only and with push namespaces, `push_namespaces` added and removed in place (one PATCH with the sorted list and If-Match, no DELETE or POST; `[]` to remove all), replace on `secret_name` and `cluster` (DELETE then POST, no PATCH) | ✓ verify (`registry/<cluster>`) | `name` equals `cluster`; 11 push namespaces, `kube-system`, `argocd`, a non-DNS label, `secret_name = "kupe-registry-pull"`, another registry and `--` in the cluster refused at plan; other import IDs refused; an already connected cluster gets the import hint with its name; a create before the registry exists gets the hint to reference `kupe_registry.this`; a Failed push namespace ends Create (tainted, replaced); a removed namespace still Failed does not fail the Update; registry switched off: adding a namespace fails with the hint, removing one is served, destroy works; the restart warning on Create and not on Read |
| `kupe_cluster_access_token` | [resource_cluster_access_token_test.go](../internal/provider/resource_cluster_access_token_test.go) | create waits for Ready then collects once (POST `expiresInDays` when set, omitted when unset with 90 days recorded; `token` and `kubeconfig` Sensitive in the plan), refresh keeps both and never collects again, plan after apply is empty, revoked outside Terraform is removed and created again, a destroy whose DELETE answers 404 succeeds, `cluster`, `display_name`, `expires_in_days` and an `access.role` that differs from the API replace, a `timeouts` change is in place | ✓ verify (`<cluster>/<id>`; `token` and `kubeconfig` null after import, then an empty plan, never collected) | `token` and `kubeconfig` Sensitive, computed and described verbatim in the docs and named in the index; plan-time role (`readonly` refused), lifetime, display name and cluster checks; other import IDs refused; a Failed token, a create timeout (with the longer-timeout hint) and a collect refused with 410 `ACCESS_TOKEN_ALREADY_COLLECTED`, 409 `ACCESS_TOKEN_FAILED` or 403 `ACCESS_TOKEN_COLLECT_CREATOR_ONLY` end Create tainted and are replaced; 409 `ACCESS_TOKEN_NOT_READY` is retried within the timeout; a Ready token already collected elsewhere is not collected again ("collected outside this apply"); a collect whose answer is lost after the platform's claim (500) says the token could not be delivered, tainted and replaced; a token revoked while Pending (GET 404) or during the collect (404) leaves state without polling to the timeout; a code-less 404 that names nothing (a kupe API without the routes) is an error with a hint, keeps state on refresh and fails a destroy; an interrupted create keeps the id in state and the destroy revokes it; the limit hint; an expired token still present warns on refresh and stays; the token never appears in TRACE logs |
| `kupe_registry_token` | [resource_registry_token_test.go](../internal/provider/resource_registry_token_test.go) | create (POST `expiresInDays` when set, omitted when unset with 90 days recorded), refresh records the platform's username and `last_used_at` and keeps the secret, revoked outside Terraform is removed and created again, a destroy whose DELETE answers 404 (revoked after the refresh) succeeds, every input replaces, a `timeouts` change is in place | ✓ verify (`registry/<id>`; secret null after import) | `secret` Sensitive, computed and described verbatim in the docs; plan-time lifetime, display name (characters, not bytes; a tab or newline refused), access and registry checks; other import IDs refused; importing a login session fails with `not an access token` and never revokes it; `registries_unavailable` on a read keeps state; the token limit hint; a create before the registry exists gets the hint to reference `kupe_registry.this` (and no other 404 does); a Failed token ends Create (tainted, replaced); Create waits while Pending; an expired token still present warns on refresh and stays; the secret never appears in TRACE logs |
| `kupe_database` (data) | [resource_database_test.go](../internal/provider/resource_database_test.go) | read | n/a | — |
| `kupe_tenant` (data) | [datasource_tenant_test.go](../internal/provider/datasource_tenant_test.go) | read; each overage switch mapped on its own, `overage_registry` included | n/a | the spend cap and the removed enforce attributes never reach state; a response without `registry` reads `overage_registry = false` |
| `kupe_plan` (data) | same file | read | n/a | independent `max_databases` and `max_jobs` limits, including `0` and null; the registry allowance set, `0` (unlimited) and null |
| `kupe_job` (data) | [datasource_job_test.go](../internal/provider/datasource_job_test.go) | read by name | n/a | missing job and jobs switched off |
| `kupe_registry` (data) | [datasource_registry_test.go](../internal/provider/datasource_registry_test.go) | read with the name implicit and explicit | n/a | another name refused at plan; a tenant with no registry is an error |
| `kupe_cluster` (data) | [datasource_cluster_test.go](../internal/provider/datasource_cluster_test.go) | read | n/a | — |
| `kupe_app_image` (data) | [datasource_app_image_test.go](../internal/provider/datasource_app_image_test.go), [resource_app_environment_acceptance_test.go](../internal/provider/resource_app_environment_acceptance_test.go) | resolve tag or digest; use the resolved digest to create an environment; moving tag updates in place | n/a | index identity, platform names and variants, bounded summary without amd64, user and TCP ports; four image refusals and apps unavailable on `image`; Retry-After hint; a moved tag changes only configured `runtime.image` and sends one PATCH; unchanged apply plans empty and sends only reads, including the read-only resolve POST |
| `kupe_run_name` (data) | [datasource_run_name_test.go](../internal/provider/datasource_run_name_test.go) | lookup by name | n/a | reads users of the hostname and reports missing claims |

> **JSON ImportStateVerify caveat.** The alertmanager resources expose a JSON document via `body_json` / `routes_json`. The provider's [`JSONStringType`](../internal/provider/json_normalizer.go) handles semantic equality at *plan* time, so `{"a":1,"b":2}` and `{"b":2,"a":1}` don't show drift. But `terraform-plugin-testing`'s `ImportStateVerify` byte-compares state attributes, not semantic JSON equality, so a roundtrip-with-alphabetised-keys would fail. The tests pass `ImportStateVerifyIgnore: []string{"body_json"}` (or `routes_json`) to skip that field; the import handler itself is still exercised, just not byte-asserted on the JSON column.

The provider also has helper unit tests in [provider_test.go](../internal/provider/provider_test.go) for `normalizeHost`, `selectAuthToken`, and `stringValueOrEnv`. Those are pure-Go unit tests, not acceptance tests.

### What the mock covers

The mock at [testutil_test.go](../internal/provider/testutil_test.go) is a stateful in-memory implementation of the kupe-api routing tree for the `acme` tenant — full CRUD on apps and their environments (`testutil_app_test.go`, `testutil_app_environment_test.go`: UID/generation ETags, retained release history, scripted outcomes and concurrent writes), clusters, secrets, members, apikeys, alertmanager (receivers, routes, global), the registry, its cluster connections and access tokens (`testutil_registry_test.go`: what stays served while the registry is switched off, the plain 404 of a kupe API without registry routes, scripted phases), manual backups and restores (`testutil_backup_test.go`: backup create, read and delete, scripted backup phases, backups kept when their database is deleted, the restore checks), and databases and their bindings (including If-Match, the deletion-protection 409, the PATCH field allow-list, the storage-shrink and creation-paused 400s, and what stays served while databases are disabled). It does **not** run the kupe-api validator, so tests that need real validation (e.g. invalid alertmanager JSON) won't catch issues — those land in the manual smoke layer instead.

The mock matches the kupe-api response shapes from when it was last synchronised. Drift is the main reason Layer 2 (manual smoke) exists.

### Adding a test

Mirror the pattern of an existing `*_test.go`. The two patterns are:

- **Resource lifecycle**: `resource.TestCase` with multiple `Steps`, each a `Config` + `Check`. Add an `ImportState`/`ImportStateVerify` step at the end to roundtrip the import handler. See [resource_cluster_test.go](../internal/provider/resource_cluster_test.go) as the reference.
- **Data source**: single-step `TestCase` with a `Config` that defines a `data` block + `Check`s on its attributes. See [datasource_tenant_test.go](../internal/provider/datasource_tenant_test.go).

Test resource names should be `<resource>.test` (e.g. `kupe_cluster.test`) to match the existing convention.

## Layer 2 — manual smoke against dev

`test/manual/` is a single tofu workspace with one HCL file per resource and per data source, all sharing a `provider.tf`. Apply against your kupe-test tenant on dev. Watch real resources spin up. Destroy. Done.

Layout:

```
test/manual/
├── provider.tf                   # provider config — host, tenant, KUPE_API_KEY env
├── variables.tf                  # placeholder sensitive vars
├── kupe_cluster.tf               # resource + data-source smoke
├── kupe_database.tf              # database + binding + data-source smoke
├── kupe_registry.tf              # registry + connection + token + data-source smoke
├── kupe_secret.tf                # resource (own cluster unless TF_VAR_existing_cluster)
├── kupe_api_key.tf               # resource
├── kupe_job.tf                   # resource
├── kupe_tenant_member.tf         # resource
├── kupe_alertmanager_receiver.tf # resource
├── kupe_alertmanager_routes.tf   # resource (depends_on receiver)
├── kupe_alertmanager_global.tf   # resource
├── kupe_tenant.tf                # data source
└── kupe_plan.tf                  # data source
```

Single workspace, single state — one `tofu apply` exercises every public surface of the provider against real dev infrastructure.

### When to run

- **Mandatory before tagging a new provider release.** Catches mock drift, broken validation, and any subtle integration with operator behaviour the mock can't simulate.
- **After non-trivial changes** to a resource's CRUD path or schema.
- **Whenever something feels off** — the human eye catches usability problems automated tests don't.

### Prerequisites

1. Network access to your target Kupe API.
2. A test tenant.
3. An API key with sufficient permissions
4. `KUPE_HOST`, `KUPE_TENANT`, and `KUPE_API_KEY` exported in your shell. The provider reads all three from the environment, so no environment-specific URL or tenant name is committed to `test/manual/`:
   ```bash
   export KUPE_HOST=https://api.<your-env>.kupe.cloud
   export KUPE_TENANT=<your-test-tenant>
   export KUPE_API_KEY=kupe_...
   ```
5. Provider built and installed locally:
   ```bash
   make local-provider
   export TF_CLI_CONFIG_FILE="$PWD/.tmp/tfdevrc"
   ```
   This drops a dev override config under `.tmp/` so tofu loads the local binary directly. **Skip `tofu init`** when the dev override is active — it does a registry lookup that fails on `registry.opentofu.org`, and the override means init is unnecessary anyway.

6. Test values for `kupe_secret`. The variable has no default, so every plan, apply and destroy needs it, even with `-target`:
   ```bash
   export TF_VAR_smoke_secret_values='{"username":"<test-user>","password":"<test-password>"}'
   ```
7. Enough credit for the smoke cluster to the end of the billing period, or `credit_exhausted` refuses it. For checks that do not run an app, a smaller cluster is enough:
   ```bash
   export TF_VAR_smoke_cluster_resources='{"cpu":"250m","memory":"512Mi","storage":"20Gi"}'
   ```

### Run

```bash
cd test/manual

# Smoke everything in one go (the canonical run before a release)
export TF_VAR_run_name_smoke_name=provider-smoke-your-unique-suffix
tofu apply -auto-approve

# Or narrow to one resource — the `.smoke` label is consistent across every file
tofu apply -target=kupe_cluster.smoke -auto-approve

# kupe_secret syncs to its own smoke-secret-cluster by default, so the full run
# needs two cluster slots. On a single-cluster tenant, point it at an existing
# cluster and target it alone:
TF_VAR_existing_cluster=<cluster-name> tofu apply -target=kupe_secret.smoke -auto-approve

# When done
tofu destroy -auto-approve
```

For the production run-name smoke, follow [run-name smoke](../runbooks/run-name-smoke.md).

For the pre-release tag smoke, follow [resource tags smoke](../runbooks/resource-tags-smoke.md) after the API tag routes are deployed.

### What to verify visually

- For the job fixture, check that the definition reaches `Ready`, a second plan is empty and destroy removes the job before the cluster.
- For the App fixture, review the digest resolved from `ghcr.io/kupecloud/hello-kupe:1.5.1` in the plan. Apply the app and environment, then run an unchanged plan and apply: no deployment should be requested. Check import, a settings change, a revision retry and deletion protection, then turn protection off and destroy. Run this against an environment with the App runtime available before releasing the provider.
- The resource appears in `kubectl get <crd> -n tenant-kupe-test`.
- For `kupe_cluster`: the corresponding `ManagedCluster` CR exists, the operator reconciles to `status.phase: Ready` within ~5-8 min, the kubeconfig endpoint is populated.
- For `kupe_alertmanager_*`: the change shows up in Mimir's alertmanager config (`kubectl logs -n mimir mimir-alertmanager-0 | grep <change>`).
- `tofu destroy` completes cleanly and the resources are actually gone (`kubectl get` returns empty).

## Why no live acceptance test layer (yet)

A natural third layer would be `*_live_test.go` — automated `TF_ACC=1` acceptance tests pointing at the real dev API. We deliberately don't have these because:

- The mock-backed Layer 1 already covers provider-side correctness (plan diff, schema, ETag, validators, drift, import).
- The kupe-api repo has its own [live test suite](https://github.com/kupecloud/kupe-api/blob/main/docs/testing.md) (`make live`) that proves the API contract end-to-end. If those pass, the contract is real.
- A 10-minute manual smoke from `test/manual/` before each provider release catches mock drift against current reality — at a fraction of the engineering cost of a third automated layer.

Adopt live acceptance tests later if one of these triggers:

- A regression ships that one would have caught (lock the scenario in).
- Provider gets published to the public registry and CI needs to gate releases on a real-env signal.
- The mock starts drifting noticeably from kupe-api and synchronising it manually becomes a recurring chore.

## Coverage gaps still to address

Filled (see "Coverage today"):
- ✓ `kupe_cluster` data source test added.
- ✓ ImportState verification on all 7 resources.

Remaining, in priority order:

1. **Validation test paths** — the schemas use `stringvalidator.OneOf` for `role` (admin/readonly) and `type` (shared/dedicated). No test exercises a rejection. Add minimal `Config` + `ExpectError` cases.
2. **Resource-update field coverage** —
   - `kupe_cluster`: update of `display_name` and the `resources` block (cpu/memory/storage) isn't tested; only `version` is.
   - `kupe_api_key`: only the `admin` + `expires_at` variant is tested; `readonly` role and no-expiry are common config shapes worth covering.
3. **JSON normalisation parity at import** (provider bug, not test gap) — the alertmanager resources currently rely on `ImportStateVerifyIgnore` to skip the JSON column because the read path normalises keys differently from the write path. Long-term fix is to make read+write produce identical byte forms (or implement framework-level semantic equality for `ImportStateVerify`). Until then, the ignore is documented inline in [resource_alertmanager_test.go](../internal/provider/resource_alertmanager_test.go).

## Related

- [kupe-api testing guide](https://github.com/kupecloud/kupe-api/blob/main/docs/testing.md) — three-layer pattern (unit, kind-backed e2e, live).
- [kupe-tests](https://github.com/kupecloud/kupe-tests) — shared fixtures (the kupe-test tenant lives there) and k6 load tests.
