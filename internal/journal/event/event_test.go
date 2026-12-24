package event

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The names of the events and of their fields never change, because old journals stay as they are.
func TestRecordsStayTheSame(t *testing.T) {
	ptr := func(s string) *string { return &s }
	n := 5
	loc := &Loc{Root: "archive_root", Path: "a/b.pdf"}
	base := Classification{OriginalName: "a.pdf", Method: "rule", MatchedRules: []string{"r"}, ShadowedRules: []string{}, RuleID: "r", Category: "c", Issuer: "i", Fingerprint: "f"}
	const baseJSON = `"category":"c","fingerprint":"f","issuer":"i","matched_rules":["r"],"method":"rule","original_name":"a.pdf","rule_id":"r","shadowed_rules":[]`
	with := func(f func(c *Classification)) Classification { c := base; f(&c); return c }
	for _, c := range []struct {
		data Data
		want string
	}{
		{base, `{` + baseJSON + `}`},
		{with(func(c *Classification) {
			c.DirPattern, c.NamePattern, c.SchemeRef = ptr(""), ptr("n"), ptr("s")
			c.SenderCategories = []string{}
			c.ByModel = &ByModel{Model: "m", MarginPM: &n, Grounding: map[string]bool{"issuer": true}}
		}), `{` + baseJSON + `,"confidence_pm":0,"date_read":"","dir_pattern":"","doc_type":"","duration_ms":0,"grounding":{"issuer":true},"issuer_read":"","margin_pm":5,` +
			`"model":"m","model_digest":"","name_pattern":"n","prompt_sha256":"","scheme_ref":"s","sender_categories":[]}`},
		{with(func(c *Classification) {
			c.ByArchive = &ByArchive{GroupCategories: []string{"c"}, Features: []string{}}
		}),
			`{` + baseJSON + `,"archive_signal_conflict":false,"features":[],"group_categories":["c"],"group_size":0,"key_kind":"","ref_seq":0}`},
		{with(func(c *Classification) { c.Payment, c.Imported = ptr(""), &Imported{Date: "2026-01-02"} }),
			`{` + baseJSON + `,"date":"2026-01-02","issuer_text":"","payment":""}`},
		{ActionIntent{Op: "purge", Src: *loc}, `{"dst":null,"expect":{"dev":0,"ino":0,"size":0},"mode":"","op":"purge","src":{"path":"a/b.pdf","root":"archive_root"}}`},
		{ActionResult{IntentSeq: 1, Op: "file", Status: "ok", Dst: loc, DstSize: new(int64), RehashOK: true},
			`{"dst":{"path":"a/b.pdf","root":"archive_root"},"dst_size":0,"intent_seq":1,"op":"file","rehash_ok":true,"status":"ok"}`},
		{ActionResult{Status: "failed", Error: &Failure{Code: "rename"}}, `{"dst":null,"error":{"code":"rename"},"intent_seq":0,"op":"","status":"failed"}`},
		{ReviewCreated{ReviewID: "rv", Fields: []string{}}, `{"fields":[],"proposal":null,"reason":"","review_id":"rv","virtual":false}`},
		{ReviewResolved{ReviewID: "rv", Action: "unfile", Version: 2}, `{"action":"unfile","corrected":false,"review_id":"rv","values":{},"version":2}`},
		{ReviewResolved{Values: Values{&Filed{Category: "c"}}, Kept: &Kept{}}, `{"action":"","corrected":false,"dir_pattern":"","issuer_text":"","name_pattern":"",` +
			`"review_id":"","values":{"category":"c","date":"","dir":"","issuer":"","name":""},"version":0}`},
		{ArchiveMoved{To: loc}, `{"from":null,"how":"","ino":0,"learned":null,"size":0,"to":{"path":"a/b.pdf","root":"archive_root"}}`},
		{IngestResult{IntentSeq: 1, Status: "ok"}, `{"done_path":null,"dst_name":null,"error":null,"intent_seq":1,"status":"ok"}`},
		{KeysRenewed{Rekey: true, SenderKeys: []SenderKey{}}, `{"iban_count":0,"rekey":true,"sender_keys":[],"text_chars":0}`},
		{Retry{}, `{}`},
	} {
		b, err := json.Marshal(c.data)
		if err != nil {
			t.Fatal(err)
		}
		if !sameJSON(b, []byte(c.want)) {
			t.Errorf("%s:\n got %s\nwant %s", c.data.Event(), b, c.want)
		}
		again := reflect.New(reflect.TypeOf(c.data))
		if err := json.Unmarshal(b, again.Interface()); err != nil {
			t.Errorf("%s: %v", c.data.Event(), err)
		} else if b2, _ := json.Marshal(again.Interface()); !sameJSON(b, b2) {
			t.Errorf("%s read and written again: %s", c.data.Event(), b2)
		}
	}
}

func sameJSON(a, b []byte) bool {
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
