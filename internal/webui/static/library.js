"use strict";

let draggedMeeting = null;
let groupEditor = null;
const libraryViews = new WeakMap();

// skipLibraryRender keeps pointer targets and keyboard focus stable during background refreshes.
function skipLibraryRender(node, data) {
  if (draggedMeeting) return true;
  const key = JSON.stringify(data);
  if (libraryViews.get(node) === key) return true;
  libraryViews.set(node, key);
  return false;
}

// replaceLibraryRows restores the same record or folder control only when this list held focus.
function replaceLibraryRows(list, rows) {
  const focused = document.activeElement;
  const row = list.contains(focused) ? focused.closest(".library-row") : null;
  const key = row?.firstElementChild;
  list.replaceChildren(rows);
  if (!key) return;
  const field = key.hasAttribute("data-group") ? "group" : "meeting";
  const match = Array.from(list.querySelectorAll("[data-" + field + "]"))
    .find(button => button.dataset[field] === key.dataset[field]);
  if (!match) return;
  const target = focused === key ? match : match.nextElementSibling;
  target?.focus();
}

// libraryIcon reuses the workspace's scalable line icons.
function libraryIcon(name) {
  const ns = "http://www.w3.org/2000/svg";
  const icon = document.createElementNS(ns, "svg");
  icon.setAttribute("class", "icon");
  icon.setAttribute("aria-hidden", "true");
  const use = document.createElementNS(ns, "use");
  use.setAttribute("href", "#icon-" + name);
  icon.append(use);
  return icon;
}

// libraryRow keeps the more button separate from the record or folder selection.
function libraryRow(button, item, group) {
  const row = elem("div", undefined, "library-row");
  row.append(button);
  if (!group) {
    button.draggable = true;
    button.addEventListener("dragstart", event => {
      draggedMeeting = item;
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("application/x-shengji-record", item.id);
    });
    button.addEventListener("dragend", clearDrag);
    const folder = state.groups.find(entry => entry.id === item.group_id);
    if (folder && !state.group) button.append(elem("small", folder.name, "record-group"));
    button.title = item.title + (folder ? " · " + folder.name : "");
  }
  if (group && (!item.id || item.id === "ungrouped")) return row;
  const more = elem("button", undefined, "quiet library-more");
  more.type = "button";
  more.title = group ? "分组操作" : "记录操作";
  more.setAttribute("aria-label", more.title);
  more.setAttribute("aria-description", group ? item.name : item.title);
  more.setAttribute("aria-haspopup", "dialog");
  more.append(libraryIcon("more"));
  more.onclick = () => openLibraryMenu(more, item, group);
  row.oncontextmenu = event => {
    event.preventDefault();
    openLibraryMenu(more, item, group);
  };
  row.append(more);
  return row;
}

// openLibraryMenu anchors a shared top-layer popover outside the scrolling sidebar.
function openLibraryMenu(anchor, item, group) {
  const menu = $("library-menu");
  $("library-menu-name").textContent = group ? item.name : "";
  $("library-menu-name").hidden = !group;
  $("move-record").hidden = group;
  $("rename-group").hidden = !group;
  $("library-delete").textContent = group ? "删除分组" : "删除记录";
  $("move-record").onclick = () => openGroupEditor(null, item);
  $("rename-group").onclick = () => openGroupEditor(item);
  $("library-delete").onclick = () => {
    menu.hidePopover();
    if (group) {
      confirmRemoval("删除分组", "删除「" + item.name + "」后，组内记录会回到「未分组」，录音和文字都会保留。", async () => {
        await api("/api/groups/" + item.id, "DELETE");
        await refreshList();
      });
    } else {
      confirmMeetingRemoval(item);
    }
  };
  const bounds = anchor.getBoundingClientRect();
  menu.showPopover();
  const top = bounds.bottom + 4 + menu.offsetHeight < innerHeight - 8 ? bounds.bottom + 4 : bounds.top - menu.offsetHeight - 4;
  menu.style.top = Math.max(8, Math.min(top, innerHeight - menu.offsetHeight - 8)) + "px";
  menu.style.left = Math.max(8, Math.min(innerWidth - menu.offsetWidth - 8, bounds.right - menu.offsetWidth)) + "px";
  menu.querySelector("button:not([hidden])").focus({preventScroll: true});
}

