package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// maxNameLength is the Kubernetes object name limit kupe-api enforces.
const maxNameLength = 63

// rejectInPlaceChange fails the plan when the value of an existing resource
// changes. It is for fields the API cannot change where replacing the
// resource would destroy data: the user should see an error and decide how
// to migrate, not a plan that silently deletes and recreates. summary says
// why; detail says what to do instead.
func rejectInPlaceChange(summary, detail string) planmodifier.String {
	return rejectInPlaceChangeModifier{summary: summary, detail: detail}
}

type rejectInPlaceChangeModifier struct {
	summary, detail string
}

func (m rejectInPlaceChangeModifier) Description(_ context.Context) string {
	return "Cannot be changed after creation."
}

func (m rejectInPlaceChangeModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m rejectInPlaceChangeModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.IsUnknown() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, m.summary,
		fmt.Sprintf("%s is %q and cannot change to %q in place. %s",
			req.Path, req.StateValue.ValueString(), req.PlanValue.ValueString(), m.detail))
}

// storageNeverShrinks fails the plan when a storage quantity decreases.
// Volumes can only grow, so the API would refuse the change at apply time;
// failing the plan shows the problem before anything is applied. Values it
// cannot parse are left for the API to validate.
func storageNeverShrinks() planmodifier.String {
	return storageNeverShrinksModifier{}
}

type storageNeverShrinksModifier struct{}

func (m storageNeverShrinksModifier) Description(_ context.Context) string {
	return "Storage can only grow."
}

func (m storageNeverShrinksModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m storageNeverShrinksModifier) PlanModifyString(_ context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.IsUnknown() || req.StateValue.IsNull() {
		return
	}
	planned, okPlanned := parseSizeQuantity(req.PlanValue.ValueString())
	current, okCurrent := parseSizeQuantity(req.StateValue.ValueString())
	if !okPlanned || !okCurrent || planned.Cmp(current) >= 0 {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path,
		"Storage cannot shrink",
		fmt.Sprintf("%s is %s and can only grow: %s is smaller. Keep the current size or set a larger one.",
			req.Path, req.StateValue.ValueString(), req.PlanValue.ValueString()))
}

// versionMovesUp fails the plan when an engine major version moves down,
// except back to the major the database runs: that cancels an upgrade that
// is waiting, taking its backup, rolled back or failed, and the API admits
// it whatever the platform offers. A raise passes and plans as an update in
// place: whether the platform offers major upgrades is for the API to say at
// apply time, since the provider cannot see the switch. Versions it cannot
// read, and a lowering when the running version is not known yet, are left
// for the API to validate.
func versionMovesUp() planmodifier.String {
	return versionMovesUpModifier{}
}

type versionMovesUpModifier struct{}

func (m versionMovesUpModifier) Description(_ context.Context) string {
	return "The major version can only move up, or back to the major the database runs."
}

func (m versionMovesUpModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m versionMovesUpModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || req.PlanValue.IsUnknown() || req.PlanValue.IsNull() ||
		req.StateValue.IsNull() || req.PlanValue.Equal(req.StateValue) {
		return
	}
	planned, okPlanned := majorOf(req.PlanValue.ValueString())
	current, okCurrent := majorOf(req.StateValue.ValueString())
	if !okPlanned || !okCurrent || planned == current {
		return
	}
	var running types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("current_version"), &running)...)
	if resp.Diagnostics.HasError() {
		return
	}
	runningMajorVersion, okRunning := majorOf(running.ValueString())
	if planned > current {
		// Raising a version left below the running major upgrades nothing.
		if !okRunning || planned > runningMajorVersion {
			resp.Diagnostics.AddAttributeWarning(req.Path, "Major version upgrade takes the database offline",
				fmt.Sprintf("Raising %s from %q to %q upgrades the database in place: the database is offline "+
					"while it upgrades, and a finished upgrade cannot be undone.",
					req.Path, req.StateValue.ValueString(), req.PlanValue.ValueString()))
		}
		return
	}
	if !okRunning || planned == runningMajorVersion {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Database major version can only move up",
		fmt.Sprintf("%s is %q and cannot change to %q: a database's major version can only move up. Set it "+
			"back to the major the database runs (%d) only to cancel an upgrade.",
			req.Path, req.StateValue.ValueString(), req.PlanValue.ValueString(), runningMajorVersion))
}

