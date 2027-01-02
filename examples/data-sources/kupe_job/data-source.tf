data "kupe_job" "nightly" {
  name = "nightly-report"
}

output "job_phase" {
  description = "Phase of the nightly report job."
  value       = data.kupe_job.nightly.phase
}
