package pipeline

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/docgen"
)

// paths.archive_folders (C41): the archive shares archive_root with folders that are none of
// TidySafe's business.
func TestArchiveFolders(t *testing.T) {
	e := newEnv(t)
	e.setPolicy("mode: dry_run", "mode: live")
	e.setPolicy("archive_folders: []", `archive_folders: [Steuern, Versicherungen, Bank, rechnungen]`)
	for _, dir := range []string{"Steuern", "Versicherungen", "Bank", "Rechnungen"} {
		os.MkdirAll(filepath.Join(e.root, "archive", dir), 0o750)
	}
	d := e.startProcessing(t)
	e.archive("Rechnungen/2025/2025-11-03_Musterwerk-Energie-AG_Rechnung.pdf", docgen.TextPDF(oldInvoice))
	e.archive("Privat/geheim.txt", []byte("privat"))
	e.archive("Privat/Rechnungen/2025/2025-11-03_Musterwerk_Rechnung.pdf", docgen.TextPDF("Musterwerk\nPrivat"))
	e.archive("lose.txt", []byte("lose"))
	if r := d.mustIndex(t, control.IndexArchiveArgs{}); r.Hashed != 1 || r.Imported != 1 || r.Skipped+r.Errors != 0 {
		t.Errorf("import: %+v", r)
	}
	if n := d.queryInt(t, `SELECT COUNT(*) FROM events WHERE data LIKE '%geheim%' OR data LIKE '%Privat%' OR data LIKE '%lose%'`); n != 0 {
		t.Errorf("%d events about files outside the archive folders", n)
	}

	// A folder entered in review must be inside.
	e.inbox("brief.pdf", docgen.TextPDF(letterText))
	if r := d.settle(t, e); r.Counts.Review != 1 {
		t.Fatalf("%+v", r)
	}
	it := d.items(t)[0]
	v := &ResolveValues{Category: "rechnung", Issuer: "Muster", Date: "2026-11-01", Dir: "Privat/2026"}
	_, err := d.resolve(t, it.id, "file", v, it.version)
	var fe FieldErrors
	if !errors.As(err, &fe) || !strings.Contains(fe["dir"], "archive folders") {
		t.Errorf("folder outside: %v", err)
	}
	v.Dir = "Rechnungen/Briefe"
	if _, err := d.resolve(t, it.id, "file", v, it.version); err != nil {
		t.Errorf("folder inside: %v", err)
	}

	// A document moved out of the folders is gone for TidySafe. A folder that was renamed as a
	// whole is not a deletion: the policy has to follow.
	archived := func() int { return d.queryInt(t, `SELECT COUNT(*) FROM files WHERE status = 'archived'`) }
	if archived() != 2 {
		t.Fatalf("archived: %d", archived())
	}
	dir := filepath.Join(e.root, "archive")
	os.Rename(filepath.Join(dir, "Rechnungen"), filepath.Join(dir, "Rechnungen alt"))
	e.clk.Advance(time.Hour)
	d.do(d.syncTick)
	if archived() != 2 {
		t.Error("a renamed archive folder counts as deleted files")
	}
	os.Rename(filepath.Join(dir, "Rechnungen alt"), filepath.Join(dir, "Rechnungen"))
	moved := e.files("archive/Rechnungen/Briefe")[0]
	os.Rename(filepath.Join(dir, "Rechnungen/Briefe", moved), filepath.Join(dir, "Privat", moved))
	e.clk.Advance(time.Hour)
	d.do(d.syncTick)
	if archived() != 1 {
		t.Errorf("archived after moving one out: %d", archived())
	}
	d.stop()

	os.RemoveAll(filepath.Join(dir, "Bank")) // S4
	loaded, err := config.Load(e.policy)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range RunChecks(CheckEnv{PolicyPath: e.policy, Loaded: loaded, UID: os.Getuid()}) {
		if r.ID == "S4" && (r.Status != CheckFail || !strings.Contains(r.Detail, "Bank")) {
			t.Errorf("S4 with a missing folder: %+v", r)
		}
	}
}

// Outside dry run the daemon needs write access to the archive; without it the mode does not
// change (C51).
func TestModeNeedsWriteAccess(t *testing.T) {
	e := newEnv(t)
	os.MkdirAll(filepath.Join(e.root, "archive", "Rechnungen"), 0o750)
	e.setPolicy("archive_folders: []", "archive_folders: [Rechnungen, Steuern, Versicherungen, Bank]")
	for _, f := range []string{"Steuern", "Versicherungen", "Bank"} {
		os.MkdirAll(filepath.Join(e.root, "archive", f), 0o750)
	}
	e.writePolicy(e.src)
	d := e.start()
	dir := filepath.Join(e.root, "archive", "Bank")
	os.Chmod(dir, 0o550)
	t.Cleanup(func() { os.Chmod(dir, 0o750) })
	supervised := strings.Replace(e.src, "mode: dry_run", "mode: supervised", 1)
	e.writePolicy(supervised)
	if _, err := d.cmd(t, "reload"); err == nil || !strings.Contains(err.Error(), "run the installer") {
		t.Errorf("without write access: %v", err)
	}
	if st, _ := d.cmd(t, "status"); st["mode"] != "dry_run" || !strings.Contains(attentionKinds(st), "config_rejected") {
		t.Errorf("status: %v", st)
	}
	os.Chmod(dir, 0o750)
	if _, err := d.cmd(t, "reload"); err != nil {
		t.Errorf("with write access: %v", err)
	}
	if st, _ := d.cmd(t, "status"); st["mode"] != "supervised" {
		t.Errorf("status: %v", st)
	}
}