// databaseBindingNameDefault plans the binding name when it is not
// configured. kupe-api requires a name and has no default, so the provider
// derives "{database}-{cluster}-{role}" for an omitted/null logical selection
// or one equal to the normalised instance name. Other explicit selections include
// the logical name, including a differently named restored first database. Mutable
// namespaces are left out (docs-internal standards/bindings.md rule 25). A second binding of the same role of a
// database into the same cluster needs its own name. An existing binding
// keeps the name it has, so importing one or removing `name` from
// configuration never forces a replacement.
func databaseBindingNameDefault() planmodifier.String {
	return databaseBindingNameDefaultModifier{}
}

type databaseBindingNameDefaultModifier struct{}

// databaseBindingNameParts are the attributes the default name joins, in order.
var databaseBindingNameParts = []string{"database", "logical_database", "cluster", "role"}

func (m databaseBindingNameDefaultModifier) Description(_ context.Context) string {
	return "Defaults to \"{database}-{cluster}-{role}\" when `logical_database` is omitted or null, or equals the instance name with hyphens replaced by underscores. Other explicit selections, including a differently named restored first database, use \"{database}-{logical_database}-{cluster}-{role}\". An unknown `logical_database` defers the default until it is known. Uses `role_name` for custom bindings and replaces underscores with hyphens. Set `name` explicitly if the default is taken, longer than 63 characters, or you need a second binding of the same role into the same cluster."
}

func (m databaseBindingNameDefaultModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m databaseBindingNameDefaultModifier) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	if !req.State.Raw.IsNull() {
		resp.PlanValue = req.StateValue
		return
	}
	parts := make([]string, 0, len(databaseBindingNameParts))
	for _, attr := range databaseBindingNameParts {
		var v types.String
		if attr == "logical_database" {
			if _, exists := req.Config.Schema.GetAttributes()[attr]; !exists {
				continue
			}
			resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attr), &v)...)
			// Omission selects the first database. An explicit unknown may
			// resolve to any entry, so defer its computed name until then.
			if v.IsUnknown() {
				return
			}
			var database types.String
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("database"), &database)...)
			if !isSet(v) || v.ValueString() == strings.ReplaceAll(database.ValueString(), "-", "_") {
				continue
			}
			v = types.StringValue(strings.ReplaceAll(v.ValueString(), "_", "-"))
		} else {
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attr), &v)...)
		}
		if resp.Diagnostics.HasError() || v.IsUnknown() || v.IsNull() {
			return
		}
		if attr == "role" && v.ValueString() == "custom" {
			resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("role_name"), &v)...)
			if resp.Diagnostics.HasError() || !isSet(v) {
				return
			}
			v = types.StringValue(strings.ReplaceAll(v.ValueString(), "_", "-"))
		}
		parts = append(parts, v.ValueString())
	}
	name := strings.Join(parts, "-")
	if len(name) > maxNameLength {
		resp.Diagnostics.AddAttributeError(req.Path,
			"Default binding name too long",
			fmt.Sprintf("The default name %q is longer than %d characters. Set `name` explicitly.", name, maxNameLength))
		return
	}
	resp.PlanValue = types.StringValue(name)
}

// sourcePlan plans `source` on kupe_database, which only matters on create.
// Unset in configuration, the database keeps what it was restored from
// (null when it was not restored, and null for a new database). Set, it is
// planned exactly as configured: its fields are computed so that an unset
// `source` keeps them, but a field left out of a configured `source` is
// null, not the value it had, so dropping `point_in_time` is a change.
func sourcePlan() planmodifier.Object {
	return sourcePlanModifier{}
}

type sourcePlanModifier struct{}

func (m sourcePlanModifier) Description(_ context.Context) string {
	return "Kept from state when unset; planned as configured when set."
}

func (m sourcePlanModifier) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (m sourcePlanModifier) PlanModifyObject(_ context.Context, req planmodifier.ObjectRequest, resp *planmodifier.ObjectResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	// On create the state value is a null object, so an unset `source`
	// plans null.
	if req.ConfigValue.IsNull() {
		resp.PlanValue = req.StateValue
		return
	}
	resp.PlanValue = req.ConfigValue
}
