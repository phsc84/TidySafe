package pcapp

import "testing"

// The toast XML is a fixed template with escaped text (§20.7.4, C79).
func TestToastXML(t *testing.T) {
	for _, c := range []struct{ title, text, want string }{
		{"TidySafe", "Connection restored",
			`<toast launch="tidysafe:open" activationType="protocol"><visual><binding template="ToastGeneric"><text>TidySafe</text><text>Connection restored</text></binding></visual></toast>`},
		{"TidySafe: 3 filed · 1 to review", "",
			`<toast launch="tidysafe:open" activationType="protocol"><visual><binding template="ToastGeneric"><text>TidySafe: 3 filed · 1 to review</text></binding></visual></toast>`},
		{`a<b>&"c'`, "x\x00y\x1bz\uFFFE",
			`<toast launch="tidysafe:open" activationType="protocol"><visual><binding template="ToastGeneric"><text>a&lt;b&gt;&amp;&quot;c&apos;</text><text>xyz</text></binding></visual></toast>`},
		{"</text></binding><image src=\"x\"/>", "",
			`<toast launch="tidysafe:open" activationType="protocol"><visual><binding template="ToastGeneric"><text>&lt;/text&gt;&lt;/binding&gt;&lt;image src=&quot;x&quot;/&gt;</text></binding></visual></toast>`},
	} {
		if got := ToastXML(c.title, c.text); got != c.want {
			t.Errorf("ToastXML(%q, %q)\n got %s\nwant %s", c.title, c.text, got, c.want)
		}
	}
}
