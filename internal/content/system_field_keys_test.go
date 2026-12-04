package content

import (
	"encoding/json"
	"testing"
)

func TestPreserveSystemFieldKeys(t *testing.T) {
	t.Parallel()
	stored := []byte(`{"editorial_key":"old","_seo_indexable_manual":true}`)

	// Resubmission without the marker keeps it; editorial keys use the new values.
	got := preserveSystemFieldKeys([]byte(`{"editorial_key":"new"}`), stored)
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if m["_seo_indexable_manual"] != true {
		t.Errorf("system key dropped: %s", got)
	}
	if m["editorial_key"] != "new" {
		t.Errorf("editorial key not updated: %s", got)
	}

	// An explicit incoming system key wins over the stored one.
	got = preserveSystemFieldKeys([]byte(`{"_seo_indexable_manual":false}`), stored)
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if m["_seo_indexable_manual"] != false {
		t.Errorf("incoming system key overridden: %s", got)
	}

	// No stored system keys — bag passes through untouched.
	in := []byte(`{"editorial_key":"new"}`)
	if got := preserveSystemFieldKeys(in, []byte(`{"x":1}`)); string(got) != string(in) {
		t.Errorf("unexpected merge: %s", got)
	}
}
