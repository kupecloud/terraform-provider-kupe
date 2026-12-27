package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Database is a managed database in the API response. The API never returns
// credentials: they reach applications only through bindings.
type Database struct {
	Tags               map[string]string   `json:"tags"`
	Postgres           *DatabasePostgres   `json:"postgres,omitempty"`
	Name               string              `json:"name"`
	Engine             string              `json:"engine"`
	Version            string              `json:"version"`
	Resources          *ResourceQuantities `json:"resources,omitempty"`
	HighAvailability   bool                `json:"highAvailability"`
	DeletionProtection bool                `json:"deletionProtection"`
	// Backup is nil while the database has never set its backup settings:
	// the platform defaults apply.
	Backup *DatabaseBackup `json:"backup,omitempty"`
	// Source is what a restored database was restored from, nil for a
	// database that was not restored.
	Source *DatabaseSource `json:"source,omitempty"`
	Status *DatabaseStatus `json:"status,omitempty"`
	// Generation increments on every spec change; the operator has applied
	// a change once Status.ObservedGeneration catches up with it.
	Generation      int64  `json:"generation"`
	ResourceVersion string `json:"resourceVersion"`
	CreatedAt       string `json:"createdAt"`
}

// DatabaseStatus contains database status fields.
type DatabaseStatus struct {
	Databases          []LogicalDatabaseStatus `json:"databases,omitempty"`
	ObservedGeneration int64                   `json:"observedGeneration"`
	Phase              string                  `json:"phase"`
	// CurrentVersion is the full engine version running, e.g. "18.0".
	CurrentVersion string `json:"currentVersion"`
	// Conditions carry the reason behind the phase. Ready is False while
	// a change rolls through the instances, though the phase stays Running.
	Conditions []Condition `json:"conditions"`
	// LastBackupAt is when the newest full backup finished (RFC 3339), ""
	// until the first one completes.
	LastBackupAt string `json:"lastBackupAt"`
	// RecoveryWindow is nil until the backups report one.
	RecoveryWindow *RecoveryWindow `json:"recoveryWindow,omitempty"`
	// BackupSizeBytes is the storage every full backup and all WAL kept for
	// the database take up, 0 until measured.
	BackupSizeBytes int64 `json:"backupSizeBytes"`
	// VersionEndOfSupport is the YYYY-MM-DD end-of-support date of the
	// database's major version, "" until the platform records it. Support
	// ends at 00:00 UTC on that date.
	VersionEndOfSupport string `json:"versionEndOfSupport"`
}

// DatabaseBackup is a database's backup settings. A nil field is unset: a
// request leaves it out, so the platform keeps its value (or, on create,
// applies its default); a response leaves it out when it was never set.
type DatabaseBackup struct {
	// Retention is how far back the backups reach, in days. The platform
	// publishes the range it accepts and refuses a value outside it.
	Retention *int32 `json:"retention,omitempty"`
	// Schedule is Daily or DailyThenWeekly.
	Schedule *string `json:"schedule,omitempty"`
}

// RecoveryWindow is the oldest and newest points a database can be
// recovered to, in RFC 3339.
type RecoveryWindow struct {
	Earliest string `json:"earliest"`
	Latest   string `json:"latest"`
}

// Ready reports whether the database's Ready condition is True.
func (s *DatabaseStatus) Ready() bool {
	return s != nil && ConditionTrue(s.Conditions, ConditionReady)
}

// PoolerReady reports whether the database's connection pooler serves:
// its PoolerReady condition is True. The platform removes the condition
// while the pooler is off.
func (s *DatabaseStatus) PoolerReady() bool {
	return s != nil && ConditionTrue(s.Conditions, ConditionPoolerReady)
}

