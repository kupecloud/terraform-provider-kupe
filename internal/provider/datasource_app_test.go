package provider

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	datasourceschema "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	resourceschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The data sources read back what the resources wrote to the same mock, so a
// value in a check is the platform's, not the configuration's.
func TestAccAppDataSources(t *testing.T) {
	shrinkPollInterval(t)
	mock := newMockKupeAPI()
	defer mock.close()
	config := testAccAppEnvironmentConfig(mock.url(), "a", `secrets = [{ name = "payments", path = "apps/shop" }]`) + `
data "kupe_app" "read" {
  name = kupe_app.environment_parent.name
}
data "kupe_app_environment" "read" {
  app  = kupe_app_environment.test.app
  name = kupe_app_environment.test.name
}
`
	const app, env = "data.kupe_app.read", "data.kupe_app_environment.read"
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{{
		Config: config,
		Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(app, "name", "shop"),
			resource.TestCheckResourceAttr(app, "deletion_protection", "false"),
			resource.TestCheckResourceAttrPair(app, "phase", "kupe_app.environment_parent", "phase"),
			resource.TestCheckResourceAttrPair(app, "created_at", "kupe_app.environment_parent", "created_at"),
			resource.TestCheckNoResourceAttr(app, "etag"),
			resource.TestCheckResourceAttr(env, "app", "shop"),
			resource.TestCheckResourceAttr(env, "name", "production"),
			resource.TestCheckResourceAttr(env, "cluster", "europe"),
			resource.TestCheckResourceAttr(env, "phase", "Running"),
			resource.TestCheckResourceAttr(env, "address", "https://shop-production.example.com"),
			resource.TestCheckResourceAttr(env, "namespace", "app-shop-production"),
			resource.TestCheckResourceAttr(env, "runtime.port", "8080"),
			resource.TestCheckResourceAttr(env, "runtime.resources.requests.cpu", "50m"),
			resource.TestCheckResourceAttr(env, "secrets.0.path", "apps/shop"),
			resource.TestCheckResourceAttr(env, "deployment_phase", "Succeeded"),
			resource.TestCheckResourceAttrPair(env, "active_release", appEnvironmentAddr, "active_release"),
			resource.TestCheckResourceAttrPair(env, "requested_release", appEnvironmentAddr, "requested_release"),
			resource.TestCheckResourceAttrPair(env, "last_successful_release", appEnvironmentAddr, "last_successful_release"),
			resource.TestMatchResourceAttr(env, "active_release", regexp.MustCompile(`^shop-production-\d+$`)),
			resource.TestCheckNoResourceAttr(env, "etag"),
			resource.TestCheckNoResourceAttr(env, "timeouts"),
		),
	}}})
}

func TestAccAppEnvironmentDataSource_Missing(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	mock.apps["shop"] = map[string]any{"name": "shop"}
	resource.UnitTest(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: []resource.TestStep{{
		Config: testAccProviderConfig(mock.url()) + `
data "kupe_app_environment" "read" {
  app  = "shop"
  name = "staging"
}
`,
		ExpectError: regexp.MustCompile(`failed to read app environment`),
	}}})
}

