package plan

import (
	"strings"
	"testing"
)

func TestReferenceDocumentsEveryType(t *testing.T) {
	for _, typ := range TypeNames() {
		row := "| `" + typ + "` |"
		if !strings.Contains(Reference, row) {
			t.Errorf("reference.md has no table row for %q", typ)
			continue
		}
		// The row must name each type-specific field.
		line := Reference[strings.Index(Reference, row):]
		line = line[:strings.Index(line, "\n")]
		for _, key := range specs[typ].keys {
			if !strings.Contains(line, "`"+key+"`") {
				t.Errorf("reference.md row for %q does not mention field %q", typ, key)
			}
		}
	}
}

func TestReferenceExampleParses(t *testing.T) {
	const open, close = "````markdown\n", "\n````"
	start := strings.Index(Reference, open)
	if start < 0 {
		t.Fatal("reference.md has no ````markdown example")
	}
	example := Reference[start+len(open):]
	example = example[:strings.Index(example, close)+1]
	p, err := Parse([]byte(example))
	if err != nil {
		t.Fatalf("reference example does not parse:\n%v", err)
	}
	if Format(p) != example {
		t.Errorf("reference example is not in canonical form; Format gives:\n%s", Format(p))
	}
}
