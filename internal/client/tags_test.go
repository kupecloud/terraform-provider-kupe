package client

import (
	"encoding/json"
	"reflect"
	"testing"
)

// All eight wire contracts distinguish omitted patches from clearing tags.
func TestTagsWireContract(t *testing.T) {
	for _, tt := range []struct {
		name                    string
		response, create, patch any
	}{
		{"cluster", &Cluster{}, &CreateClusterRequest{}, &PatchClusterRequest{}},
		{"database", &Database{}, &CreateDatabaseRequest{}, &PatchDatabaseRequest{}},
		{"registry", &Registry{}, &CreateRegistryRequest{}, &PatchRegistryRequest{}},
		{"secret", &Secret{}, &CreateSecretRequest{}, &PatchSecretRequest{}},
		{"database binding", &DatabaseBinding{}, &CreateDatabaseBindingRequest{}, &PatchDatabaseBindingRequest{}},
		{"registry binding", &RegistryBinding{}, &CreateRegistryBindingRequest{}, &PatchRegistryBindingRequest{}},
		{"app", &App{}, &CreateAppRequest{}, &PatchAppRequest{}},
		{"app environment", &AppEnvironment{}, &CreateAppEnvironmentRequest{}, &PatchAppEnvironmentRequest{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tags := map[string]string{"cost=center": "", "Team": "équipe"}
			if err := json.Unmarshal([]byte(`{"tags":{"cost=center":"","Team":"équipe"}}`), tt.response); err != nil {
				t.Fatal(err)
			}
			if got := reflect.ValueOf(tt.response).Elem().FieldByName("Tags").Interface(); !reflect.DeepEqual(got, tags) {
				t.Fatalf("response tags = %v", got)
			}
			for _, req := range []any{tt.create, tt.patch} {
				raw, err := json.Marshal(req)
				if err != nil {
					t.Fatal(err)
				}
				var body map[string]json.RawMessage
				if err := json.Unmarshal(raw, &body); err != nil {
					t.Fatal(err)
				}
				if _, ok := body["tags"]; ok {
					t.Fatalf("zero request sent tags: %s", raw)
				}
			}
			reflect.ValueOf(tt.create).Elem().FieldByName("Tags").Set(reflect.ValueOf(tags))
			raw, err := json.Marshal(tt.create)
			if err != nil {
				t.Fatal(err)
			}
			var body struct {
				Tags map[string]string `json:"tags"`
			}
			if err := json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(body.Tags, tags) {
				t.Fatalf("create tags = %v", body.Tags)
			}
			for _, tags := range []map[string]string{tags, {}} {
				reflect.ValueOf(tt.patch).Elem().FieldByName("Tags").Set(reflect.ValueOf(&tags))
				raw, err := json.Marshal(tt.patch)
				if err != nil {
					t.Fatal(err)
				}
				want, err := json.Marshal(struct {
					Tags map[string]string `json:"tags"`
				}{tags})
				if err != nil {
					t.Fatal(err)
				}
				if string(raw) != string(want) {
					t.Fatalf("tags-only patch = %s, want %s", raw, want)
				}
			}
		})
	}
}

func TestTagsPatchListsCanStillClear(t *testing.T) {
	for _, request := range []any{PatchSecretRequest{Sync: &[]SyncTarget{}}, PatchRegistryBindingRequest{PushNamespaces: &[]string{}}} {
		raw, err := json.Marshal(request)
		if err != nil {
			t.Fatal(err)
		}
		if string(raw) != `{"sync":[]}` && string(raw) != `{"pushNamespaces":[]}` {
			t.Fatalf("clear = %s", raw)
		}
	}
}
