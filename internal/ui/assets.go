package ui

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"html/template"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// Embedded templates and static files (§18.1, §18.2). Static files are served under a name with
// a hash of their content, so browsers may keep them forever.

//go:embed templates/*.html static/*
var files embed.FS

const staticPrefix = "/static/"

type asset struct {
	data []byte
	mime string
}

// loadAssets returns the static files by served name ("app.3f2a91bc.css") and the URL by
// original name.
func loadAssets() (map[string]asset, map[string]string, error) {
	entries, err := fs.ReadDir(files, "static")
	if err != nil {
		return nil, nil, err
	}
	byName, urls := map[string]asset{}, map[string]string{}
	for _, e := range entries {
		b, err := files.ReadFile("static/" + e.Name())
		if err != nil {
			return nil, nil, err
		}
		sum := sha256.Sum256(b)
		ext := path.Ext(e.Name())
		name := strings.TrimSuffix(e.Name(), ext) + "." + hex.EncodeToString(sum[:4]) + ext
		m := map[string]string{".css": "text/css; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".svg": "image/svg+xml"}[ext]
		if m == "" { // the two above do not depend on the system's MIME table
			m = mime.TypeByExtension(ext)
		}
		byName[name] = asset{data: b, mime: m}
		urls[e.Name()] = staticPrefix + name
	}
	return byName, urls, nil
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	a, ok := s.assets[r.PathValue("file")]
	if !ok {
		w.Header().Set("Cache-Control", "no-store")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", a.mime)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(a.data)
}

// loadTemplates parses every page together with the shell (layout.html).
func loadTemplates(urls map[string]string) (map[string]*template.Template, error) {
	layout, err := template.New("layout.html").Funcs(template.FuncMap{
		"repeats": repeatText,
		"marked":  markedParts,
		"day":     dayField,
		"month":   monthOnly,
		"asset":   func(name string) string { return urls[name] },
	}).ParseFS(files, "templates/layout.html", "templates/parts.html")
	if err != nil {
		return nil, err
	}
	out := map[string]*template.Template{}
	for _, name := range []string{"dashboard", "message", "item", "documents", "log", "file", "rules", "rule", "ruledraft", "config"} {
		t, err := layout.Clone()
		if err == nil {
			t, err = t.ParseFS(files, "templates/"+name+".html")
		}
		if err != nil {
			return nil, err
		}
		out[name] = t
	}
	return out, nil
}
