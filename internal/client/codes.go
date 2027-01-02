package client

import "errors"

// Error codes kupe-api returns in the error envelope for clusters,
// databases and the registry. They are stable: branch on them, not on the
// message, and compare them exactly (the platform's own codes are upper
// case, kupe-api's lower case). The operator's own canonical codes (e.g.
// HA_DISABLE_UNSUPPORTED) arrive the same way and are shown as they are.
const (
	// CodeDeletionProtected comes with a 409 when a database or registry
	// delete is refused because deletion protection is enabled.
	CodeDeletionProtected = "deletion_protected"
	// CodeDatabasesUnavailable comes with a 404 when managed databases are
	// not enabled on the platform. Reads, deletes, a database PATCH that
	// only changes deletionProtection and a binding PATCH that only removes
	// namespaces still work then, so existing databases and bindings can be
	// removed.
	CodeDatabasesUnavailable = "databases_unavailable"
	// CodeCreationPaused comes with a 400 when the platform has temporarily
	// paused creating clusters or databases. Existing resources are
	// unaffected.
	CodeCreationPaused = "creation_paused"
	// CodeMajorUpgradeUnavailable comes with a 400 when a PATCH raises the
	// engine major version while the platform does not offer major upgrades.
	// Setting the version back to the running major (a cancel) is accepted
	// whatever the platform offers.
	CodeMajorUpgradeUnavailable = "major_upgrade_unavailable"
	// CodeDatabaseUpgradeNotReady comes with a 409 (field spec.version) when
	// a version raise is refused because the database cannot be upgraded
	// yet: it is not running and healthy, has no recent backup or room for
	// one more, or the version is not one major above the one it runs. The
	// message says which. The platform's own code, so upper case.
	CodeDatabaseUpgradeNotReady = "DATABASE_UPGRADE_NOT_READY"
	// CodeDatabaseUpgradeInProgress comes with a 409 when a change is
	// refused because an upgrade is running. The platform's own code.
	CodeDatabaseUpgradeInProgress = "DATABASE_UPGRADE_IN_PROGRESS"
	// CodeStorageShrinkUnsupported comes with a 400 when a PATCH lowers the
	// storage size.
	CodeStorageShrinkUnsupported = "storage_shrink_unsupported"
	// CodeTerminating comes with a 409 on a change to a cluster or database
	// that is being deleted, or a binding of a database that is.
	CodeTerminating = "terminating"
	// CodeTenantTerminating comes with a 409 when creating or growing a
	// cluster or database while the tenant is being deleted.
	CodeTenantTerminating = "tenant_terminating"
	// CodeTenantSuspended comes with a 409 when creating or growing a
	// cluster or database while the tenant is suspended.
	CodeTenantSuspended = "tenant_suspended"
	// CodePaymentSetupRequired comes with a 409 when creating or growing a
	// cluster or database before the tenant has added a payment method.
	CodePaymentSetupRequired = "payment_setup_required"
	// CodeCreditExhausted comes with a 409 when creating or growing a
	// cluster or database that this billing period's credit cannot cover
	// while overage for it is off.
	CodeCreditExhausted = "credit_exhausted"
	// CodeSpendCapReached comes with a 409 when creating or growing a
	// cluster or database that the spend cap for this billing period cannot
	// cover.
	CodeSpendCapReached = "spend_cap_reached"
	// CodePlanLimitReached comes with a 400 when the tenant's plan has no
	// room for another cluster or database.
	CodePlanLimitReached = "plan_limit_reached"
	// CodeDatabaseNameTooLong comes with a 400 when a new database's name is
	// longer than the tenant may use: 44 characters, or 56 minus the length
	// of the tenant name when that is less. The platform's own code.
	CodeDatabaseNameTooLong = "DATABASE_NAME_TOO_LONG"
	// CodeDatabasePoolerUnavailable comes with a 400 when a create or PATCH
	// turns a database's connection pooler on, or changes it while it
	// stays on, and the platform does not offer the pooler. Turning it off
	// is never refused with it.
	CodeDatabasePoolerUnavailable = "DATABASE_POOLER_UNAVAILABLE"
	// CodeBackupsUnavailable comes with a 400 when a create or PATCH sets
	// backup settings, a manual backup is taken or a database is restored
	// while the platform does not offer backups; the field says which
	// (spec.backup, none, spec.source). It comes with a 404 when the
	// platform has no manual backups at all.
	CodeBackupsUnavailable = "backups_unavailable"
)

