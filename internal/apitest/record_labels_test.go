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

func TestAdminRenamesARecordLabel(t *testing.T) {
	a, admin, ids := startLabelled(t)
	path := "/v1/admin/record-labels/" + ids["Creation"]
	equal(t, "renamed", a.Expect(200, "PATCH", path, admin, object{"name": " Creation Records "}).Text("record_label.name"), "Creation Records")
	equal(t, "on its release", texts(items(a.Expect(200, "GET", "/v1/releases/"+a.Release("loveless"), "", nil), "release.record_labels"), "name"), []string{"Creation Records", "Sire"})
	equal(t, "nothing to change", a.Expect(200, "PATCH", path, admin, object{}).Text("record_label.name"), "Creation Records")
	equal(t, "taken name", a.Expect(409, "PATCH", path, admin, object{"name": "SIRE"}).Status, 409)
	for _, bad := range []string{" ", strings.Repeat("a", 501)} {
		a.ExpectError(invalidArgument, "name", "PATCH", path, admin, object{"name": bad})
	}
	a.Expect(404, "PATCH", "/v1/admin/record-labels/"+absentID, admin, object{"name": ""})
}

func TestAdminMergesRecordLabels(t *testing.T) {
	a, admin, ids := startLabelled(t)
	merge := func(from, into string) Response {
		return a.Expect(200, "POST", "/v1/admin/record-labels/"+ids[from]+"/merge", admin, object{"into_record_label_id": ids[into]})
	}
	labels := func(release string) []string {
		return texts(items(a.Expect(200, "GET", "/v1/releases/"+a.Release(release), "", nil), "release.record_labels"), "name")
	}
	merged := merge("Creation", "Sire")
	equal(t, "kept label", merged.Text("record_label.name"), "Sire")
	equal(t, "a release with both counts once", merged.Get("record_label.release_count"), 1.0)
	equal(t, "shown once", labels("loveless"), []string{"Sire"})
	merge("Sire", "Édition One")
	equal(t, "moved", labels("loveless"), []string{"Édition One"})
	equal(t, "listed", texts(a.Items("/v1/record-labels", "record_labels", ""), "name"), []string{"Édition One", "Parlophone"})
	for _, old := range []string{"Creation", "Sire"} {
		path := "/v1/record-labels/" + ids[old]
		equal(t, "an old address leads to the kept label", a.Expect(200, "GET", path, "", nil).Text("record_label.id"), ids["Édition One"])
		equal(t, "and its releases", len(a.Items(path+"/releases", "releases", "")), 3)
	}
	by := a.Expect(200, "PATCH", "/v1/admin/releases/"+a.Release("ok-computer"), admin, labelValues(object{"name": "creation"}, object{"id": ids["Sire"]}))
	equal(t, "an old name or ID means the kept label", texts(items(by, "release.record_labels"), "name"), []string{"Édition One"})
	a.ExpectError(invalidArgument, "into_record_label_id", "POST", "/v1/admin/record-labels/"+ids["Parlophone"]+"/merge", admin, object{"into_record_label_id": ids["Parlophone"]})
	for _, gone := range []string{ids["Sire"], absentID} {
		a.Expect(404, "POST", "/v1/admin/record-labels/"+ids["Parlophone"]+"/merge", admin, object{"into_record_label_id": gone})
		a.Expect(404, "POST", "/v1/admin/record-labels/"+gone+"/merge", admin, object{"into_record_label_id": ids["Parlophone"]})
	}
	a.Expect(404, "PATCH", "/v1/admin/record-labels/"+ids["Sire"], admin, object{"name": "Back"})
}
