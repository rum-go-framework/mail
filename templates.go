package mail

import (
	"bytes"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"io"
	"io/fs"
	"strings"
	texttemplate "text/template"
)

// Templates renders emails from templates the application supplies. For a
// name "welcome" it looks for welcome.html (html/template), welcome.txt and
// welcome.subject (both text/template); the subject is optional, and so is
// one of html/txt. All files of a kind are parsed into one set, so
// {{define}}d layouts can be shared between templates.
type Templates struct {
	html *htmltemplate.Template
	text *texttemplate.Template
}

// ErrTemplateNotFound is returned by Render when neither name.html nor
// name.txt exists.
var ErrTemplateNotFound = errors.New("mail: template not found")

// NewTemplates parses the *.html, *.txt and *.subject files at the root of
// fsys (use fs.Sub for a subdirectory). funcs, which may be nil, is added to
// every template.
func NewTemplates(fsys fs.FS, funcs map[string]any) (*Templates, error) {
	t := &Templates{
		html: htmltemplate.New("").Funcs(funcs),
		text: texttemplate.New("").Funcs(funcs),
	}
	if err := parseGlob(fsys, "*.html", func(p ...string) error {
		_, err := t.html.ParseFS(fsys, p...)
		return err
	}); err != nil {
		return nil, err
	}
	for _, g := range []string{"*.txt", "*.subject"} {
		if err := parseGlob(fsys, g, func(p ...string) error {
			_, err := t.text.ParseFS(fsys, p...)
			return err
		}); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// parseGlob tolerates a pattern with no matches, which ParseFS treats as an
// error but which is legitimate here (e.g. text-only mails).
func parseGlob(fsys fs.FS, pattern string, parse func(...string) error) error {
	files, err := fs.Glob(fsys, pattern)
	if err != nil || len(files) == 0 {
		return err
	}
	if err := parse(files...); err != nil {
		return fmt.Errorf("mail: parse %s: %w", pattern, err)
	}
	return nil
}

// Render executes the templates called name with data. A missing part is
// returned empty. The subject is trimmed, since template files end with a
// newline that would otherwise reach the header.
func (t *Templates) Render(name string, data any) (subject, text, html string, err error) {
	ht, tt := t.html.Lookup(name+".html"), t.text.Lookup(name+".txt")
	if ht == nil && tt == nil {
		return "", "", "", fmt.Errorf("%w: %q", ErrTemplateNotFound, name)
	}
	if st := t.text.Lookup(name + ".subject"); st != nil {
		if subject, err = exec(st.Execute, data); err != nil {
			return "", "", "", fmt.Errorf("mail: render %s.subject: %w", name, err)
		}
		subject = strings.TrimSpace(subject)
	}
	if tt != nil {
		if text, err = exec(tt.Execute, data); err != nil {
			return "", "", "", fmt.Errorf("mail: render %s.txt: %w", name, err)
		}
	}
	if ht != nil {
		if html, err = exec(ht.Execute, data); err != nil {
			return "", "", "", fmt.Errorf("mail: render %s.html: %w", name, err)
		}
	}
	return subject, text, html, nil
}

func exec(f func(w io.Writer, data any) error, data any) (string, error) {
	var b bytes.Buffer
	err := f(&b, data)
	return b.String(), err
}
