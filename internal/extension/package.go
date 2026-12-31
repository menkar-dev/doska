// Package extension reads extension packages and runs their rules during the writes of the board.
package extension

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
	"github.com/menkar-dev/doska/internal/luarule"
)

const (
	// MaxPackage bounds both the zip and what it unpacks to.
	MaxPackage = 1 << 20
	MaxSource  = 64 << 10
	MaxFiles   = 32
	// API is the version of the script interface this board speaks.
	API = luaapi.Version

	manifestFile = "manifest.json"
	mainFile     = "main.lua"
)

// Manifest is manifest.json.
type Manifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
	API         int    `json:"api"`
	// Points the package takes part in; left out, it is the status rule.
	Points   []string  `json:"points"`
	Settings []Setting `json:"-"`
}

type File struct {
	Name, Text string
}

type Package struct {
	Manifest
	Files []File   // by name
	Rules Rules    // known after Compile
	Types []string // keys of issue types a check may name besides the standard ones
	// an installed package was checked then; a type deleted since must not break it
	AnyTypes bool
}

var (
	idRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,39}$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,29}$`)
	// one folder at most; no leading dot, so neither "." nor ".."
	nameRe = regexp.MustCompile(`^([A-Za-z0-9_-]+/)?[A-Za-z0-9_-][A-Za-z0-9_.-]{0,63}$`)
)

// IsTest: the file is kept with the package for its author, and is no part of the rule.
func IsTest(name string) bool {
	dir, _, ok := strings.Cut(name, "/")
	return ok && strings.EqualFold(dir, "tests")
}

func allowedFile(name string) bool {
	return name == manifestFile || name == "README.md" || name == "LICENSE" || path.Ext(name) == ".lua"
}

// Read checks a zip and everything in it. Sizes in the zip's own headers are not believed.
func Read(data []byte) (*Package, error) {
	if len(data) > MaxPackage {
		return nil, i18n.Invalid("err.ext.too_big", MaxPackage>>20)
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, i18n.Invalid("err.ext.not_zip")
	}
	if len(z.File) > MaxFiles {
		return nil, i18n.Invalid("err.ext.files", MaxFiles)
	}
	p := &Package{}
	seen := map[string]bool{}
	left := MaxPackage
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") && f.UncompressedSize64 == 0 {
			continue
		}
		if !nameRe.MatchString(f.Name) || !allowedFile(f.Name) || !f.Mode().IsRegular() || f.Flags&1 != 0 || seen[strings.ToLower(f.Name)] {
			return nil, i18n.Invalid("err.ext.file_name", printable(f.Name, 80))
		}
		seen[strings.ToLower(f.Name)] = true
		rc, err := f.Open()
		if err != nil {
			return nil, i18n.Invalid("err.ext.not_zip")
		}
		b, err := io.ReadAll(io.LimitReader(rc, int64(left)+1))
		rc.Close()
		if err != nil {
			return nil, i18n.Invalid("err.ext.not_zip")
		}
		if left -= len(b); left < 0 {
			return nil, i18n.Invalid("err.ext.too_big", MaxPackage>>20)
		}
		if path.Ext(f.Name) == ".lua" && len(b) > MaxSource {
			return nil, i18n.Invalid("err.ext.source_too_big", f.Name, MaxSource>>10)
		}
		if !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
			return nil, i18n.Invalid("err.ext.not_text", f.Name)
		}
		p.Files = append(p.Files, File{f.Name, string(b)})
	}
	slices.SortFunc(p.Files, func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	return p, p.manifest()
}

// Zip packs the files, the same ones into the same bytes. What it makes is still to be read by Read.
func Zip(files []File) ([]byte, error) {
	files = slices.SortedFunc(slices.Values(files), func(a, b File) int { return strings.Compare(a.Name, b.Name) })
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range files {
		h := &zip.FileHeader{Name: f.Name, Method: zip.Deflate}
		h.SetMode(0o644)
		out, err := w.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := out.Write([]byte(f.Text)); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func printable(s string, max int) string {
	s = strings.Map(func(c rune) rune {
		if unicode.IsControl(c) || unicode.In(c, unicode.Bidi_Control) {
			return -1
		}
		return c
	}, strings.ToValidUTF8(s, ""))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return strings.TrimSpace(s)
}

func (p *Package) file(name string) (File, bool) {
	i := slices.IndexFunc(p.Files, func(f File) bool { return f.Name == name })
	if i < 0 {
		return File{}, false
	}
	return p.Files[i], true
}

func (p *Package) manifest() error {
	m, ok := p.file(manifestFile)
	if !ok {
		return i18n.Invalid("err.ext.no_file", manifestFile)
	}
	if _, ok := p.file(mainFile); !ok {
		return i18n.Invalid("err.ext.no_file", mainFile)
	}
	if err := p.decode([]byte(m.Text)); err != nil {
		return err
	}
	p.Name, p.Author, p.Description = printable(p.Name, 80), printable(p.Author, 80), printable(p.Description, 300)
	switch {
	case !idRe.MatchString(p.ID):
		return i18n.Invalid("err.ext.manifest", "id")
	case p.Name == "":
		return i18n.Invalid("err.ext.manifest", "name")
	case !versionRe.MatchString(p.Version):
		return i18n.Invalid("err.ext.manifest", "version")
	}
	return nil
}

var manifestKeys = []string{"id", "name", "version", "author", "description", "api", "points", "settings"}

// decode refuses what this version of the API does not know. The version goes first: a newer one may have new keys.
func (p *Package) decode(text []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(text, &raw); err != nil {
		return i18n.Invalid("err.ext.manifest", "JSON")
	}
	var api int
	if err := json.Unmarshal(raw["api"], &api); err != nil {
		return i18n.Invalid("err.ext.manifest", "api")
	}
	if api != API {
		return i18n.Invalid("err.ext.api", api, API)
	}
	for _, k := range slices.Sorted(maps.Keys(raw)) {
		if !slices.Contains(manifestKeys, k) {
			return i18n.Invalid("err.ext.key", printable(k, 40), strings.Join(manifestKeys, ", "))
		}
	}
	if err := json.Unmarshal(text, &p.Manifest); err != nil {
		key := "JSON"
		var wrong *json.UnmarshalTypeError
		if errors.As(err, &wrong) {
			key, _, _ = strings.Cut(wrong.Field, ".")
		}
		return i18n.Invalid("err.ext.manifest", key)
	}
	var err error
	if p.Settings, err = parseSettings(raw["settings"]); err != nil {
		return err
	}
	if p.Points == nil {
		p.Points = []string{luaapi.RuleStatus}
	}
	if len(p.Points) == 0 {
		return i18n.Invalid("err.ext.manifest", "points")
	}
	for _, name := range p.Points {
		if !slices.ContainsFunc(luaapi.Points, func(x luaapi.Point) bool { return x.Name == name }) {
			return i18n.Invalid("err.ext.point", printable(name, 40), API)
		}
	}
	return nil
}

// Verify is what a package owes before it is installed or saved: a name of the API that is not there would come out only
// when the rule gets to it. An installed package is only compiled, so that an update of the board does not break it.
func (p *Package) Verify() (*luarule.Program, error) {
	if err := luarule.CheckNames(p.sources()); err != nil {
		var name *luarule.NameError
		if errors.As(err, &name) && len(name.Near) > 0 {
			return nil, i18n.Invalid("err.ext.name_near", name.Place(), name.Name, strings.Join(name.Near, ", "))
		} else if name != nil {
			return nil, i18n.Invalid("err.ext.name", name.Place(), name.Name)
		}
		return nil, err
	}
	return p.compile(true)
}

// Compile runs the code once to see that it registers a rule, for live use: calls of the editor left behind do not
// stand in its way.
func (p *Package) Compile() (*luarule.Program, error) { return p.compile(false) }

func (p *Package) compile(trial bool) (*luarule.Program, error) {
	defaults, _ := Effective(p.Settings, nil)
	prog, err := luarule.Compile(p.sources(), defaults, luarule.Limits{Time: CallTime, Memory: CallMemory, Trial: trial})
	if err != nil {
		return nil, i18n.Invalid("err.ext.script", Reason(err))
	}
	if p.Rules, err = p.rules(prog); err != nil {
		return nil, err
	}
	return prog, nil
}

// sources go in the order of their names, main.lua last.
func (p *Package) sources() []luarule.File {
	var files []luarule.File
	var main []luarule.File
	for _, f := range p.Files {
		if path.Ext(f.Name) != ".lua" || IsTest(f.Name) {
			continue
		}
		file := luarule.File{Name: f.Name, Source: []byte(f.Text)}
		if f.Name == mainFile {
			main = append(main, file)
		} else {
			files = append(files, file)
		}
	}
	return append(files, main...)
}
