// TidySafe: progressive enhancement only (SPEC-webui.md §18.1). Every action works without it.
"use strict";

// Review queue: "select all" for bulk approve.
const all = document.querySelector("[data-select-all]");
if (all) {
  const boxes = [...document.querySelectorAll('input[name="ids[]"]:enabled')];
  all.hidden = boxes.length === 0;
  all.addEventListener("change", () => boxes.forEach((b) => { b.checked = all.checked; }));
  boxes.forEach((b) => b.addEventListener("change", () => { all.checked = boxes.every((x) => x.checked); }));
}

// "/" goes to the filter of the page (History).
const shortcut = document.querySelector('[data-shortcut="/"]');
if (shortcut) {
  document.addEventListener("keydown", (e) => {
    if (e.key !== "/" || e.ctrlKey || e.altKey || e.metaKey || e.target.closest("input, select, textarea")) return;
    e.preventDefault();
    shortcut.focus();
  });
}

// Review item: folder and file name while typing, with a marker for what is still open. The
// server computes the real ones (§11, §18.5).
const form = document.querySelector("form[data-ext]");
if (form) {
  const field = (name) => form.elements.namedItem(name);
  const sanitize = (s) => {
    s = s.normalize("NFC").replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "");
    return [...s].slice(0, 40).join("").replace(/-$/, "");
  };
  const usual = new Map([...document.querySelectorAll("data.usual")].map((d) => [d.textContent.toLowerCase(), d.value]));
  const update = (e) => {
    const c = field("category").selectedOptions[0];
    const issuer = sanitize(field("issuer").value);
    const date = field("date").value;
    const paid = !!c && "paid" in c.dataset;
    if (paid && e && e.target === field("issuer") && field("payment") && !field("payment").value) {
      field("payment").value = usual.get(field("issuer").value.trim().toLowerCase()) ?? ""; // as the latest three
    }
    const payment = field("payment") ? field("payment").value : "";
    document.querySelectorAll("[data-paid-only]").forEach((e) => { e.hidden = !paid; });
    document.getElementById("date-label").textContent = paid ? "Paid on" : "Date";
    const open = new Set();
    const mark = (what) => { open.add(what); return `‹${what}›`; };
    const day = paid ? "paid on" : "date";
    const values = { "{payment}": [payment, "paid with"], "{sender}": [field("issuer").value.trim(), "sender"], "{issuer}": [issuer, "sender"],
      "{date}": [date, day], "{year}": [date.slice(0, 4), day], "{month}": [date.slice(5, 7), day] };
    const fill = (t) => t.replace(/\{[a-z]+\}/g, (p) => (p in values ? values[p][0] || (p === "{year}" || p === "{month}" ? `‹${p.slice(1, -1)}›` : mark(values[p][1])) : p));
    let dir = field("dir").value.trim(), name = field("name").value.trim();
    if (!c || !c.value) {
      dir ||= mark("category");
      name ||= mark("category");
      open.add("category");
    } else {
      const computedDir = c.dataset.dir ? fill(c.dataset.dir) : "";
      const computedName = fill(c.dataset.name);
      field("dir").placeholder = computedDir;
      field("name").placeholder = computedName;
      dir ||= computedDir || mark(`folder of this ${c.dataset.by || "document"}`);
      name ||= computedName;
      if (!date) open.add(day);
      if (!issuer) open.add("sender");
      if (paid && !payment) open.add("paid with");
    }
    const note = field("suffix").value.replace(/^[_ ]+|[_ ]+$/g, "");
    if (note) name += `_${note}`;
    document.getElementById("result-dir").textContent = dir;
    document.getElementById("result-file").textContent = `${name}.${form.dataset.ext}`;
    const path = document.getElementById("result-path");
    path.textContent = [path.dataset.root, ...dir.split("/"), `${name}.${form.dataset.ext}`].join(path.dataset.sep);
    document.getElementById("result-open").textContent = [...open].join(", ") || "Nothing, this is complete.";
  };
  form.addEventListener("input", update);
  update(); // the browser may have restored earlier input
}
