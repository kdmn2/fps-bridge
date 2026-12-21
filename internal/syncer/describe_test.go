package syncer

import (
	"strings"
	"testing"

	"fps-bridge/internal/bmm"
)

func TestDescribeAddsFacts(t *testing.T) {
	p := &bmm.Package{Title: "T", Authors: []string{"A", "B"}, Summary: "32 maps", Description: "Long text",
		Categories: []string{"c1"}, Tags: []string{"t1", "gone"}, Games: []string{"doom2"}}
	tax := &bmm.Taxonomy{Categories: []bmm.Named{{ID: "c1", Name: "Megawad"}},
		Tags: []bmm.Named{{ID: "t1", Name: "Slaughter"}}, Games: []bmm.Named{{ID: "doom2", Name: "Doom II"}}}
	e := describe(p, &bmm.Release{Version: "1.2", Notes: "fixed"}, tax)
	for _, want := range []string{"Category: Megawad", "Tags: Slaughter", "For: Doom II", "Version: 1.2", "32 maps", "Long text", "Release notes: fixed"} {
		if !strings.Contains(e.Description, want) {
			t.Errorf("missing %q in %q", want, e.Description)
		}
	}
	if e.Author != "A, B" || strings.Contains(e.Description, "gone") {
		t.Errorf("bad entry %+v", e)
	}
	plain := describe(&bmm.Package{Title: "X", Summary: "s"}, nil, &bmm.Taxonomy{})
	if plain.Description != "s" {
		t.Errorf("plain = %q", plain.Description)
	}
}

func TestDescribePrefersThePackageVersion(t *testing.T) {
	e := describe(&bmm.Package{Title: "T", Version: "2.0"}, &bmm.Release{Version: "1.0 (3)"}, &bmm.Taxonomy{})
	if !strings.Contains(e.Description, "Version: 2.0") || strings.Contains(e.Description, "1.0 (3)") {
		t.Errorf("description = %q", e.Description)
	}
}
