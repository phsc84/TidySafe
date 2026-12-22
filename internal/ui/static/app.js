// TidySafe: progressive enhancement only (SPEC-webui.md §18.1). Every action works without it.
"use strict";

// Review queue: "select all" for bulk approve.
const all = document.querySelector("[data-select-all]");
if (all) {
  const boxes = [...document.querySelectorAll('input[name="ids[]"]:enabled')];
  const approve = document.querySelector("[data-approve]:enabled");
  const changed = () => {
    const n = boxes.filter((b) => b.checked).length;
    all.checked = n > 0 && n === boxes.length;
    if (approve) {
      approve.disabled = n === 0;
      approve.textContent = n ? `Approve ${n} selected` : "Approve selected";
    }
  };
  all.hidden = boxes.length === 0;
  all.addEventListener("change", () => { boxes.forEach((b) => { b.checked = all.checked; }); changed(); });
  boxes.forEach((b) => b.addEventListener("change", changed));
  changed();
}

// "Copy" beside a command or a folder (C104, C108); without a clipboard the button stays hidden
// and the text stays selectable.
if (navigator.clipboard) {
  document.querySelectorAll("[data-copy-text]").forEach((b) => {
    b.hidden = false;
    b.addEventListener("click", async () => {
      await navigator.clipboard.writeText(b.dataset.copyText);
      b.textContent = "Copied";
      setTimeout(() => { b.textContent = "Copy"; }, 2000);
    });
  });
}

// "/" goes to the filter of the page (Documents, Log).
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
  const show = (id, text) => document.getElementById(id).replaceChildren(...text.split(/(‹[^‹›]+›)/).map((part, i) => {
    if (i % 2 === 0) return part;
    const m = document.createElement("mark");
    m.textContent = part;
    return m;
  }));
  const sanitize = (s) => {
    s = s.normalize("NFC").replace(/[^\p{L}\p{N}]+/gu, "-").replace(/^-|-$/g, "");
    return [...s].slice(0, 40).join("").replace(/-$/, "");
  };
  const usual = new Map([...document.querySelectorAll("data.usual")].map((d) => [d.textContent.toLowerCase(), d.value]));
  const { root, sep } = document.getElementById("result-path").dataset;
  const shown = (dir) => dir.replaceAll("/", sep); // as the full path (C130)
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
    if (field("payment")) field("payment").required = paid;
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
      field("dir").placeholder = shown(computedDir);
      field("name").placeholder = computedName;
      if (!dir && !computedDir) document.getElementById("more").open = true; // only the user knows the folder
      dir ||= computedDir || mark(`folder of this ${c.dataset.by || "document"}`);
      name ||= computedName;
      if (!date) open.add(day);
      if (!issuer) open.add("sender");
      if (paid && !payment) open.add("paid with");
    }
    const note = field("suffix").value.replace(/^[_ ]+|[_ ]+$/g, "");
    if (note) name += `_${note}`;
    show("result-dir", shown(dir));
    show("result-file", `${name}.${form.dataset.ext}`);
    show("result-path", [root, shown(dir), `${name}.${form.dataset.ext}`].join(sep));
    document.getElementById("result-open").textContent = [...open].join(", ") || "Nothing, this is complete.";
  };
  form.addEventListener("input", update);
  update(); // the browser may have restored earlier input

  // Dry run: what only the server can check (allowed characters, name taken) is checked while
  // typing, as soon as nothing is missing. Without this script there is the button.
  const button = document.querySelector("[data-try]");
  if (button) {
    button.hidden = true;
    let timer, running;
    const parts = (doc) => [...doc.querySelectorAll("#taken, form[data-ext] .field-error")];
    const check = async () => {
      running?.abort();
      running = new AbortController();
      let found = [];
      if (form.checkValidity()) {
        try {
          const r = await fetch(`${form.action}?${new URLSearchParams(new FormData(form))}`, { signal: running.signal });
          if (!r.ok) return;
          found = parts(new DOMParser().parseFromString(await r.text(), "text/html"));
        } catch { return; } // a newer check, or the tunnel is closed
      }
      parts(document).forEach((p, i) => {
        p.textContent = found[i]?.textContent ?? "";
        if (p.textContent && p.closest("#more")) document.getElementById("more").open = true;
      });
      if (found.some((p) => p.className === "field-error" && p.textContent)) {
        document.getElementById("result-open").textContent = "Please correct the marked value.";
      }
      if (document.getElementById("taken").textContent) document.getElementById("more").open = true; // the suffix
    };
    form.addEventListener("input", () => { clearTimeout(timer); timer = setTimeout(check, 400); });
    form.addEventListener("submit", (e) => { e.preventDefault(); check(); });
    check();
  }
}

// Rules editor (C107): Tab indents by two spaces, and leaving with unsaved changes asks first.
const editor = document.querySelector("textarea[data-tab-indent]");
if (editor) {
  editor.addEventListener("keydown", (e) => {
    if (e.key !== "Tab" || e.shiftKey || e.ctrlKey || e.altKey || e.metaKey) return;
    e.preventDefault();
    editor.setRangeText("  ", editor.selectionStart, editor.selectionEnd, "end");
    editor.dispatchEvent(new Event("input"));
  });
  const original = editor.value;
  let submitting = false;
  editor.form.addEventListener("submit", () => { submitting = true; });
  window.addEventListener("beforeunload", (e) => {
    if (!submitting && editor.value !== original) e.preventDefault();
  });
}

