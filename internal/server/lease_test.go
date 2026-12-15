package server

import (
	"strings"
	"testing"
)

func TestLeasesAPI(t *testing.T) {
	ts := newTestServer(t)

	if code, _ := do(t, ts, "POST", "/projects", js, `{"key":"ET"}`); code != 201 {
		t.Fatalf("create project: %d", code)
	}
	if code, _ := do(t, ts, "POST", "/projects/ET/issues", js, `{"title":"One"}`); code != 201 {
		t.Fatalf("create issue 1: %d", code)
	}
	if code, _ := do(t, ts, "POST", "/projects/ET/issues", js, `{"title":"Two"}`); code != 201 {
		t.Fatalf("create issue 2: %d", code)
	}

	// Bad TTL returns 400.
	if code, _ := do(t, ts, "POST", "/issues/claim", js, `{"refs":["ET-1"],"owner":"alice","ttl":"not-a-dur"}`); code != 400 {
		t.Errorf("bad ttl: %d, want 400", code)
	}

	// Claim ET-1 as alice.
	var list []map[string]any
	code := doInto(t, ts, "POST", "/issues/claim", js, `{"refs":["ET-1"],"owner":"alice","ttl":"1h"}`, &list)
	if code != 200 || len(list) != 1 || list[0]["lease_owner"] != "alice" || list[0]["lease_expires_at"] == nil {
		t.Fatalf("claim ET-1: %d %v", code, list)
	}

	// Conflict on ET-1 as bob returns 409 naming alice.
	code, errBody := do(t, ts, "POST", "/issues/claim", js, `{"refs":["ET-1"],"owner":"bob"}`)
	if code != 409 || !strings.Contains(errBody["error"].(string), "alice") {
		t.Fatalf("conflict claim: %d %v", code, errBody)
	}

	// Release ET-1 as bob without force returns 409.
	if code, _ := do(t, ts, "POST", "/issues/ET-1/release", js, `{"owner":"bob"}`); code != 409 {
		t.Errorf("non-owner release: %d, want 409", code)
	}

	// Force release clears lease and resets status to open.
	code, rel := do(t, ts, "POST", "/issues/ET-1/release", js, `{"force":true}`)
	if code != 200 || rel["status"] != "open" || rel["lease_owner"] != nil || rel["lease_expires_at"] != nil {
		t.Fatalf("force release: %d %v", code, rel)
	}
}
