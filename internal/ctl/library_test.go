package ctl

import (
	"reflect"
	"testing"

	"fps-bridge/internal/bmm"
	"fps-bridge/internal/config"
)

func TestLibraryAndPlanGames(t *testing.T) {
	cols := []bmm.Collection{
		{CollectionID: "mixed", Name: "Mixed", PackageIDs: []string{"d1", "q1", "q2a", "draft", "unreal"}},
		{CollectionID: "duke", Name: "Duke", PackageIDs: []string{"b1", "b2"}},
		{CollectionID: "hl", Name: "HL", PackageIDs: []string{"h1"}},
		{CollectionID: "empty", Name: "Empty"},
	}
	released := map[string]string{"d1": "doom", "q1": "quake", "q2a": "quake2", "unreal": "", "b1": "build", "b2": "build", "h1": "halflife"}
	shown := []string{"doom", "quake", "quake2", "build"} // Half-Life hidden
	lib := libraryCollections(cols, released, shown)
	if len(lib) != 3 || lib[0].CollectionID != "mixed" || lib[1].CollectionID != "duke" || lib[2].CollectionID != "empty" {
		t.Fatalf("library = %+v", lib)
	}
	if got := lib[0].GameList(); !reflect.DeepEqual(got, []string{"doom", "quake", "quake2"}) || len(lib[0].PackageIDs) != 3 {
		t.Fatalf("mixed games = %v, packages %v", got, lib[0].PackageIDs)
	}

	prev := map[string][]string{"quake": {"old"}}
	plans := planGames([]string{"mixed"}, lib, func(g string) []string { return prev[g] }, shown, "")
	want := []gamePlan{{"doom", []string{"mixed"}}, {"quake", []string{"mixed"}}, {"quake2", []string{"mixed"}}}
	if !reflect.DeepEqual(plans, want) {
		t.Fatalf("plans = %+v", plans)
	}
	// Unticking everything still runs games that had a choice, to remove their packages.
	plans = planGames(nil, lib, func(g string) []string { return prev[g] }, shown, "")
	if !reflect.DeepEqual(plans, []gamePlan{{"quake", []string{}}}) {
		t.Fatalf("plans without selection = %+v", plans)
	}
	// The filter limits the sync to one game.
	plans = planGames([]string{"mixed", "duke"}, lib, func(string) []string { return nil }, shown, config.GameBuild)
	if !reflect.DeepEqual(plans, []gamePlan{{"build", []string{"duke"}}}) {
		t.Fatalf("build plans = %+v", plans)
	}
}

func TestShownGames(t *testing.T) {
	c := config.Config{HiddenGames: []string{"halflife"}}
	if got := c.ShownGames(); !reflect.DeepEqual(got, []string{"doom", "quake", "quake2", "build"}) || c.Shown("halflife") {
		t.Fatalf("shown = %v", got)
	}
}

func TestLibraryItemsOtherAndSinglePackages(t *testing.T) {
	cols := []bmm.Collection{
		{CollectionID: "col_j", Name: "Jams", PackageIDs: []string{"pkg_q1", "pkg_d1"}},
	}
	pkgs := map[string]bmm.ReleasedPackage{
		"pkg_q1": {Family: "quake", Title: "Q one"}, "pkg_d1": {Family: "doom", Title: "D one"},
		"pkg_q2": {Family: "quake", Title: "b loose"}, "pkg_q3": {Family: "quake", Title: "A loose"},
		"pkg_h1": {Family: "halflife", Title: "hidden game"},
	}
	released := map[string]string{}
	for id, p := range pkgs {
		released[id] = p.Family
	}
	shown := []string{"doom", "quake"}
	have := func(game, id string) bool { return id == "pkg_q1" }
	lib := withItems(libraryCollections(cols, released, shown), cols, pkgs, shown, have)
	if len(lib) != 2 || !lib[1].Other || lib[1].CollectionID != "other" {
		t.Fatalf("library = %+v", lib)
	}
	if it := lib[0].Items; len(it) != 2 || it[0] != (LibraryItem{"pkg_q1", "Q one", "quake", true, nil}) || it[1].Game != "doom" {
		t.Fatalf("items = %+v", it)
	}
	if it := lib[1].Items; len(it) != 2 || it[0].ID != "pkg_q3" || it[1].ID != "pkg_q2" || lib[1].Games["quake"] != 2 {
		t.Fatalf("other = %+v", lib[1])
	}

	// Unticking one package of a collection chosen whole keeps the others one by one.
	chosen := map[string]bool{"col_j": true}
	quakeItems := lib[0].ItemsFor("quake")
	lib[0].ToggleItem(chosen, quakeItems, "pkg_q1")
	if chosen["col_j"] || chosen["pkg_q1"] || !chosen["pkg_d1"] {
		t.Fatalf("after unticking one = %v", chosen)
	}
	if whole, n := lib[0].ChoiceState(chosen, lib[0].Items); whole || n != 1 {
		t.Fatalf("state = %v %d", whole, n)
	}
	lib[0].ToggleWhole(chosen, lib[0].Items) // part chosen: clears it
	if len(selectedIDs(chosen)) != 0 {
		t.Fatalf("after clearing = %v", chosen)
	}
	lib[0].ToggleWhole(chosen, lib[0].Items)
	if !chosen["col_j"] {
		t.Fatal("whole collection not ticked")
	}

	// Single packages go to their own game's plan.
	plans := planGames([]string{"pkg_d1", "pkg_q3"}, lib, func(string) []string { return nil }, shown, "")
	want := []gamePlan{{"doom", []string{"pkg_d1"}}, {"quake", []string{"pkg_q3"}}}
	if !reflect.DeepEqual(plans, want) {
		t.Fatalf("plans = %+v", plans)
	}
	plans = planGames([]string{"other"}, lib, func(string) []string { return nil }, shown, "")
	if !reflect.DeepEqual(plans, []gamePlan{{"quake", []string{"other"}}}) {
		t.Fatalf("other plans = %+v", plans)
	}
}

func selectedIDs(m map[string]bool) []string {
	var out []string
	for id, on := range m {
		if on {
			out = append(out, id)
		}
	}
	return out
}
