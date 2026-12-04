package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// tagsToAPI converts a known, validated map at apply time.
func tagsToAPI(tags types.Map) map[string]string {
	out := make(map[string]string, len(tags.Elements()))
	for key, value := range tags.Elements() {
		out[key] = value.(types.String).ValueString()
	}
	return out
}

// tagsPatch preserves omission versus an explicit empty replacement.
//
//nolint:gocritic // A pointer distinguishes an omitted PATCH from an empty-map replacement.
func tagsPatch(plan, prior types.Map) *map[string]string {
	if plan.IsUnknown() || plan.Equal(prior) {
		return nil
	}
	tags := tagsToAPI(plan)
	return &tags
}

// tagsFromAPI normalises absent tags from older APIs to a known empty map.
func tagsFromAPI(tags map[string]string) types.Map {
	elems := make(map[string]attr.Value, len(tags))
	for key, value := range tags {
		elems[key] = types.StringValue(value)
	}
	return types.MapValueMust(types.StringType, elems)
}

func tagsChanged(prior types.Map, current map[string]string) bool {
	// Pre-tags state has the same ownership as an empty map.
	return !tagsFromAPI(tagsToAPI(prior)).Equal(tagsFromAPI(current))
}
