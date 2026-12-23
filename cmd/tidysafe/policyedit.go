package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/phsc84/tidysafe/internal/clock"
	"github.com/phsc84/tidysafe/internal/config"
	"github.com/phsc84/tidysafe/internal/control"
	"github.com/phsc84/tidysafe/internal/rules"
)

const policyUse = "tidysafe policy get | check | put [--policy PATH]  or  policy value [--policy PATH] KEY"

// policyText is what `policy get` prints and `policy check` and `policy put` read (§17.2, C136).
type policyText struct {
	Text    string `json:"text"`
	Version string `json:"version,omitempty"` // sha256 of the file the edit started from
}

// policyAnswer is what `policy check` and `policy put` print.
type policyAnswer struct {
	Problems       []config.Problem `json:"problems"`
	NeedsInstaller []string         `json:"needs_installer,omitempty"` // nothing was written
	Changed        []string         `json:"changed,omitempty"`
	Mode           string           `json:"mode,omitempty"` // of policy check: runtime.mode of the text
	Saved          bool             `json:"saved"`
	Applied        bool             `json:"applied"` // false: saved, in force when the daemon starts
}

// policyEditor saves an edited policy. It runs as the admin user, who owns the file; the daemon cannot
// write it (I6).
type policyEditor struct {
	path   string
	clk    clock.Clock
	reload func(p *config.Policy) error
}

// cmdPolicy implements `tidysafe policy get|check|put|value` for the PC app and install.sh.
func cmdPolicy(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		return usageErr(stderr, policyUse)
	}
	verb := args[0]
	fl, path := newFlags("policy "+verb, stderr)
	want := 0
	if verb == "value" {
		want = 1
	}
	if err := fl.Parse(args[1:]); err != nil || fl.NArg() != want {
		return usageErr(stderr, policyUse)
	}
	fail := func(rc int, err error) int {
		fmt.Fprintf(stderr, "tidysafe policy %s: %v\n", verb, err)
		return rc
	}
	e := policyEditor{path: *path, clk: clock.System{}, reload: func(p *config.Policy) error {
		ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
		defer cancel()
		_, err := control.Call(ctx, p.Control.Socket, "reload", nil)
		return err
	}}
	switch verb {
	case "value":
		data, err := os.ReadFile(*path)
		if err != nil {
			return fail(exitError, err)
		}
		p, err := config.ParseLoose(data)
		if err != nil {
			return fail(exitError, err)
		}
		lines, err := p.Value(fl.Arg(0))
		if err != nil {
			return fail(exitUsage, err)
		}
		for _, l := range lines {
			fmt.Fprintln(stdout, l)
		}
		return exitOK
	case "get":
		data, err := os.ReadFile(*path)
		if err != nil {
			return fail(exitError, err)
		}
		return printJSON(stdout, policyText{Text: string(data), Version: textVersion(data)})
	case "check", "put":
		var in policyText
		data, err := io.ReadAll(io.LimitReader(stdin, control.MaxRequestBytes+1))
		if err == nil && len(data) > control.MaxRequestBytes {
			err = fmt.Errorf("more than %d KiB on stdin", control.MaxRequestBytes>>10)
		}
		if err == nil {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.DisallowUnknownFields()
			err = dec.Decode(&in)
		}
		if err != nil {
			return fail(exitUsage, fmt.Errorf("JSON with the text is expected on stdin: %w", err))
		}
		if verb == "check" {
			return printJSON(stdout, e.compare([]byte(in.Text)))
		}
		ans, err := e.put([]byte(in.Text), in.Version)
		if err != nil {
			return fail(exitFor(err), err)
		}
		return printJSON(stdout, ans)
	}
	return usageErr(stderr, policyUse)
}

func printJSON(w io.Writer, v any) int {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return exitError
	}
	return exitOK
}

