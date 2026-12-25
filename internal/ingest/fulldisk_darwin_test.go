package ingest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/testutil/fulldisk"
)

// The disk fills up in the middle of an upload: nothing half is left in the inbox, the original stays, and
// it is taken once there is room again.
func TestDiskFullWhileCopying(t *testing.T) {
	r := newRig(t)
	big := "%PDF-1.4 " + strings.Repeat("x", 100<<10) + "\n%%EOF\n"
	r.upload("a.pdf", big)
	free := fulldisk.At(t, 64<<10)
	r.settle()
	free()
	if all := r.results(); len(all) != 1 || all[0].Status != control.IngestFailed || all[0].Error != "copy" || all[0].DonePath != "" {
		t.Errorf("results: %+v", all)
	}
	r.want("a.pdf", "")
	r.clk.Advance(time.Hour)
	r.round()
	r.want("_ingested/2027-01/a.pdf", "a.pdf")
	if b, err := os.ReadFile(filepath.Join(r.inbox, "a.pdf")); err != nil || string(b) != big {
		t.Errorf("the document in the inbox is not the upload: %d bytes, %v", len(b), err)
	}
}
