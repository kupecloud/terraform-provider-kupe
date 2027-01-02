data "kupe_app_image" "report" {
  image = "registry.example/report:1.4"
}

resource "kupe_job" "nightly" {
  name      = "nightly-report"
  cluster   = kupe_cluster.this.name
  namespace = "reports"
  image     = data.kupe_app_image.report.reference
  command   = ["bin/report"]

  env = [
    { name = "MODE", value = "full" },
    { name = "DATABASE_URL", secret_key_ref = { name = "reports-db", key = "uri" } },
  ]

  service_account_name = "report-reader"
  schedule             = { cron = "0 2 * * *", time_zone = "Europe/London" }
  tags                 = { team = "data" }
}