// CreateDatabaseRequest is the body for creating a database.
type CreateDatabaseRequest struct {
	Tags             map[string]string   `json:"tags,omitempty"`
	Postgres         *DatabasePostgres   `json:"postgres,omitempty"`
	Name             string              `json:"name"`
	Engine           string              `json:"engine,omitempty"`
	Version          string              `json:"version,omitempty"`
	Resources        *ResourceQuantities `json:"resources"`
	HighAvailability bool                `json:"highAvailability,omitempty"`
	// DeletionProtection is a pointer because the API defaults an omitted
	// value to true; an explicit false must reach the wire.
	DeletionProtection *bool `json:"deletionProtection,omitempty"`
	// Backup is sent only when set; the platform defaults what it leaves
	// out.
	Backup *DatabaseBackup `json:"backup,omitempty"`
	// Source, when set, restores the new database from it. Version may then
	// be empty: the platform runs the source's major version.
	Source *DatabaseSource `json:"source,omitempty"`
}

// PatchDatabaseRequest is the JSON merge patch for a database. Nil fields
// are left unchanged.
type PatchDatabaseRequest struct {
	Tags               *map[string]string  `json:"tags,omitempty"`
	Postgres           *DatabasePostgres   `json:"postgres,omitempty"`
	Version            *string             `json:"version,omitempty"`
	Resources          *ResourceQuantities `json:"resources,omitempty"`
	HighAvailability   *bool               `json:"highAvailability,omitempty"`
	DeletionProtection *bool               `json:"deletionProtection,omitempty"`
	// Backup changes only the keys it sets. The API refuses an empty one,
	// and any while the platform does not offer backups.
	Backup *DatabaseBackup `json:"backup,omitempty"`
}

// DatabaseBinding grants one role of a database to namespaces of one
// cluster.
type DatabaseBinding struct {
	Tags                 map[string]string  `json:"tags"`
	LogicalDatabase      string             `json:"logicalDatabase"`
	FirstLogicalDatabase string             `json:"-"`
	RoleName             string             `json:"roleName"`
	Credentials          BindingCredentials `json:"credentials"`
	Generation           int64              `json:"generation"`
	Name                 string             `json:"name"`
	Database             string             `json:"database"`
	Cluster              string             `json:"cluster"`
	// Namespaces are the namespaces the binding delivers into.
	Namespaces []string `json:"namespaces"`
	Role       string   `json:"role"`
	// SecretName is the requested name; empty means the API default.
	SecretName      string                 `json:"secretName"`
	Status          *DatabaseBindingStatus `json:"status,omitempty"`
	ResourceVersion string                 `json:"resourceVersion"`
	CreatedAt       string                 `json:"createdAt"`
}

// DatabaseBindingStatus contains binding status fields.
type DatabaseBindingStatus struct {
	ObservedGeneration int64            `json:"observedGeneration"`
	ObservedRotation   string           `json:"observedRotation"`
	Rotation           *BindingRotation `json:"rotation,omitempty"`
	// Phase is Ready only when every listed namespace is Ready.
	Phase string `json:"phase"`
	// SecretName is the effective credentials Secret name in every listed
	// namespace.
	SecretName string `json:"secretName"`
	Message    string `json:"message"`
	// Namespaces is what was delivered into each namespace. A namespace
	// removed from the binding stays here until it is withdrawn.
	Namespaces []DatabaseBindingNamespaceStatus `json:"namespaces"`
	// Conditions carry the reason behind the phase, e.g. Conflict True
	// (reason SyncConflict) on a Failed binding.
	Conditions []Condition `json:"conditions"`
}

// DatabaseBindingNamespaceStatus is what a binding delivered into one
// namespace.
type DatabaseBindingNamespaceStatus struct {
	DeliveredRotation string `json:"deliveredRotation"`
	Name              string `json:"name"`
	// Host is the in-cluster DNS name applications in the namespace connect
	// to; empty while nothing is delivered.
	Host    string `json:"host"`
	Phase   string `json:"phase"`
	Message string `json:"message"`
}

// Condition is one status condition of a resource.
type Condition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	// ObservedGeneration is the generation of the spec the condition was
	// written for; below the object's generation it has not been judged for
	// the current spec. 0 when the API sends none.
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// ConditionReady is the condition that is True once a cluster or database
// runs with its latest change in effect.
const ConditionReady = "Ready"

