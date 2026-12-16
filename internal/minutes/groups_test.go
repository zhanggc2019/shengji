package minutes

import (
	"encoding/json"
	"testing"
)

// TestMeetingGroups verifies filtering, persistence and both directions of membership cleanup.
func TestMeetingGroups(t *testing.T) {
	root := t.TempDir()
	a, err := Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h := a.Handler(nil, false)
	m, err := a.createMeeting(newID(), "产品评审", "", modeMeeting, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.createMeeting(newID(), "另一场", "", modeMeeting, 0); err != nil {
		t.Fatal(err)
	}
	const groups = "/api/groups"
	path := "/api/meetings/" + m.ID
	var g meetingGroup
	if err = json.Unmarshal(call(t, h, "POST", groups, map[string]string{"name": "  项目  "}, 201), &g); err != nil || g.Name != "项目" || !validID(g.ID) {
		t.Fatalf("create group: %+v %v", g, err)
	}
	call(t, h, "POST", groups, map[string]string{"name": "项目"}, 409)
	call(t, h, "POST", groups, map[string]string{"name": "未分组"}, 400)
	call(t, h, "PATCH", groups+"/"+g.ID, map[string]string{"name": "项目会议"}, 200)
	call(t, h, "PUT", path+"/group", map[string]string{"group_id": g.ID}, 204)
	call(t, h, "PUT", path+"/group", map[string]string{"group_id": newID()}, 404)
	call(t, h, "PUT", path+"/group", map[string]string{}, 400)
	a.Close()
	a, err = Open(root, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	h = a.Handler(nil, false)
	if got := getMeeting(t, h, path); got.GroupID != g.ID {
		t.Fatal("membership lost after restart")
	}
	var view struct {
		Total  int
		Groups []meetingGroup
	}
	if err = json.Unmarshal(call(t, h, "GET", groups, nil, 200), &view); err != nil || view.Total != 2 || len(view.Groups) != 1 || view.Groups[0].Name != "项目会议" || view.Groups[0].Count != 1 {
		t.Fatalf("group counts: %+v %v", view, err)
	}
	for query, count := range map[string]int{"group=" + g.ID: 1, "group=ungrouped": 1, "group=" + g.ID + "&q=另一场": 0, "q=评审": 1, "": 2} {
		var list []Meeting
		if err = json.Unmarshal(call(t, h, "GET", "/api/meetings?"+query, nil, 200), &list); err != nil || len(list) != count {
			t.Fatalf("%s: %+v %v", query, list, err)
		}
	}
	call(t, h, "DELETE", groups+"/"+g.ID, nil, 204)
	if got := getMeeting(t, h, path); got.GroupID != "" || got.Title != m.Title {
		t.Fatalf("group deletion changed record: %+v", got)
	}
	if err = json.Unmarshal(call(t, h, "POST", groups, map[string]string{"name": "项目"}, 201), &g); err != nil {
		t.Fatal(err)
	}
	call(t, h, "PUT", path+"/group", map[string]string{"group_id": g.ID}, 204)
	call(t, h, "PUT", path+"/group", map[string]string{"group_id": ""}, 204)
	if getMeeting(t, h, path).GroupID != "" {
		t.Fatal("failed to ungroup")
	}
	call(t, h, "PUT", path+"/group", map[string]string{"group_id": g.ID}, 204)
	call(t, h, "DELETE", path, nil, 204)
	if err = json.Unmarshal(call(t, h, "GET", groups, nil, 200), &view); err != nil || view.Groups[0].Count != 0 {
		t.Fatal("dangling membership")
	}
}