func textVersion(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// check validates text as the daemon does, and the rules in force against its categories.
func (e policyEditor) check(text []byte) (*config.Policy, []config.Problem) {
	next, probs := config.Check(text)
	if len(probs) > 0 {
		return nil, probs
	}
	probs = []config.Problem{}
	old := next // before the first installation
	if data, err := os.ReadFile(e.path); err == nil {
		if p, err := config.ParseLoose(data); err == nil {
			old = p
		}
	}
	data, err := os.ReadFile(filepath.Join(old.Paths.RulesRepo, "rules.yaml"))
	if err != nil {
		return next, probs // no rules yet
	}
	if _, err := rules.Parse(data, categorySet(old)); err != nil {
		return next, probs // faulty before this change; the daemon says so itself
	}
	var ve *rules.ValidationError
	if _, err := rules.Parse(data, categorySet(next)); errors.As(err, &ve) {
		for _, t := range ve.Problems {
			probs = append(probs, config.Problem{Key: "categories", Text: "a rule would no longer be valid: " + t})
		}
	} else if err != nil {
		probs = append(probs, config.Problem{Key: "categories", Text: err.Error()})
	}
	return next, probs
}

// compare is `policy check`: the problems, or what a save would change. It writes nothing.
func (e policyEditor) compare(text []byte) policyAnswer {
	next, probs := e.check(text)
	ans := policyAnswer{Problems: probs}
	if len(probs) > 0 {
		return ans
	}
	ans.Mode = next.Runtime.Mode
	if old, err := os.ReadFile(e.path); err == nil { // none before the first installation
		if was, err := config.ParseLoose(old); err == nil {
			ans.Changed, ans.NeedsInstaller = config.Changed(was, next)
		}
	}
	return ans
}

// put saves text and has the daemon take it over (§17.2). version is the sha256 of the file the edit
// started from.
func (e policyEditor) put(text []byte, version string) (policyAnswer, error) {
	ans := policyAnswer{Problems: []config.Problem{}}
	old, err := os.ReadFile(e.path)
	if err != nil {
		return ans, err
	}
	if textVersion(old) != version {
		return ans, control.Errorf(control.CodeConflict, "the settings were changed on the Mac while you were editing")
	}
	next, probs := e.check(text)
	if len(probs) > 0 {
		ans.Problems = probs
		return ans, nil
	}
	if bytes.Equal(old, text) {
		ans.Saved, ans.Applied = true, true
		return ans, nil
	}
	was, err := config.ParseLoose(old)
	if err != nil { // the file in force cannot be read: only the installer can say what is needed
		ans.NeedsInstaller = []string{"policy.yaml"}
		return ans, nil
	}
	changed, installer := config.Changed(was, next)
	if len(installer) > 0 {
		ans.NeedsInstaller = installer
		return ans, nil
	}
	info, err := os.Stat(e.path)
	if err != nil {
		return ans, err
	}
	backup, err := e.backup(old, info)
	if err != nil {
		return ans, err
	}
	if err := replaceFile(e.path, text, info); err != nil {
		os.Remove(backup)
		return ans, err
	}
	ans.Changed, ans.Saved = changed, true
	err = e.reload(was)
	var refused *control.Error
	if errors.As(err, &refused) && refused.Code == control.CodeBadRequest {
		if err := replaceFile(e.path, old, info); err != nil {
			return ans, fmt.Errorf("TidySafe refused the settings (%s), and the previous file could not be put back; it is %s: %w", refused.Message, backup, err)
		}
		os.Remove(backup)
		e.reload(was) // the file in force is the old one again
		return policyAnswer{Problems: []config.Problem{{Text: refused.Message}}}, nil
	}
	ans.Applied = err == nil // not reachable or busy: the daemon reads the file at its next start or scan
	return ans, nil
}

// backup keeps the previous file beside the new one, as the installer does.
func (e policyEditor) backup(old []byte, info os.FileInfo) (string, error) {
	base := e.path + "." + e.clk.Now().Format("20060102-150405")
	for i := 1; ; i++ {
		name := base
		if i > 1 {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, os.ErrExist) && i < 100 {
			continue
		}
		if err != nil {
			return "", err
		}
		if err := writeLike(f, old, info); err != nil {
			os.Remove(name)
			return "", err
		}
		return name, nil
	}
}

// replaceFile writes data with the owner, group and mode of info and renames it over path (§6.2).
func replaceFile(path string, data []byte, info os.FileInfo) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".policy-*.tmp")
	if err != nil {
		return err
	}
	if err := writeLike(f, data, info); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	return syncDir(filepath.Dir(path))
}

func writeLike(f *os.File, data []byte, info os.FileInfo) error {
	err := likeFile(f, info)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}
