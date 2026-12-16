package minutes

import (
	"database/sql"
	"errors"
	"net/http"
	"unicode/utf8"
)

type meetingGroup struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// listGroups counts the full library independently of the current search and page.
func (a *App) listGroups(w http.ResponseWriter, _ *http.Request) {
	rows, err := a.db.Query(`SELECT '', '', COUNT(*) FROM meetings
		UNION ALL SELECT g.id, g.name, COUNT(m.meeting_id) FROM meeting_groups g
		LEFT JOIN meeting_memberships m ON m.group_id=g.id GROUP BY g.id ORDER BY 2 COLLATE NOCASE`)
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer rows.Close()
	view := struct {
		Total  int            `json:"total"`
		Groups []meetingGroup `json:"groups"`
	}{Groups: []meetingGroup{}}
	for rows.Next() {
		var group meetingGroup
		if err := rows.Scan(&group.ID, &group.Name, &group.Count); err != nil {
			serverFailure(w, err)
			return
		}
		if group.ID == "" {
			view.Total = group.Count
		} else {
			view.Groups = append(view.Groups, group)
		}
	}
	if err := rows.Err(); err != nil {
		serverFailure(w, err)
		return
	}
	respond(w, http.StatusOK, view)
}

// saveGroup creates or renames a folder without changing any recording paths.
func (a *App) saveGroup(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	name, ok := titleOf(input.Name)
	if !ok || utf8.RuneCountInString(name) > 40 || name == "全部记录" || name == "未分组" {
		fail(w, 400, "分组名称须为 1–40 个字符，不能使用「全部记录」或「未分组」")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	id := r.PathValue("id")
	var duplicate bool
	if err := a.db.QueryRow("SELECT EXISTS(SELECT 1 FROM meeting_groups WHERE name=? AND id<>?)", name, id).Scan(&duplicate); err != nil {
		serverFailure(w, err)
		return
	}
	if duplicate {
		fail(w, 409, "已有同名分组")
		return
	}
	status := http.StatusOK
	var err error
	if r.Method == http.MethodPost {
		status, id = http.StatusCreated, newID()
		_, err = a.db.Exec("INSERT INTO meeting_groups(id,name) VALUES(?,?)", id, name)
	} else {
		err = a.db.QueryRow("UPDATE meeting_groups SET name=? WHERE id=? RETURNING id", name, id).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "分组不存在")
		return
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.notify()
	respond(w, status, map[string]string{"id": id, "name": name})
}

// deleteGroup cascades to memberships only, so every recording returns to the ungrouped list.
func (a *App) deleteGroup(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	var id string
	err := a.db.QueryRow("DELETE FROM meeting_groups WHERE id=? RETURNING id", r.PathValue("id")).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 404, "分组不存在")
		return
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.notify()
	w.WriteHeader(http.StatusNoContent)
}

// moveMeeting replaces a single membership. An explicit empty ID means ungrouped.
func (a *App) moveMeeting(w http.ResponseWriter, r *http.Request) {
	var input struct {
		GroupID *string `json:"group_id"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.GroupID == nil {
		fail(w, 400, "请选择目标分组")
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	id, group := r.PathValue("id"), *input.GroupID
	var exists, target bool
	err := a.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM meetings WHERE id=?),
		EXISTS(SELECT 1 FROM meeting_groups WHERE id=?)`, id, group).Scan(&exists, &target)
	if err != nil {
		serverFailure(w, err)
		return
	}
	if !exists {
		fail(w, 404, "会议不存在")
		return
	}
	if group != "" && !target {
		fail(w, 404, "分组不存在")
		return
	}
	if group == "" {
		_, err = a.db.Exec("DELETE FROM meeting_memberships WHERE meeting_id=?", id)
	} else {
		_, err = a.db.Exec(`INSERT INTO meeting_memberships(meeting_id,group_id) VALUES(?,?)
			ON CONFLICT(meeting_id) DO UPDATE SET group_id=excluded.group_id`, id, group)
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	a.notify()
	w.WriteHeader(http.StatusNoContent)
}