// What this browser remembers; without its storage the page works the same, only nothing is kept.
const storage = (area) => ({
  get(key) { try { return JSON.parse(window[area].getItem(key)); } catch { return null; } },
  set(key, value) { try { value === null ? window[area].removeItem(key) : window[area].setItem(key, JSON.stringify(value)); } catch { /* not kept */ } },
});

// Tables: the edge of a column header sets its width (§18.5 Tables, C128): drag it, double-click to
// fit the content, or use the arrow keys and Enter. The widths are kept per table, by column name.
const kept = storage("localStorage");
document.querySelectorAll("table[data-columns]").forEach((table) => {
  const MIN = 40, MAX = 1600;
  const key = `tidysafe.columns.${table.dataset.columns}`;
  const host = table.parentElement;
  const heads = [...table.tHead.rows[0].cells];
  const names = heads.map((h) => h.textContent.replace(/[▲▼]/g, "").trim());
  const limit = (w) => Math.round(Math.min(Math.max(w, MIN), MAX));
  const shown = () => heads.map((h) => Math.round(h.getBoundingClientRect().width));
  const read = () => {
    const saved = kept.get(key);
    if (!saved || !names.some((n) => n && Number.isFinite(saved[n]))) return null;
    const now = shown(); // a column that is new since then keeps its usual width
    return names.map((n, i) => (n && Number.isFinite(saved[n]) ? limit(saved[n]) : now[i]));
  };

  const reset = document.createElement("button");
  reset.type = "button";
  reset.className = "link reset-columns";
  reset.textContent = "Reset column widths";
  host.after(reset);

  let widths = null, last = -1;
  const apply = () => {
    reset.hidden = !widths;
    const room = widths ? Math.max(host.clientWidth - widths.reduce((a, b) => a + b, 0), 0) : 0;
    heads.forEach((h, i) => { h.style.width = widths ? `${widths[i] + (i === heads.length - 1 ? room : 0)}px` : ""; }); // the last column fills the table
    table.style.width = widths ? `${widths.reduce((a, b) => a + b, room)}px` : "";
    table.style.minWidth = widths ? "0" : "";
  };
  const set = (i, w) => { widths ??= shown(); widths[i] = limit(w); apply(); };
  const keep = () => kept.set(key, widths && Object.fromEntries(names.map((n, i) => [n, widths[i]]).filter(([n]) => n)));
  const fit = (i) => {
    widths ??= shown();
    table.classList.add("fit"); // nothing wraps or is cut, so a cell tells how wide its content is
    heads[i].style.width = `${MIN}px`;
    const wide = Math.max(...[...table.rows].map((r) => (r.cells[i] ? r.cells[i].scrollWidth : 0)));
    table.classList.remove("fit");
    set(i, Math.min(wide + 2, 700));
    keep();
  };

  heads.forEach((h, i) => {
    if (!names[i]) return; // the check boxes
    const grip = document.createElement("span");
    grip.className = "grip";
    grip.tabIndex = 0;
    grip.title = "Drag to change the width, double-click to fit the content";
    for (const [k, v] of [["role", "separator"], ["aria-orientation", "vertical"], ["aria-label", `Width of ${names[i]}`]]) grip.setAttribute(k, v);
    let from = null;
    grip.addEventListener("pointerdown", (e) => {
      if (e.button) return;
      from = { x: e.clientX, width: shown()[i], moved: false };
      grip.setPointerCapture(e.pointerId);
      e.preventDefault();
    });
    grip.addEventListener("pointermove", (e) => {
      if (!from || (!from.moved && Math.abs(e.clientX - from.x) < 3)) return;
      from.moved = true;
      document.body.classList.add("resizing");
      set(i, from.width + e.clientX - from.x);
    });
    const end = () => {
      if (from?.moved) keep();
      from = null;
      document.body.classList.remove("resizing");
    };
    grip.addEventListener("pointerup", end);
    grip.addEventListener("pointercancel", end);
    grip.addEventListener("dblclick", () => fit(i));
    grip.addEventListener("keydown", (e) => {
      const step = { ArrowLeft: -16, ArrowRight: 16 }[e.key];
      if (step) { set(i, shown()[i] + step); keep(); } else if (e.key === "Enter") fit(i); else return;
      e.preventDefault();
    });
    h.append(grip);
  });
  reset.addEventListener("click", () => { widths = null; apply(); keep(); });
  widths = read();
  apply();
  new ResizeObserver(() => { if (widths && host.clientWidth !== last) { last = host.clientWidth; apply(); } }).observe(host);
});

// A cell that is cut shows its text as a tooltip.
document.addEventListener("mouseover", (e) => {
  const cell = e.target.closest?.("td, th");
  if (cell && !cell.title && cell.scrollWidth > cell.clientWidth) cell.title = cell.innerText.trim();
});

// Dashboard: load the page again after a while (without script: meta refresh), but never while the
// user selects documents, marks text or changes a column; the place on the page stays.
const every = Number(document.body.dataset.refresh);
if (every) {
  const session = storage("sessionStorage");
  const areas = () => [...document.querySelectorAll(".page, .table-host")];
  const places = session.get("tidysafe.scroll");
  session.set("tidysafe.scroll", null);
  if (places) areas().forEach((a, i) => { [a.scrollTop, a.scrollLeft] = places[i] ?? [0, 0]; });
  const busy = () => document.querySelector('input[name="ids[]"]:checked, body.resizing') || !getSelection().isCollapsed;
  const again = () => {
    if (busy()) { setTimeout(again, 5000); return; }
    session.set("tidysafe.scroll", areas().map((a) => [a.scrollTop, a.scrollLeft]));
    location.reload();
  };
  setTimeout(again, every * 1000);
}