// ConditionPoolerReady is the database condition that is True while its
// connection pooler serves. It is absent while the pooler is off.
const ConditionPoolerReady = "PoolerReady"

// ConditionUpgradeInProgress is the condition that reports a major upgrade:
// True with reason ReasonUpgradeWaiting, ReasonPreUpgradeBackup or
// ReasonUpgrading while one is asked for or running, False otherwise.
const ConditionUpgradeInProgress = "UpgradeInProgress"

// Reasons of a database's UpgradeInProgress and Ready conditions while a
// major upgrade is asked for. While one waits, takes its backup, or has
// rolled back or failed, Ready is False with the same reason.
const (
	// ReasonUpgradeWaiting: a check is not met yet; the message says which.
	ReasonUpgradeWaiting = "UpgradeWaiting"
	// ReasonPreUpgradeBackup: the pre-upgrade backup is being taken.
	ReasonPreUpgradeBackup = "PreUpgradeBackup"
	// ReasonUpgrading: the database is offline while it moves to the new
	// major (status.phase is Upgrading).
	ReasonUpgrading = "Upgrading"
	// ReasonUpgradeRolledBack: the upgrade stopped before it changed any
	// data and the database runs its old major. The platform holds it, with
	// no updates, until the version is set back.
	ReasonUpgradeRolledBack = "UpgradeRolledBack"
	// ReasonUpgradeFailed: the upgrade failed; the message says whether the
	// database still runs its old major. Held like ReasonUpgradeRolledBack.
	ReasonUpgradeFailed = "UpgradeFailed"
	// ReasonUpgradeSwitchedOff is the reason of Ready (False) and
	// UpgradeInProgress (False) when the platform stopped offering major
	// upgrades after the version was raised. It holds the database, with the
	// platform's message, until the version is set back.
	ReasonUpgradeSwitchedOff = "UpgradeSwitchedOff"
	// ReasonUpgradeSucceeded is UpgradeInProgress's reason (False) once an
	// upgrade has finished.
	ReasonUpgradeSucceeded = "UpgradeSucceeded"
)

// ConditionVersionUnsupported is True with reason ReasonMajorChangeUnsupported
// while the spec asks for a major the platform does not take. An operator
// before the switched-off reason reports the hold only this way, and leaves
// it stale after the hold ends.
const ConditionVersionUnsupported = "VersionUnsupported"

// ReasonMajorChangeUnsupported is ConditionVersionUnsupported's reason.
const ReasonMajorChangeUnsupported = "MajorChangeUnsupported"

// ReasonReconcileFailed is the reason of a cluster's or database's Ready
// condition while the platform fails to apply its spec and retries. The
// platform does not mark a spec it failed to apply as observed.
const ReasonReconcileFailed = "ReconcileFailed"

// ConditionTrue reports whether the condition of type t is True.
func ConditionTrue(conditions []Condition, t string) bool {
	return findCondition(conditions, t).Status == "True"
}

// ConditionMessage is the message of the condition of type t, "" when
// there is none.
func ConditionMessage(conditions []Condition, t string) string {
	return findCondition(conditions, t).Message
}

// ConditionReason is the reason of the condition of type t, "" when there
// is none.
func ConditionReason(conditions []Condition, t string) string {
	return findCondition(conditions, t).Reason
}

// findCondition is the condition of type t, the zero Condition when there
// is none.
func findCondition(conditions []Condition, t string) Condition {
	for _, c := range conditions {
		if c.Type == t {
			return c
		}
	}
	return Condition{}
}

// CreateDatabaseBindingRequest is the body for creating a binding. The
// database comes from the request path.
type CreateDatabaseBindingRequest struct {
	Tags            map[string]string   `json:"tags,omitempty"`
	LogicalDatabase string              `json:"logicalDatabase,omitempty"`
	RoleName        string              `json:"roleName,omitempty"`
	Credentials     *BindingCredentials `json:"credentials,omitempty"`
	Name            string              `json:"name"`
	Cluster         string              `json:"cluster"`
	Namespaces      []string            `json:"namespaces"`
	Role            string              `json:"role"`
	SecretName      string              `json:"secretName,omitempty"`
}

