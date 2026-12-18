"use strict";

let summaryTemplates = [];

// refreshTemplates updates both selectors without changing the current choice on a background refresh.
async function refreshTemplates(preferred) {
  const list = await api("/api/summary/templates");
  const select = $("summary-template");
  const target = preferred || select.value;
  summaryTemplates = list;
  for (const input of [select, $("template-list")]) {
    input.replaceChildren(...list.map(template => new Option(template.name, template.id)));
    if (list.some(template => template.id === target)) input.value = target;
  }
  $("template-list").append(new Option("＋ 新建模板", "new"));
  select.dataset.selected = select.value;
  select.title = select.selectedOptions[0].text;
  select.append(new Option("管理模板…", ""));
}

// fillTemplate treats built-ins as starting points for personal templates.
function fillTemplate() {
  const current = summaryTemplates.find(template => template.id === $("template-list").value);
  $("template-name").value = current?.preset ? current.name + "（自定义）" : current?.name || "";
  $("template-prompt").value = current?.prompt || "";
  $("remove-template").hidden = !current || current.preset;
  $("save-template").textContent = current?.preset ? "另存为新模板" : "保存并选用";
}

// wireTemplates persists template edits separately from model settings and job history.
function wireTemplates() {
  void refreshTemplates().catch(error => notify(error.message));
  $("summary-template").onchange = event => {
    const select = event.target;
    if (select.value) {
      select.dataset.selected = select.value;
      select.title = select.selectedOptions[0].text;
      return;
    }
    select.value = select.dataset.selected;
    run(async () => {
      await refreshTemplates();
      fillTemplate();
      $("template-dialog").showModal();
    });
  };
  $("template-list").onchange = fillTemplate;
  onSubmit("template-form", async () => {
    const selected = summaryTemplates.find(t => t.id === $("template-list").value);
    const update = selected && !selected.preset;
    const saved = await api("/api/summary/templates" + (update ? "/" + selected.id : ""), update ? "PUT" : "POST",
      {name:$("template-name").value, prompt:$("template-prompt").value});
    await refreshTemplates(saved.id);
    $("template-dialog").close();
    notify("已选用「" + saved.name + "」", "success");
  });
  $("remove-template").onclick = () => {
    const id = $("template-list").value;
    confirmRemoval("删除纪要模板", "已有纪要和正在生成的任务会保留。", async () => {
      await api("/api/summary/templates/" + id, "DELETE");
      await refreshTemplates();
      fillTemplate();
    });
  };
}
