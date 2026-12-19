package syncer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"fps-bridge/internal/bmm"
)

// A choice mixes whole collections, single packages and "other" (the packages in no collection).
func TestSelectedPackagesSinglePackagesAndOther(t *testing.T) {
	rel := "r"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/collections":
			json.NewEncoder(w).Encode(map[string]any{"items": []any{
				map[string]any{"collectionId": "col_a", "name": "Jams", "packageIds": []string{"pkg_1", "pkg_2"}},
				map[string]any{"collectionId": "col_b", "name": "Classics", "packageIds": []string{"pkg_3", "pkg_2"}},
			}, "nextCursor": nil})
		case "/api/v1/packages":
			json.NewEncoder(w).Encode(map[string]any{"items": []any{
				map[string]any{"packageId": "pkg_1", "family": "quake", "title": "One", "latestReleaseId": &rel},
				map[string]any{"packageId": "pkg_9", "family": "quake", "title": "zeta", "latestReleaseId": &rel},
				map[string]any{"packageId": "pkg_8", "family": "quake", "title": "Alpha", "latestReleaseId": &rel},
				map[string]any{"packageId": "pkg_7", "family": "doom", "title": "Doom one", "latestReleaseId": &rel},
				map[string]any{"packageId": "pkg_6", "family": "quake", "title": "Draft", "latestReleaseId": nil},
			}, "nextCursor": nil})
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	d := Deps{Client: bmm.New(srv.URL, "tok")}
	warn := func(f string, a ...any) { t.Errorf("warning: "+f, a...) }

	// A package chosen on its own shows under the first collection holding it on the server,
	// one in no collection under Other.
	ids, groups, err := selectedPackages(context.Background(), d, "quake", []string{"pkg_2", "pkg_9"}, warn)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []string{"pkg_2", "pkg_9"}) || groups["pkg_2"] != "Jams" || groups["pkg_9"] != OtherGroup {
		t.Fatalf("ids %v groups %v", ids, groups)
	}
	// A whole collection keeps its group for packages also chosen singly; Other lists the game's
	// released packages in no collection, by title.
	ids, groups, err = selectedPackages(context.Background(), d, "quake", []string{"pkg_2", "col_b", OtherCollection}, warn)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []string{"pkg_3", "pkg_2", "pkg_8", "pkg_9"}) || groups["pkg_2"] != "Classics" || groups["pkg_8"] != OtherGroup {
		t.Fatalf("ids %v groups %v", ids, groups)
	}
}
