package provider

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

func TestTagsMockETagCompatibility(t *testing.T) {
	legacy := `"uid.3"`
	for _, tags := range []any{nil, map[string]any{}, map[string]string{}} {
		if got := mockTaggedETag("uid", 3, tags); got != legacy {
			t.Fatalf("empty tags changed ETag: %s", got)
		}
	}
	first := mockTaggedETag("uid", 3, map[string]string{"b": "two", "a": "one"})
	if !regexp.MustCompile(`^"uid\.3\.[0-9a-f]{8}"$`).MatchString(first) {
		t.Fatalf("tag hash ETag = %s", first)
	}
	if first != mockTaggedETag("uid", 3, map[string]any{"a": "one", "b": "two"}) {
		t.Fatal("map representation or order changed hash")
	}
	if first == mockTaggedETag("uid", 3, map[string]string{"a": "one", "b": "other"}) {
		t.Fatal("tag change with the same generation kept ETag")
	}
}

func TestTagsMockRequiresIfMatch(t *testing.T) {
	mock := newMockKupeAPI()
	defer mock.close()
	for _, route := range []string{"clusters/test", "databases/test", "registries/registry", "secrets/test", "databases/test/bindings/test", "registries/registry/bindings/test", "apps/test", "apps/test/environments/test"} {
		t.Run(route, func(t *testing.T) {
			req, err := http.NewRequestWithContext(context.Background(), http.MethodPatch, mock.url()+"/api/v1/tenants/acme/"+route, strings.NewReader(`{"tags":{}}`))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := mock.server.Client().Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusPreconditionRequired {
				t.Fatalf("PATCH without If-Match = %d, want 428", resp.StatusCode)
			}
		})
	}
}