// CodeAlertmanagerEmailUnsupported comes with a 400 when a tenant
// Alertmanager receiver or global section uses email (`email_configs`,
// `smtp_*`), which the platform does not offer until it has a managed sender.
const CodeAlertmanagerEmailUnsupported = "alertmanager_email_unsupported"

// Manual backup and restore codes, all kupe-api's own.
const (
	// CodeDatabaseNotReady comes with a 409 when a manual backup is taken of
	// a database that is not running.
	CodeDatabaseNotReady = "database_not_ready"
	// CodeBackupLimitReached comes with a 409 when the database already
	// keeps as many manual backups as it may.
	CodeBackupLimitReached = "backup_limit_reached"
	// CodeBackupAllowanceReached comes with a 409 when a manual backup would
	// take the database's backups past the free allowance while overage for
	// databases is off.
	CodeBackupAllowanceReached = "backup_allowance_reached"
	// CodeRestoreSourceNotFound comes with a 400 when the backup or database
	// a restore names does not exist.
	CodeRestoreSourceNotFound = "restore_source_not_found"
	// CodeRestoreSourceNotReady comes with a 409 when a restore's backup has
	// not completed, its database has no restore window yet (a point in time)
	// or has no usable backup yet (the latest point).
	CodeRestoreSourceNotReady = "restore_source_not_ready"
	// CodeRestorePointOutsideWindow comes with a 400 when a restore's point
	// in time is outside the source database's restore window.
	CodeRestorePointOutsideWindow = "restore_point_outside_window"
	// CodeRestoreVersionMismatch comes with a 400 when a restore asks for a
	// major version other than its source's.
	CodeRestoreVersionMismatch = "restore_version_mismatch"
	// CodeRestoreStorageTooSmall comes with a 400 when a restore asks for
	// less storage than its source had.
	CodeRestoreStorageTooSmall = "restore_storage_too_small"
)

// Registry codes. kupe-api's own are lower case; the platform's (the
// operator's admission) are upper case and passed through unchanged.
const (
	// CodeRegistriesUnavailable comes with a 404 when the registry is not
	// enabled on the platform. Reads, deletes, a registry PATCH that only
	// changes deletionProtection and a cluster connection PATCH that only
	// removes push namespaces still work then, so an existing registry, its
	// connections and tokens can be removed.
	CodeRegistriesUnavailable = "registries_unavailable"
	// CodeRegistryAlreadyExists comes with a 409 when the tenant already has
	// its one registry.
	CodeRegistryAlreadyExists = "REGISTRY_ALREADY_EXISTS"
	// CodeRegistryStorageLimitAbovePlan comes with a 400 when a storage
	// limit is above the plan's cap, or the plan includes no registry.
	CodeRegistryStorageLimitAbovePlan = "REGISTRY_STORAGE_LIMIT_ABOVE_PLAN"
	// CodeRegistryBindingExists comes with a 409 when the cluster already
	// has a cluster connection.
	CodeRegistryBindingExists = "REGISTRY_BINDING_EXISTS"
	// CodeRegistryPushNamespacesLimit comes with a 400 when one cluster
	// connection lists more push namespaces than the platform allows.
	CodeRegistryPushNamespacesLimit = "REGISTRY_PUSH_NAMESPACES_LIMIT"
	// CodeRegistryPushNamespacesServiceLimit comes with a 400 when the push
	// namespaces of all the registry's cluster connections together would
	// exceed the platform's cap. The sum needs every connection, so the plan
	// cannot check it: it is refused at apply time.
	CodeRegistryPushNamespacesServiceLimit = "REGISTRY_PUSH_NAMESPACES_SERVICE_LIMIT"
	// CodeRegistryTokenPushAdminOnly comes with a 403 when a push access
	// token is created by a credential without the admin role.
	CodeRegistryTokenPushAdminOnly = "REGISTRY_TOKEN_PUSH_ADMIN_ONLY" // #nosec G101 -- an error code, not a credential
	// CodeRegistryTokenExpiryInvalid comes with a 400 when an access
	// token's lifetime is out of range.
	CodeRegistryTokenExpiryInvalid = "REGISTRY_TOKEN_EXPIRY_INVALID" // #nosec G101 -- an error code, not a credential
	// CodeRegistryTokenLimitReached comes with a 409 when the registry
	// already holds the most access tokens it may.
	CodeRegistryTokenLimitReached = "REGISTRY_TOKEN_LIMIT_REACHED" // #nosec G101 -- an error code, not a credential
)

