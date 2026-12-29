package apitest

import (
	"strings"
	"testing"
)

func labelValues(labels ...object) object { return object{"record_labels": object{"values": labels}} }

func startLabelled(t *testing.T) (a *API, admin string, ids map[string]string) {
	t.Helper()
	t.Parallel()
	a = Start(t, nil)
	admin = a.Login("admin")
	ids = map[string]string{}
	for release, names := range map[string][]string{"loveless": {"Creation", "Sire"}, "ok-computer": {"Parlophone"}, "homogenic": {"Édition One"}, "vespertine": {"Édition One"}} {
		var labels []object
		for _, name := range names {
			labels = append(labels, object{"name": name})
		}
		got := a.Expect(200, "PATCH", "/v1/admin/releases/"+a.Release(release), admin, labelValues(labels...))
		for _, label := range items(got, "release.record_labels") {
			ids[label.Text("name")] = label.Text("id")
		}
	}
	return a, admin, ids
}

func TestRecordLabelsAreListedWithTheirReleases(t *testing.T) {
	a, _, ids := startLabelled(t)
	equal(t, "by name", texts(a.Items("/v1/record-labels", "record_labels", ""), "name"), []string{"Creation", "Édition One", "Parlophone", "Sire"})
	most := a.Items("/v1/record-labels?sort=RECORD_LABEL_SORT_MOST_RELEASES", "record_labels", "")
	equal(t, "most releases", most[0].Text("name"), "Édition One")
	equal(t, "count", most[0].Get("release_count"), 2.0)
	equal(t, "walked", len(a.Walk("/v1/record-labels", "record_labels", "", 1)), 4)
	path := "/v1/record-labels/" + ids["Édition One"]
	equal(t, "one label", a.Expect(200, "GET", path, "", nil).Text("record_label.name"), "Édition One")
	equal(t, "releases", sorted(a.Keys(texts(a.Items(path+"/releases", "releases", ""), "id"))), []string{"homogenic", "vespertine"})
	equal(t, "no tracks", len(a.Items(path+"/releases?types=RELEASE_TYPE_TRACK", "releases", "")), 0)
	equal(t, "filtered", a.Keys(texts(a.Items("/v1/releases?record_label_id="+ids["Sire"], "releases", ""), "id")), []string{"loveless"})
	equal(t, "found", texts(a.Items("/v1/search?types=SEARCH_TYPE_RECORD_LABEL&q=edition", "record_labels", ""), "name"), []string{"Édition One"})
	equal(t, "total", a.Expect(200, "GET", "/v1/search?q=sire", "", nil).Get("total_record_labels"), 1.0)
	a.Expect(400, "GET", "/v1/record-labels?sort=99", "", nil)
	a.Expect(400, "GET", "/v1/releases?record_label_id=nope", "", nil)
	a.Expect(400, "GET", "/v1/record-labels/nope", "", nil)
	a.Expect(404, "GET", "/v1/record-labels/"+absentID, "", nil)
	a.Expect(404, "GET", "/v1/record-labels/"+absentID+"/releases", "", nil)
}

func TestAdminCorrectsRecordLabels(t *testing.T) {
	a, admin, ids := startLabelled(t)
	path := "/v1/admin/releases/" + a.Release("loveless")
	names := func(resp Response) []string { return texts(items(resp, "release.record_labels"), "name") }
	got := a.Expect(200, "PATCH", path, admin, labelValues(object{"id": ids["Sire"]}, object{"name": " parlophone "}, object{"name": "SIRE"}))
	equal(t, "chosen, found by name and shown once", names(got), []string{"Sire", "Parlophone"})
	equal(t, "an unused label is not listed", texts(a.Items("/v1/record-labels", "record_labels", ""), "name"), []string{"Édition One", "Parlophone", "Sire"})
	equal(t, "other edits keep them", names(a.Expect(200, "PATCH", path, admin, object{"title": "Edited"})), []string{"Sire", "Parlophone"})
	for _, bad := range []object{{"name": " "}, {"id": "nope"}, {"name": strings.Repeat("a", 501)}} {
		a.Expect(400, "PATCH", path, admin, labelValues(bad))
	}
	a.Expect(404, "PATCH", path, admin, labelValues(object{"id": absentID}))
	equal(t, "cleared", names(a.Expect(200, "PATCH", path, admin, object{"record_labels": object{}})), []string{})
}
