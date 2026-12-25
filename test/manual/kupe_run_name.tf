variable "run_name_smoke_name" {
  description = "Globally unique kupe.run name for this smoke test."
  type        = string
  default     = "provider-smoke-example"
}

resource "kupe_run_name" "smoke" {
  name    = var.run_name_smoke_name
  cluster = kupe_cluster.smoke.name
}

data "kupe_run_name" "smoke" {
  name = kupe_run_name.smoke.name
}

output "smoke_run_name_hostname" {
  description = "Hostname read back from the run-name data source."
  value       = data.kupe_run_name.smoke.hostname
}
