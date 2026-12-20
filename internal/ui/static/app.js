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
  document.querySelectorAll("[data-copy], [data-copy-text]").forEach((b) => {
    b.hidden = false;
    b.addEventListener("click", async () => {
      const text = b.dataset.copyText !== undefined ? b.dataset.copyText : document.getElementById(b.dataset.copy).textContent;
      await navigator.clipboard.writeText(text);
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
      field("dir").placeholder = computedDir;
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
    show("result-dir", dir);
    show("result-file", `${name}.${form.dataset.ext}`);
    const { root, sep } = document.getElementById("result-path").dataset;
    show("result-path", [root, ...dir.split("/"), `${name}.${form.dataset.ext}`].join(sep));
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