// PatchDatabaseBindingRequest replaces namespaces and/or enables dedicated credentials.
type PatchDatabaseBindingRequest struct {
	Tags        *map[string]string  `json:"tags,omitempty"`
	Credentials *BindingCredentials `json:"credentials,omitempty"`
	Namespaces  []string            `json:"namespaces,omitempty"`
}

// IsDeletionProtected reports whether err is the API refusing a database or
// registry delete because deletion protection is enabled.
func IsDeletionProtected(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict && apiErr.Code == CodeDeletionProtected
}

// IsDatabasesUnavailable reports whether err is the API saying managed
// databases are not enabled. It is a 404, but says nothing about whether a
// database exists, so IsNotFound is false for it.
func IsDatabasesUnavailable(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound && apiErr.Code == CodeDatabasesUnavailable
}

// GetDatabase returns a single database.
func (c *Client) GetDatabase(ctx context.Context, name string) (*Database, string, error) {
	var db Database
	etag, err := c.request(ctx, http.MethodGet, c.tenantPath("databases", name), nil, &db)
	if err != nil {
		return nil, "", err
	}
	return &db, etag, nil
}

// CreateDatabase creates a new database.
func (c *Client) CreateDatabase(ctx context.Context, req CreateDatabaseRequest) (*Database, string, error) {
	var db Database
	etag, err := c.request(ctx, http.MethodPost, c.tenantPath("databases"), req, &db)
	if err != nil {
		return nil, "", err
	}
	return &db, etag, nil
}

// UpdateDatabase patches a database with optimistic locking.
func (c *Client) UpdateDatabase(ctx context.Context, name, etag string, req PatchDatabaseRequest) (*Database, string, error) {
	var db Database
	newETag, err := c.requestWithETag(ctx, http.MethodPatch, c.tenantPath("databases", name), etag, req, &db)
	if err != nil {
		return nil, "", err
	}
	return &db, newETag, nil
}

// DeleteDatabase deletes a database. It fails with an error matching
// IsDeletionProtected while deletion protection is enabled.
func (c *Client) DeleteDatabase(ctx context.Context, name string) error {
	_, err := c.request(ctx, http.MethodDelete, c.tenantPath("databases", name), nil, nil)
	return err
}

// GetDatabaseBinding returns a single binding of a database and its ETag.
func (c *Client) GetDatabaseBinding(ctx context.Context, database, name string) (*DatabaseBinding, string, error) {
	var binding DatabaseBinding
	etag, err := c.request(ctx, http.MethodGet, c.tenantPath("databases", database, "bindings", name), nil, &binding)
	if err != nil {
		return nil, "", err
	}
	if err := c.resolveBindingFirstDatabase(ctx, &binding); err != nil {
		return nil, "", err
	}
	return &binding, etag, nil
}

// CreateDatabaseBinding binds a database into namespaces of a cluster.
func (c *Client) CreateDatabaseBinding(ctx context.Context, database string, req CreateDatabaseBindingRequest) (*DatabaseBinding, string, error) {
	identity := DatabaseBinding{Database: database, LogicalDatabase: req.LogicalDatabase, SecretName: req.SecretName}
	if err := c.resolveBindingFirstDatabase(ctx, &identity); err != nil {
		return nil, "", err
	}
	var binding DatabaseBinding
	etag, err := c.request(ctx, http.MethodPost, c.tenantPath("databases", database, "bindings"), req, &binding)
	if err != nil {
		return nil, "", err
	}
	binding.FirstLogicalDatabase = identity.FirstLogicalDatabase
	if req.LogicalDatabase == "" {
		binding.FirstLogicalDatabase = binding.LogicalDatabase
	}
	return &binding, etag, nil
}

