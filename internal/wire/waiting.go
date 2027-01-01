package wire

// Waiting is a document that waits for the user (§18.6.3).
type Waiting struct {
	ID           string   `json:"id"`
	FileID       string   `json:"file_id"`
	Name         string   `json:"name"`
	Status       string   `json:"status"` // one line below the title
	Reason       string   `json:"reason"`
	ReasonText   string   `json:"reason_text"`
	Check        []string `json:"check,omitempty"`
	Note         string   `json:"note,omitempty"`
	Version      int64    `json:"version"`
	Prev         string   `json:"prev,omitempty"`
	Next         string   `json:"next,omitempty"`
	Position     int      `json:"position"` // 0 if it is not open
	Total        int      `json:"total"`
	CanFile      bool     `json:"can_file"`
	CanTry       bool     `json:"can_try"` // dry run: the result is shown, nothing is filed
	CanReopen    bool     `json:"can_reopen"`
	CanDelete    bool     `json:"can_delete"` // and moved back to Downloads
	Images       Images   `json:"images"`
	Values       Values   `json:"values"`
	Account      *Fact    `json:"account,omitempty"` // the own account, or why none; nil if the settings have none (C245)
	Ext          string   `json:"ext"`
	Preview      Preview  `json:"preview"`
	Categories   []Option `json:"categories,omitempty"`
	Payments     []Option `json:"payments,omitempty"`
	Senders      []string `json:"senders,omitempty"` // possible ones
	Known        []string `json:"known,omitempty"`   // all of them
	Folders      []string `json:"folders,omitempty"`
	Printed      string   `json:"printed,omitempty"` // what the invoice says about its payment
	Source       Fact     `json:"source"`
	Facts        []Fact   `json:"facts"`
	Masked       bool     `json:"masked"`
	CanRule      bool     `json:"can_rule"`
	SeveralKinds bool     `json:"several_kinds"`
	Like         *Like    `json:"like,omitempty"`
}

// Places is where the values of a proposal stand on the page images (§18.6.3, C245).
type Places struct {
	Account Found `json:"account"`
	Date    Found `json:"date"`
	Sender  Found `json:"sender"`
}

// Found are the places of one value.
type Found struct {
	Text string `json:"text"` // for the user: the pages, or why nothing is framed
	At   []Spot `json:"at,omitempty"`
}

// Spot is a part of page Page (1 to 5), in ten-thousandths of its width and height.
type Spot struct {
	Page   int `json:"page"`
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

// Like has the values of the similar document a proposal comes from, for the user to take over (C215). A date
// is not among them: it belongs to that document.
type Like struct {
	Sender  string `json:"sender,omitempty"`
	Payment string `json:"payment,omitempty"`
	Suffix  string `json:"suffix,omitempty"`
}
