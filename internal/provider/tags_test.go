package provider

import (
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestTagsConversions(t *testing.T) {
	empty := tagsFromAPI(nil)
	if empty.IsNull() || empty.IsUnknown() || len(empty.Elements()) != 0 {
		t.Fatalf("absent tags = %v", empty)
	}
	tags := map[string]string{"Team": "équipe", "team": "", " a ": " b "}
	value := tagsFromAPI(tags)
	if !reflect.DeepEqual(tagsToAPI(value), tags) {
		t.Fatal("round trip changed exact keys/values")
	}
	if tagsPatch(value, value) != nil || tagsPatch(types.MapUnknown(types.StringType), value) != nil {
		t.Fatal("unchanged or unknown plan sent a patch")
	}
	clear := tagsPatch(empty, value)
	if clear == nil || *clear == nil || len(*clear) != 0 {
		t.Fatal("clear was omitted or null")
	}
	if tagsChanged(value, tags) || tagsChanged(types.MapNull(types.StringType), nil) || !tagsChanged(empty, tags) {
		t.Fatal("wrong whole-map conflict comparison")
	}
	if !tagsChanged(value, map[string]string{"Team": "équipe", " a ": " b "}) {
		t.Fatal("empty value confused with missing key")
	}
	// Map values are exact and sorted only on the JSON wire.
	reordered := types.MapValueMust(types.StringType, map[string]attr.Value{"team": types.StringValue(""), "Team": types.StringValue("équipe"), " a ": types.StringValue(" b ")})
	if tagsPatch(reordered, value) != nil {
		t.Fatal("key order caused a patch")
	}
}