// UpdateDatabaseBinding replaces a binding's namespaces with optimistic
// locking.
func (c *Client) UpdateDatabaseBinding(ctx context.Context, database, name, etag string, req PatchDatabaseBindingRequest) (*DatabaseBinding, string, error) {
	var binding DatabaseBinding
	newETag, err := c.requestWithETag(ctx, http.MethodPatch, c.tenantPath("databases", database, "bindings", name), etag, req, &binding)
	if err != nil {
		return nil, "", err
	}
	return &binding, newETag, nil
}

// DeleteDatabaseBinding removes a binding.
func (c *Client) DeleteDatabaseBinding(ctx context.Context, database, name string) error {
	_, err := c.request(ctx, http.MethodDelete, c.tenantPath("databases", database, "bindings", name), nil, nil)
	return err
}

// DatabasePostgres distinguishes an absent list from an explicit empty list.
type DatabasePostgres struct {
	Databases  *[]LogicalDatabase `json:"databases,omitempty"`
	Roles      *[]DeclaredRole    `json:"roles,omitempty"`
	Extensions *[]Extension       `json:"extensions,omitempty"`
	// Pooler is the connection pooler. A request sends only the fields to
	// change; a response carries every field, the defaults filled in.
	Pooler *DatabasePooler `json:"pooler,omitempty"`
}

// DatabasePooler is a database's connection pooler. Enabled is a pointer
// so a request can send false; the other fields are left out of a request
// when empty (the API accepts only transaction or session, and 1 or 2).
type DatabasePooler struct {
	Enabled   *bool  `json:"enabled,omitempty"`
	PoolMode  string `json:"poolMode,omitempty"`
	Instances int32  `json:"instances,omitempty"`
}

type DeclaredRole struct {
	Name string `json:"name"`
}
type Extension struct {
	Name string `json:"name"`
}

// BindingCredentials carries a credential mode, never a password.
type BindingCredentials struct {
	Dedicated bool `json:"dedicated"`
}
type BindingRotation struct {
	RequestedAt string `json:"requestedAt"`
	AppliedAt   string `json:"appliedAt"`
	Pending     bool   `json:"pending"`
}
type BindingRotationResponse struct {
	Database    string `json:"database"`
	Binding     string `json:"binding"`
	RequestedAt string `json:"requestedAt"`
}

// RotateDatabaseBindingCredentials requests one rotation; request tokens are opaque.
func (c *Client) RotateDatabaseBindingCredentials(ctx context.Context, database, binding string) (*BindingRotationResponse, error) {
	var result BindingRotationResponse
	_, err := c.request(ctx, http.MethodPost, c.tenantPath("databases", database, "bindings", binding, "rotate-credentials"), nil, &result)
	if err != nil {
		return nil, fmt.Errorf("rotate database binding credentials: %w", err)
	}
	return &result, nil
}

// LogicalDatabase is a PostgreSQL database and its declared schemas.
type LogicalDatabase struct {
	Name    string           `json:"name"`
	Schemas []DatabaseSchema `json:"schemas"`
}
type DatabaseSchema struct {
	Name string `json:"name"`
}
type LogicalDatabaseStatus struct {
	Name    string `json:"name"`
	Phase   string `json:"phase"`
	Message string `json:"message"`
}

// resolveBindingFirstDatabase only reads the current instance when a default
// Secret cannot yet be read from spec/status. Restore source metadata is not an identity.
func (c *Client) resolveBindingFirstDatabase(ctx context.Context, b *DatabaseBinding) error {
	if b.LogicalDatabase == "" || b.SecretName != "" || (b.Status != nil && b.Status.SecretName != "") {
		return nil
	}
	db, _, err := c.GetDatabase(ctx, b.Database)
	if err != nil {
		return fmt.Errorf("confirm binding PostgreSQL identity: %w", err)
	}
	if db.Postgres == nil || db.Postgres.Databases == nil || len(*db.Postgres.Databases) == 0 || (*db.Postgres.Databases)[0].Name == "" {
		return fmt.Errorf("first PostgreSQL database name is unavailable; refresh the database before binding it")
	}
	b.FirstLogicalDatabase = (*db.Postgres.Databases)[0].Name
	return nil
}