// confirmRemoval binds the destructive action to a separate, cancel-first dialog.
function confirmRemoval(title, detail, action) {
  const dialog = $("confirm-dialog");
  const submit = $("confirm-action");
  const cancel = dialog.querySelector("[data-close]");
  // Check that the same confirmation is still open after waiting for a library refresh.
  const submitRemoval = event => {
    event.preventDefault();
    run(async () => {
      if (!dialog.open || $("confirm-form").onsubmit !== submitRemoval) return;
      cancel.disabled = true;
      submit.setAttribute("aria-busy", "true");
      try {
        await action();
        dialog.close();
      } finally {
        submit.removeAttribute("aria-busy");
        cancel.disabled = false;
      }
    });
  };
  $("confirm-form").onsubmit = submitRemoval;
  $("confirm-heading").textContent = title;
  $("confirm-detail").textContent = detail;
  $("confirm-action").textContent = title === "卸载模型" ? "确认卸载" : "确认删除";
  dialog.showModal();
  cancel.focus();
  notify("");
}

// confirmMeetingRemoval targets the chosen row even when another recording is playing.
function confirmMeetingRemoval(meeting) {
  const id = meeting.id;
  confirmRemoval("删除记录", "将永久删除「" + meeting.title + "」及其音频、转录、纪要和笔记。此操作无法撤销。", async () => {
    await api(pathFor(id), "DELETE");
    state.noteDrafts.delete(id);
    const current = state.id === id;
    await refreshList();
    if (current) await selectMeeting(state.list[0]?.id || "");
  });
}

// moveRecord commits folder changes before updating the selected record and visible page.
async function moveRecord(meeting, target) {
  if ((meeting.group_id || "") === target) return;
  await api(pathFor(meeting.id) + "/group", "PUT", {group_id: target});
  if (meeting.id === state.id && state.meeting) state.meeting.group_id = target;
  await refreshList();
}

// clearDrag removes the drop highlight after a successful move, escape or cancelled drag.
function clearDrag() {
  if (!draggedMeeting) return;
  draggedMeeting = null;
  document.querySelectorAll(".drop-target").forEach(node => node.classList.remove("drop-target"));
  renderGroups();
  renderList();
}

// enableGroupDrop accepts only the record dragged from this library, never external drop data.
function enableGroupDrop(row, group) {
  const target = group === "ungrouped" ? "" : group;
  row.addEventListener("dragover", event => {
    if (!draggedMeeting || (draggedMeeting.group_id || "") === target) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = "move";
    row.classList.add("drop-target");
  });
  row.addEventListener("dragleave", event => {
    if (!row.contains(event.relatedTarget)) row.classList.remove("drop-target");
  });
  row.addEventListener("drop", event => {
    event.preventDefault();
    const meeting = draggedMeeting;
    clearDrag();
    if (!meeting || event.dataTransfer.getData("application/x-shengji-record") !== meeting.id) return;
    run(() => moveRecord(meeting, target));
  });
}

// setGroupsExpanded preserves the preferred list density across launches.
function setGroupsExpanded(expanded, remember = false) {
  $("group-toggle").setAttribute("aria-expanded", String(expanded));
  $("group-list").hidden = !state.groups.length || !expanded;
  if (remember) {
    try { localStorage.setItem("shengji.groupsExpanded", expanded ? "1" : "0"); } catch {}
  }
}

