package ontology

import (
	"strings"
	"testing"
)

const blank = `{"version":1,"base_revision":0,"corpus":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","sources":[],"concepts":[],"relations":[],"corrections":[],"rejected_merges":[]}`

func TestStrictDecode(t *testing.T) {
	if _, err := Decode(strings.NewReader(blank)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ from, to, failure string }{
		{`"version":1`, `"version":2`, "version"},
		{`"version":1`, `"version":1,"version":1`, "duplicate field"},
		{`"sources"`, `"ſources"`, "field names"},
		{`"version"`, `"VERSION"`, "field names"},
		{`"version":1`, `"version":1,"extra":1`, "unknown field"},
		{`"sources":[]`, `"sources":[{"id":"g-one","id":"g-foo","fingerprint":"a"}]`, "duplicate field"},
		{`"sources":[]`, `"sources":[{"id":"g-one","fingerprint":"a","title":"x"}]`, "unknown field"},
		{`"sources":[]`, `"sources":null`, "null"},
		{`,"base_revision":0`, "", "base_revision"},
		{`,"relations":[]`, "", "arrays are required"},
		{`"base_revision":0`, `"base_revision":0.1`, "cannot unmarshal"},
		{`"rejected_merges":[]`, `"rejected_merges":[{"a":"c-x","b":"c-x","reason":"bad"}]`, "invalid or duplicate"},
		{`,"relations":[]`, `,"relations":` + strings.Repeat("[", 32), "nested too deeply"},
		{`[]}`, `[]} []`, "unexpected data"},
		{`[]}`, `[]`, "unexpected end"},
	} {
		in := strings.Replace(blank, tc.from, tc.to, 1)
		_, err := Decode(strings.NewReader(in))
		if err == nil || !strings.Contains(err.Error(), tc.failure) {
			t.Errorf("%q: got %v, want %q", in, err, tc.failure)
		}
	}
	if _, err := Decode(strings.NewReader(strings.Repeat(" ", MaxPayload+1))); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("oversize got %v", err)
	}
}
