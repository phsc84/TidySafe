package pipeline

// Whose a document is (§10.8), when accounts, clients or the version have changed since it was read (C253).

// checkKeys compares the keys of all documents with what their texts give now: after a start, because an older
// version can have read them in another way, and after accounts or clients have changed (C212, C253). A document
// with the key of an account or client that is not clearly its own would go on teaching its folder for it. Nothing
// is decided before it is done. done is false if it made way for the user or the daemon is stopping; the next
// scan goes on.
func (d *Daemon) checkKeys() (done bool) {
	k := &d.run.keys
	if !k.due {
		return true
	}
	if k.left == nil {
		err := d.rows(`SELECT file_id FROM files WHERE root IN ('archive_root', 'review', 'trash') ORDER BY file_id`, nil, func(scan func(...any) error) error {
			var id string
			err := scan(&id)
			k.left = append(k.left, id)
			return err
		})
		if err != nil {
			k.left = nil
			return false
		}
	}
	renewed := 0
	for len(k.left) > 0 {
		if text := d.cachedText(k.left[0]); text != "" {
			changed, err := d.renewKeys(k.left[0], text)
			if err != nil || d.halted != nil {
				return false
			}
			if changed {
				renewed++
			}
		}
		k.left = k.left[1:]
		d.runQuick()
		if d.ctx.Err() != nil {
			return false
		}
		if len(d.queue) > 0 && len(k.left) > 0 {
			d.scanAgain()
			return false
		}
	}
	if renewed > 0 {
		d.log.Info("keys of documents renewed", "count", renewed)
	}
	*k = keyCheck{}
	return true
}

// keyCheck is the state of checkKeys.
type keyCheck struct {
	due  bool
	left []string // file IDs to look at; nil: not begun
}

// scanAgain lets a scan that makes way for the user go on right after the user's commands.
func (d *Daemon) scanAgain() {
	select {
	case d.again <- struct{}{}:
	default:
	}
}
