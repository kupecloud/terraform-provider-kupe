# Run-name smoke test

Run this against production using a dedicated smoke tenant and an isolated smoke workspace. Follow the [manual test setup](../docs/testing.md#prerequisites) to load the local provider and configure the tenant.

From `test/manual`, choose a fresh globally unique name. Reuse its value for the entire smoke test.

```bash
export TF_VAR_run_name_smoke_name=provider-smoke-your-unique-suffix
tofu validate
tofu apply -target=kupe_run_name.smoke -target=data.kupe_run_name.smoke
tofu state show kupe_run_name.smoke
tofu state show data.kupe_run_name.smoke
```

Both objects should report the same hostname and cluster. The claim can be `Pending` while the platform binds it. Run the targeted plan again and confirm it proposes no changes.

```bash
tofu destroy -target=kupe_run_name.smoke
```

Confirm the claim is released in Kupe and the resource address is gone from state. If release is refused because the hostname is in use, remove the hostname from the objects named in the diagnostic, apply the domain changes, and retry the destroy. The smoke cluster is a dependency of the claim. In the dedicated smoke workspace, run `tofu destroy` to clean up the cluster and any other resources created by the smoke.
