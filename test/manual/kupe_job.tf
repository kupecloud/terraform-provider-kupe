# Smoke test for kupe_job.
#
# Verifies:
#   - The job reaches Ready and reports its CronJob name.
#   - A second plan is empty and changing retries updates the job in place.
#   - Destroy removes the job before the cluster.

resource "kupe_job" "smoke" {
  name      = "provider-smoke-job"
  cluster   = kupe_cluster.smoke.name
  namespace = "default"
  # nginx-unprivileged 1.31.7-alpine
  image   = "docker.io/nginxinc/nginx-unprivileged@sha256:b5047b9b76845eac124358373c6852377c52e4b05834a47647e955dd91cb8f1e"
  command = ["sh", "-c", "echo ok > /dev/termination-log"]
}
