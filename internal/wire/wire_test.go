package wire

import (
	"strings"
	"testing"
)

func TestTargetValid(t *testing.T) {
	file := strings.Repeat("0a", 32)
	for _, tc := range []struct {
		t    Target
		want bool
	}{
		{Target{Page: PageDashboard}, true},
		{Target{Page: PageTechnical, With: map[string]string{"event": "error"}}, true},
		{Target{Page: PageWaiting, ID: "rv-000012"}, true},
		{Target{Page: PageDocument, ID: file}, true},
		{Target{Page: PageRule, ID: "r-0008"}, true},
		{Target{}, false},
		{Target{Page: "https://example.org"}, false},
		{Target{Page: PageDashboard, ID: "x"}, false},
		{Target{Page: PageWaiting}, false},
		{Target{Page: PageWaiting, ID: "rv-000012/../../log"}, false},
		{Target{Page: PageWaiting, ID: "rv-000012\n"}, false},
		{Target{Page: PageDocument, ID: strings.ToUpper(file)}, false},
		{Target{Page: PageRule, ID: "r-"}, false},
	} {
		if got := tc.t.Valid(); got != tc.want {
			t.Errorf("%+v: %v", tc.t, got)
		}
	}
}