// renderGroups keeps drop destinations available even for empty or filtered folders.
function renderGroups() {
  const list = $("group-list");
  if (skipLibraryRender(list, [state.group, state.groups, state.total])) return;
  const rows = document.createDocumentFragment();
  const toggle = $("group-toggle");
  toggle.hidden = !state.groups.length;
  setGroupsExpanded(toggle.getAttribute("aria-expanded") === "true");
  if (!state.groups.length) return list.replaceChildren();
  const ungrouped = state.total - state.groups.reduce((sum, group) => sum + group.count, 0);
  const groups = [{id: "", name: "全部记录", count: state.total}, {id: "ungrouped", name: "未分组", count: ungrouped}, ...state.groups];
  const current = groups.find(group => group.id === state.group) || groups[0];
  $("group-name-current").textContent = current.name;
  $("group-count").textContent = current.count;
  for (const group of groups) {
    const button = elem("button", undefined, "group-item");
    button.type = "button";
    button.dataset.group = group.id;
    button.title = group.name;
    if (state.group === group.id) button.setAttribute("aria-current", "true");
    button.append(libraryIcon(group.id ? "folder" : "library"), elem("span", group.name), elem("small", String(group.count)));
    button.onclick = () => run(async () => {
      state.group = group.id;
      await refreshList();
      $("meeting-list").scrollTop = 0;
    });
    const row = libraryRow(button, group, true);
    if (group.id) enableGroupDrop(row, group.id);
    rows.append(row);
  }
  replaceLibraryRows(list, rows);
}

// updateGroupNameField shows the name input only for creation and rename.
function updateGroupNameField() {
  const hide = groupEditor.meeting && $("group-target").value !== "new";
  $("group-name-label").hidden = $("group-name").hidden = $("group-name").disabled = Boolean(hide);
}

// openGroupEditor supports creating a destination on the fly as well as direct moves.
function openGroupEditor(group = null, meeting = null) {
  $("library-menu").hidePopover();
  groupEditor = {group, meeting};
  $("group-heading").textContent = meeting ? "移动到分组" : group ? "重命名分组" : "新建分组";
  $("save-group").textContent = meeting ? "移动" : group ? "保存" : "创建";
  $("move-title").hidden = $("group-target-label").hidden = $("group-target").hidden = !meeting;
  $("group-name").value = group?.name || "";
  if (meeting) {
    $("move-title").textContent = meeting.title;
    const choices = [{id: "", name: "未分组"}, ...state.groups].filter(item => item.id !== (meeting.group_id || ""));
    choices.push({id: "new", name: "＋ 新建分组"});
    $("group-target").replaceChildren(...choices.map(item => new Option(item.name, item.id)));
  }
  updateGroupNameField();
  $("group-dialog").showModal();
  notify("");
  if (!$("group-name").hidden) $("group-name").select();
}

// saveGroupEditor persists changes, retaining the new target if a subsequent move needs a retry.
async function saveGroupEditor() {
  const {group, meeting} = groupEditor;
  let target = $("group-target").value;
  if (!meeting || target === "new") {
    const name = $("group-name").value.trim();
    const saved = await api(group ? "/api/groups/" + group.id : "/api/groups", group ? "PATCH" : "POST", {name});
    target = saved.id;
    if (meeting) {
      $("group-target").add(new Option(saved.name, saved.id, true, true));
      updateGroupNameField();
    }
  }
  if (meeting) await moveRecord(meeting, target);
  else {
    setGroupsExpanded(true);
    await refreshList();
  }
  $("group-dialog").close();
}

// wireLibrary registers shared folder and confirmation actions once on startup.
function wireLibrary() {
  try { setGroupsExpanded(localStorage.getItem("shengji.groupsExpanded") === "1"); } catch {}
  $("group-toggle").onclick = () => setGroupsExpanded($("group-list").hidden, true);
  $("group-toggle").ondragenter = () => {
    if (draggedMeeting) setGroupsExpanded(true);
  };
  $("create-group").onclick = () => openGroupEditor();
  $("group-target").onchange = updateGroupNameField;
  onSubmit("group-form", saveGroupEditor);
  $("confirm-dialog").addEventListener("cancel", event => {
    if ($("confirm-action").hasAttribute("aria-busy")) event.preventDefault();
  });
  for (const id of ["meeting-list", "group-list"]) {
    $(id).addEventListener("scroll", () => $("library-menu").hidePopover());
  }
  window.addEventListener("resize", () => $("library-menu").hidePopover());
}
