package minutes

import (
	"database/sql"
	"net/http"
	"strings"
	"unicode/utf8"
)

type summaryTemplate struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Prompt string `json:"prompt"`
	Preset bool   `json:"preset,omitempty"`
}

var templatePresets = []summaryTemplate{
	{"general", "通用会议", "给出概要、决策、行动项及已明确的负责人和截止日期。", true},
	{"weekly", "项目周会", "按项目整理本周进展、阻塞项与下周计划。用表格列出任务、负责人、完成时间和依赖。", true},
	{"review", "需求评审", "记录场景、用户诉求、已确定的范围、验收条件、争议与待确认项。最后列出后续行动。", true},
	{"technical", "技术评审", "归纳技术目标、备选方案和取舍。标明已定决策、风险、验证步骤及责任人。", true},
	{"customer", "客户沟通", "区分客户原话、需求和我方承诺，列出客户顾虑、未决问题、跟进动作和下次沟通时间。", true},
}

// templatePrompt resolves a template once at enqueue time so later edits cannot change existing jobs.
func (a *App) templatePrompt(id string) (string, error) {
	for _, t := range templatePresets {
		if t.ID == id {
			return t.Prompt, nil
		}
	}
	var prompt string
	err := a.db.QueryRow("SELECT prompt FROM summary_templates WHERE id=?", id).Scan(&prompt)
	return prompt, err
}

// listTemplates exposes editable instructions alongside read-only presets.
func (a *App) listTemplates(w http.ResponseWriter, _ *http.Request) {
	list := append([]summaryTemplate(nil), templatePresets...)
	rows, err := a.db.Query("SELECT id,name,prompt FROM summary_templates ORDER BY rowid")
	if err != nil {
		serverFailure(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var t summaryTemplate
		if err := rows.Scan(&t.ID, &t.Name, &t.Prompt); err != nil {
			serverFailure(w, err)
			return
		}
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		serverFailure(w, err)
		return
	}
	respond(w, 200, list)
}

// saveTemplate accepts bounded instructions without allowing edits to shared built-ins.
func (a *App) saveTemplate(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name   string `json:"name"`
		Prompt string `json:"prompt"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	t := summaryTemplate{ID: r.PathValue("id"), Name: strings.TrimSpace(input.Name), Prompt: strings.TrimSpace(input.Prompt)}
	if t.Name == "" || utf8.RuneCountInString(t.Name) > 30 || strings.ContainsAny(t.Name, "\r\n\x00") || t.Prompt == "" || utf8.RuneCountInString(t.Prompt) > 3000 {
		fail(w, 400, "请输入 1–30 字的模板名称和 1–3000 字的纪要要求")
		return
	}
	for _, preset := range templatePresets {
		if t.Name == preset.Name {
			fail(w, 409, "此名称已用于内置模板")
			return
		}
	}
	var res sql.Result
	var err error
	if r.Method == http.MethodPost {
		t.ID = newID()
		res, err = a.db.Exec("INSERT OR IGNORE INTO summary_templates(id,name,prompt) VALUES(?,?,?)", t.ID, t.Name, t.Prompt)
	} else {
		res, err = a.db.Exec("UPDATE OR IGNORE summary_templates SET name=?,prompt=? WHERE id=?", t.Name, t.Prompt, t.ID)
	}
	if err != nil {
		serverFailure(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 409, "模板名称重复或模板不可编辑")
		return
	}
	respond(w, 200, t)
}

// removeTemplate deletes only custom templates and leaves completed summaries unchanged.
func (a *App) removeTemplate(w http.ResponseWriter, r *http.Request) {
	res, err := a.db.Exec("DELETE FROM summary_templates WHERE id=?", r.PathValue("id"))
	if err != nil {
		serverFailure(w, err)
		return
	}
	if n, _ := res.RowsAffected(); n != 1 {
		fail(w, 404, "模板不存在或为内置模板")
		return
	}
	w.WriteHeader(204)
}