// Every attribute of the resource but etag and timeouts is in the data
// source, computed, with the same sensitivity at every level, so the two
// cannot drift and a sensitive value is never shown in plain text.
func TestAppEnvironmentDataSourceSchemaFollowsTheResource(t *testing.T) {
	var resp datasource.SchemaResponse
	NewAppEnvironmentDataSource().Schema(context.Background(), datasource.SchemaRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	source := testResourceSchema(t, NewAppEnvironmentResource())
	for key := range source.Schema.Attributes {
		_, ok := resp.Schema.Attributes[key]
		if want := key != "etag" && key != "timeouts"; ok != want {
			t.Errorf("attribute %q in data source: %v, want %v", key, ok, want)
		}
	}
	for key, attribute := range resp.Schema.Attributes {
		if key == "app" || key == "name" {
			if !attribute.IsRequired() {
				t.Errorf("%q must be required", key)
			}
			continue
		}
		if key == "tags" {
			continue
		}
		compareComputedAttribute(t, key, source.Schema.Attributes[key], attribute)
	}
}

// compareComputedAttribute checks that got is want as a computed-only data
// source attribute with the sensitivity of want, nested attributes included.
func compareComputedAttribute(t *testing.T, path string, want resourceschema.Attribute, got datasourceschema.Attribute) {
	t.Helper()
	if !got.IsComputed() || got.IsOptional() || got.IsRequired() {
		t.Errorf("%s must be computed only", path)
	}
	if got.IsSensitive() != want.IsSensitive() {
		t.Errorf("%s sensitive = %v, want %v", path, got.IsSensitive(), want.IsSensitive())
	}
	var wantNested map[string]resourceschema.Attribute
	switch a := want.(type) {
	case resourceschema.SingleNestedAttribute:
		wantNested = a.Attributes
	case resourceschema.ListNestedAttribute:
		wantNested = a.NestedObject.Attributes
	}
	var gotNested map[string]datasourceschema.Attribute
	switch a := got.(type) {
	case datasourceschema.SingleNestedAttribute:
		gotNested = a.Attributes
	case datasourceschema.ListNestedAttribute:
		gotNested = a.NestedObject.Attributes
	}
	if len(wantNested) != len(gotNested) {
		t.Errorf("%s has %d nested attributes, want %d", path, len(gotNested), len(wantNested))
	}
	for key, child := range wantNested {
		if gotChild, ok := gotNested[key]; !ok {
			t.Errorf("%s.%s missing", path, key)
		} else {
			compareComputedAttribute(t, path+"."+key, child, gotChild)
		}
	}
}

// The environment's own schema has no sensitive attribute today, so each
// kind is checked here, at the top and nested, sensitive and not.
func TestComputedDataSourceAttributeKeepsSensitivity(t *testing.T) {
	for _, sensitive := range []bool{true, false} {
		leaves := map[string]resourceschema.Attribute{
			"string": resourceschema.StringAttribute{Optional: true, Sensitive: sensitive},
			"int64":  resourceschema.Int64Attribute{Optional: true, Sensitive: sensitive},
			"bool":   resourceschema.BoolAttribute{Optional: true, Sensitive: sensitive},
			"list":   resourceschema.ListAttribute{Optional: true, Sensitive: sensitive, ElementType: types.StringType},
			"set":    resourceschema.SetAttribute{Optional: true, Sensitive: sensitive, ElementType: types.StringType},
			"map":    resourceschema.MapAttribute{Optional: true, Sensitive: sensitive, ElementType: types.StringType},
		}
		attributes := map[string]resourceschema.Attribute{
			"single": resourceschema.SingleNestedAttribute{Optional: true, Sensitive: sensitive, Attributes: leaves},
			"list_nested": resourceschema.ListNestedAttribute{Optional: true, Sensitive: sensitive,
				NestedObject: resourceschema.NestedAttributeObject{Attributes: leaves}},
		}
		for key, leaf := range leaves {
			attributes[key] = leaf
		}
		for key, attribute := range attributes {
			got, err := computedDataSourceAttribute(attribute)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			compareComputedAttribute(t, fmt.Sprintf("%s/sensitive=%v", key, sensitive), attribute, got)
		}
	}
}

func TestComputedDataSourceAttributeRefusesAnUnknownKind(t *testing.T) {
	_, err := computedDataSourceAttribute(resourceschema.Float64Attribute{Optional: true})
	if err == nil || !strings.Contains(err.Error(), "Float64Attribute") {
		t.Fatalf("want an error naming the kind, got %v", err)
	}
	if _, err := withDescription(datasourceschema.Float64Attribute{Computed: true}, "x"); err == nil {
		t.Fatal("want an error for a kind withDescription cannot describe")
	}
}
