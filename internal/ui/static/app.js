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

// Review item: the target while typing. The server computes the real one (§11).
const form = document.querySelector("form[data-ext]");
if (form) {
  const field = (name) => form.elements.namedItem(name);
  const sanitize = (s) => {
    s = s.normalize("NFC").replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "");
    return [...s].slice(0, 40).join("").replace(/-$/, "");
  };
  const update = () => {
    const c = field("category").selectedOptions[0];
    const issuer = sanitize(field("issuer").value);
    const date = field("date").value;
    const paid = !!c && "paid" in c.dataset;
    const payment = field("payment") ? field("payment").value : "";
    document.querySelectorAll("[data-paid-only]").forEach((e) => { e.hidden = !paid; });
    document.getElementById("date-label").textContent = paid ? "Paid on" : "Date";
    let dir = "", name = "";
    if (c && c.value && issuer && date && (payment || !paid)) {
      const values = { "{payment}": payment, "{sender}": field("issuer").value.trim(), "{date}": date, "{year}": date.slice(0, 4), "{month}": date.slice(5, 7), "{issuer}": issuer };
      const fill = (t) => t.replace(/\{[a-z]+\}/g, (p) => values[p] ?? p);
      dir = fill(c.dataset.dir);
      name = fill(c.dataset.name);
    }
    field("dir").placeholder = dir;
    field("name").placeholder = name;
    dir = field("dir").value.trim() || dir;
    name = field("name").value.trim() || name;
    document.getElementById("target").textContent = dir && name ? `${dir}/${name}.${form.dataset.ext}` : "incomplete";
  };
  form.addEventListener("input", update);
  update(); // the browser may have restored earlier input
}
