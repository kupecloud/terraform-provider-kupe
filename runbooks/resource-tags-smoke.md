---
title: "Resource tags release smoke"
owner: platform-team
lastReviewed: "2026-12-04"
---

# Resource tags release smoke

An engineer runs this against the authorised test tenant before the next
provider release, after the API tag create/PATCH support is deployed.
Use the prerequisites and local provider setup in [testing](../docs/testing.md).
The existing `test/manual/` workspace contains the smoke tags.

1. Apply `kupe_cluster.smoke` and `kupe_secret.smoke` with their configured
   tags. Confirm the complete maps in state and a clean subsequent plan.
   For secrets, retain the fixture's value-input precautions.
2. Change a tag value. The plan must update in place. Apply and confirm the
   tags change without waiting for readiness or causing a deployment.
3. Add a tag through another client. Refresh and plan: Terraform must remove
   that extra tag on apply, because it owns the whole explicit map.
4. Remove the `tags` attribute and apply. The planned and stored map must be
   empty. The API removes the tag annotation when clearing it.
5. Restore matching tags, remove only the Terraform state entry, and import
   by resource name. Import must make no remote writes. With matching config
   the next plan is clean. Follow the secret fixture's import instructions
   for its write-only values and version counter.
6. Exercise the database, registry and App fixtures with tags as capacity
   allows. The cluster, database and registry data sources must report them.
   Turn deletion protection off and apply before the usual smoke cleanup.

Record the provider version, API version and results in the release review.
Tag limits are early plan checks; the platform remains the validation authority.
Tags set by an app environment are not exposed in this explicit map.
