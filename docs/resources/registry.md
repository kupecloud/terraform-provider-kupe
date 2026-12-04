---
page_title: "kupe_registry Resource - kupe"
subcategory: ""
description: |-
  Manages your tenant's Kupe container registry. Updates that only change tags return once accepted, without waiting for readiness. A tenant has one registry, always named registry, and images live at registry.kupe.cloud/<tenant>/<repository>:<tag>. The platform creates it when your plan includes one, so import it (ID registry) rather than creating it; creating it when it exists fails with the import command. Clusters pull from the registry through kupe_registry_binding, and CI signs in with a kupe_registry_token.
  What destroy deletes
  Deleting a registry deletes every image in it. They cannot be restored. deletion_protection, true by default, makes the platform refuse the delete: set it to false and apply before you destroy the registry. Add lifecycle { prevent_destroy = true } to stop Terraform planning the destroy at all.
---

# kupe_registry (Resource)

Manages your tenant's Kupe container registry. Updates that only change `tags` return once accepted, without waiting for readiness. A tenant has one registry, always named `registry`, and images live at `registry.kupe.cloud/<tenant>/<repository>:<tag>`. The platform creates it when your plan includes one, so import it (ID `registry`) rather than creating it; creating it when it exists fails with the import command. Clusters pull from the registry through `kupe_registry_binding`, and CI signs in with a `kupe_registry_token`.

### What destroy deletes

Deleting a registry deletes every image in it. They cannot be restored. `deletion_protection`, `true` by default, makes the platform refuse the delete: set it to `false` and apply before you destroy the registry. Add `lifecycle { prevent_destroy = true }` to stop Terraform planning the destroy at all.

## Example Usage

```terraform
# The tenant's one registry. Images live at
# registry.kupe.cloud/<tenant>/<repository>:<tag>.
resource "kupe_registry" "this" {
  # Optional: stay below the plan's storage limit. Leave it out to use the
  # most the plan allows.
  storage_limit = "20Gi"

  # deletion_protection defaults to true: the platform refuses to delete the
  # registry, and every image in it, until it is set to false and applied.
}

output "registry_endpoint" {
  description = "Image path prefix, for example registry.kupe.cloud/acme."
  value       = kupe_registry.this.endpoint
}
```

### Import the registry the platform created

The platform creates your registry when your plan includes one, so it is usually there before you write any configuration. Import it rather than creating it. With Terraform 1.5 or OpenTofu 1.6 and later, add an `import` block next to the resource and run `terraform apply`:

```terraform
# The Kupe platform creates the tenant's registry when the plan includes one.
# Bring it under Terraform instead of creating it.
import {
  to = kupe_registry.this
  id = "registry"
}
```

Or import it once from the command line, as shown under [Import](#import). A `terraform apply` that tries to create the registry while it exists fails with error code `REGISTRY_ALREADY_EXISTS` and these import steps; nothing changes on the platform. If you deleted the registry, `terraform apply` creates it again. On a plan that does not include a registry, the apply fails with `plan_limit_reached`.

### Delete the registry

Deleting the registry also deletes its cluster connections and access tokens. While `deletion_protection` is `true`, the platform refuses a stray `terraform destroy` and the registry stays in state. To delete it, set `deletion_protection = false`, run `terraform apply`, then destroy it.

### Storage

`storage_limit` sets a lower cap than the most your plan allows. Leave it out to use the plan's limit; `storage_limit_bytes` shows the limit in force. Lowering it below what the registry already stores is accepted: pushes are refused until images are deleted or the limit is raised.

### Connect clusters and CI

- [`kupe_registry_binding`](registry_binding.md) lets every pod in a cluster pull from the registry, and gives the namespaces you choose a push credential.
- [`kupe_registry_token`](registry_token.md) is an access token for CI and anything else that signs in with `docker login`.

### Waiting and timeouts

Create and Update wait until the registry is `Running` with the change in effect. They fail straight away if the registry is being deleted (`Terminating`), and after 2 minutes if it stays `Degraded` once the platform has picked up the change. If the timeout runs out first, the apply fails while the platform carries on in the background, and a registry that timed out on Create stays in state, marked tainted. A change to `deletion_protection` alone takes effect at once and is not waited for. Delete waits until the registry is gone.

The timeouts default to 10 minutes for create, 5 minutes for update and 15 minutes for delete. Set longer ones with `timeouts`, for example `timeouts = { create = "20m" }`.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `deletion_protection` (Boolean) While `true`, the platform refuses to delete the registry. Set it to `false` and apply before you destroy the registry. Defaults to `true`, for an existing registry too: importing an unprotected registry without this attribute in the configuration plans turning protection on.
- `name` (String) Registry name. A tenant has one registry, named `registry`: this is the default and the only value accepted.
- `storage_limit` (String) Most the registry can store, with a binary unit (`Mi`, `Gi` or `Ti`), for example `10Gi`. It cannot be more than your plan allows, and when unset the plan's limit applies. Changes apply in place. Lowering it below what the registry stores is accepted, and pushes are then refused until images are deleted.
- `tags` (Map of String) Your tags on this resource. Terraform manages the whole map: tags added elsewhere are removed on the next apply, and removing this attribute clears them. Tags set by an app environment are not shown here.
- `timeouts` (Attributes) (see [below for nested schema](#nestedatt--timeouts))

### Read-Only

- `created_at` (String) Timestamp when the registry was created.
- `endpoint` (String) Image path prefix to push to and pull from, for example `registry.kupe.cloud/acme`. Empty until the registry is provisioned.
- `etag` (String) Resource version used for optimistic locking during updates.
- `phase` (String) Current phase: `Pending`, `Provisioning`, `Running`, `Degraded` or `Terminating`.
- `repository_count` (Number) Number of repositories in the registry.
- `storage_limit_bytes` (Number) The storage limit in force, in bytes: the lowest of `storage_limit`, the plan's maximum and, while overage for the registry is off, the plan's included storage. `-1` means unlimited. Null until the platform has applied a limit.
- `storage_used_bytes` (Number) What the registry stores, in bytes, as last measured by the platform.

<a id="nestedatt--timeouts"></a>
### Nested Schema for `timeouts`

Optional:

- `create` (String) A string that can be [parsed as a duration](https://pkg.go.dev/time#ParseDuration) consisting of numbers and unit suffixes, such as "30s" or "2h45m". Valid time units are "s" (seconds), "m" (minutes), "h" (hours).
- `delete` (String) A string that can be [parsed as a duration](https://pkg.go.dev/time#ParseDuration) consisting of numbers and unit suffixes, such as "30s" or "2h45m". Valid time units are "s" (seconds), "m" (minutes), "h" (hours). Setting a timeout for a Delete operation is only applicable if changes are saved into state before the destroy operation occurs.
- `update` (String) A string that can be [parsed as a duration](https://pkg.go.dev/time#ParseDuration) consisting of numbers and unit suffixes, such as "30s" or "2h45m". Valid time units are "s" (seconds), "m" (minutes), "h" (hours).

## Import

Import is supported using the following syntax:

```shell
# A tenant has one registry, named registry.
terraform import kupe_registry.this registry
```
