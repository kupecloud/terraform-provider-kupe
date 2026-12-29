# Smoke test for kupe_cluster.
#
# Verifies:
#   - 201 from POST /clusters
#   - operator reconciles status.phase to Ready (~5-8 min on dev)
#   - version is left unset, so the platform picks its default and state
#     records it
#   - destroy: kubectl get managedcluster -n tenant-kupe-test returns empty

variable "smoke_cluster_resources" {
  description = "Size of the shared smoke cluster. Its cost to the end of the billing period must fit the tenant's credit."
  type = object({
    cpu     = string
    memory  = string
    storage = string
  })
  default = {
    cpu     = "2"
    memory  = "4Gi"
    storage = "20Gi"
  }
}

resource "kupe_cluster" "smoke" {
  tags = { purpose = "provider-smoke", owner = "platform" }
  name = "smoke-cluster"
  type = "shared"

  resources = var.smoke_cluster_resources
}

output "smoke_cluster_endpoint" {
  description = "API endpoint reported by the operator once the cluster is Ready."
  value       = kupe_cluster.smoke.endpoint
}

# Data source smoke — reads back the cluster we just created. The implicit
# dependency on kupe_cluster.smoke.name forces tofu to evaluate this after
# the resource exists, not at plan time.
data "kupe_cluster" "smoke_read" {
  name = kupe_cluster.smoke.name
}

output "smoke_cluster_phase" {
  description = "status.phase reported by the data source — should be Ready after operator reconcile."
  value       = data.kupe_cluster.smoke_read.phase
}