// Cluster access token codes, kupe-api's own (kupe-api docs/agent-notes.md,
// "Error codes").
const (
	// CodeAccessTokenNotFound comes with a 404 for a cluster access token
	// that does not exist.
	CodeAccessTokenNotFound = "ACCESS_TOKEN_NOT_FOUND" // #nosec G101 -- an error code, not a credential
	// CodeClusterNotFound comes with a 404 on a cluster access token route
	// whose cluster does not exist.
	CodeClusterNotFound = "CLUSTER_NOT_FOUND"
	// CodeAccessTokenExpiryInvalid comes with a 400 when a cluster access
	// token's lifetime is out of range.
	CodeAccessTokenExpiryInvalid = "ACCESS_TOKEN_EXPIRY_INVALID" // #nosec G101 -- an error code, not a credential
	// CodeAccessTokenLimitReached comes with a 409 when the cluster already
	// holds the most access tokens it may.
	CodeAccessTokenLimitReached = "ACCESS_TOKEN_LIMIT_REACHED" // #nosec G101 -- an error code, not a credential
	// CodeAccessTokenNotReady comes with a 409 on a collect before the token
	// is issued, or one whose claim kept conflicting. Retry it.
	CodeAccessTokenNotReady = "ACCESS_TOKEN_NOT_READY" // #nosec G101 -- an error code, not a credential
	// CodeAccessTokenFailed comes with a 409 on a collect of a token that
	// could not be issued and never will be.
	CodeAccessTokenFailed = "ACCESS_TOKEN_FAILED" // #nosec G101 -- an error code, not a credential
	// CodeAccessTokenAlreadyCollected comes with a 410 on a collect of a
	// token already served once: it cannot be served again.
	CodeAccessTokenAlreadyCollected = "ACCESS_TOKEN_ALREADY_COLLECTED" // #nosec G101 -- an error code, not a credential
	// CodeAccessTokenCollectCreatorOnly comes with a 403 on a collect by
	// anyone but the member or API key that created the token.
	CodeAccessTokenCollectCreatorOnly = "ACCESS_TOKEN_COLLECT_CREATOR_ONLY" // #nosec G101 -- an error code, not a credential
)

// CodeJobsUnavailable is a disabled job service, never a missing job.
const CodeJobsUnavailable = "jobs_unavailable"

// CodeAppsUnavailable is a disabled App service, never a missing instance.
const CodeAppsUnavailable = "apps_unavailable"

// Image resolver refusals are stable API codes, independent of HTTP status.
const (
	CodeImageNotFound            = "image_not_found"
	CodeImageUnavailable         = "image_unavailable"
	CodeImagePlatformUnsupported = "image_platform_unsupported"
	CodeImagePolicyDenied        = "image_policy_denied"
)

// ErrorCode is the code of the API error err carries, "" when it carries
// none or is not an API error.
func ErrorCode(err error) string {
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		return apiErr.Code
	}
	return ""
}

const (
	CodeRoleReserved                     = "role_reserved"
	CodeExtensionNotAllowed              = "extension_not_allowed"
	CodeRoleInUse                        = "role_in_use"
	CodeRoleNotDeclared                  = "role_not_declared"
	CodeCredentialsNotDedicated          = "credentials_not_dedicated"
	CodeDedicatedCredentialsIrreversible = "dedicated_credentials_irreversible"
	CodeInvalidBindingCredentials        = "invalid_binding_credentials"
)

// Run-name claim, cluster change and release refusals.
const (
	CodeRunNameTaken              = "run_name_taken"
	CodeRunNameHeld               = "run_name_held"
	CodeRunNameInUse              = "run_name_in_use"
	CodeRunNameClusterUnavailable = "run_name_cluster_unavailable"
	CodeRunNameReleased           = "run_name_released"
	CodeRunNameReleaseLimit       = "run_name_release_limit"
	CodeRunNameReserved           = "run_name_reserved"
	CodeRunNameInvalid            = "run_name_invalid"
	CodeRunNameBusy               = "run_name_busy"
)
