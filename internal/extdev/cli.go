package extdev

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luaapi"
)

const usage = `doska ext works with an extension on this computer; it needs no board, database or network.

  doska ext new FOLDER          a new extension: manifest, rule, test and the types for the editor
  doska ext test [FOLDER]       run tests/*.lua with the engine and the limits of the board
  doska ext pack [-o FILE] [FOLDER]   check the folder and make the package to install

The API is a trial one until Doska 1.0; see docs/extensions.md.
`

const (
	exitOK = iota
	exitError
	exitUsage
)

// Main runs `doska ext`; args come after "ext".
func Main(args []string, out, errw io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(errw, usage)
		return exitUsage
	}
	cmd := args[0]
	flags := flag.NewFlagSet("doska ext "+cmd, flag.ContinueOnError)
	flags.SetOutput(errw)
	var file string
	if cmd == "pack" {
		flags.StringVar(&file, "o", "", "the file to write; ID-VERSION.zip when not given")
	}
	if err := flags.Parse(args[1:]); err != nil {
		return exitUsage
	}
	dir, given := ".", flags.NArg() > 0
	if given {
		dir = flags.Arg(0)
		// flags may stand after the folder too
		if err := flags.Parse(flags.Args()[1:]); err != nil {
			return exitUsage
		}
	}
	var err error
	switch {
	case flags.NArg() > 0:
		fmt.Fprint(errw, usage)
		return exitUsage
	case cmd == "new" && given:
		err = create(dir, out)
	case cmd == "test":
		err = test(dir, out)
	case cmd == "pack":
		err = pack(dir, file, out)
	default:
		fmt.Fprint(errw, usage)
		return exitUsage
	}
	if errors.Is(err, errFailed) {
		return exitError
	}
	if err != nil {
		var loc i18n.Localized
		if errors.As(err, &loc) {
			fmt.Fprintln(errw, loc.Text(i18n.LangEN))
		} else {
			fmt.Fprintln(errw, err)
		}
		return exitError
	}
	return exitOK
}

var errFailed = errors.New("tests failed")

func test(dir string, out io.Writer) error {
	b, err := Build(dir)
	if err != nil {
		return err
	}
	cases, err := Cases(dir)
	if err != nil {
		return err
	}
	if len(cases) == 0 {
		return fmt.Errorf("no tests: add test(...) to a .lua file in %s", filepath.Join(dir, testsDir))
	}
	failed := 0
	for _, c := range cases {
		got, err := Run(b, c)
		if err != nil {
			return fmt.Errorf("%s:%d: %w", c.File, c.Line, err)
		}
		if got.Printed != "" {
			fmt.Fprintf(out, "%s:%d: %s prints:\n  %s\n", c.File, c.Line, c.Name, strings.ReplaceAll(got.Printed, "\n", "\n  "))
		}
		if c.passed(got) {
			continue
		}
		failed++
		fmt.Fprintf(out, "%s:%d: FAIL %s: want %s, got %s\n", c.File, c.Line, c.Name, say(c.Want, c.Text), say(got.Kind, got.Text))
	}
	if failed > 0 {
		fmt.Fprintf(out, "FAIL: %d of %d\n", failed, len(cases))
		return errFailed
	}
	fmt.Fprintf(out, "ok: %d passed\n", len(cases))
	return nil
}

func say(kind, text string) string {
	if text == "" {
		return kind
	}
	return fmt.Sprintf("%s %q", kind, text)
}

func pack(dir, file string, out io.Writer) error {
	b, err := Build(dir)
	if err != nil {
		return err
	}
	if file == "" {
		file = b.Package.ID + "-" + b.Package.Version + ".zip"
	}
	// so that a slip in -o does not write over a source
	if !strings.EqualFold(filepath.Ext(file), ".zip") {
		return fmt.Errorf("%s: the package is a .zip file", file)
	}
	if err := os.WriteFile(file, b.Zip, 0o644); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s: %s %s, %d files, %d bytes\n", file, b.Package.ID, b.Package.Version, len(b.Package.Files), len(b.Zip))
	return nil
}

var notID = regexp.MustCompile(`[^a-z0-9]+`)

func create(dir string, out io.Writer) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	id := strings.Trim(notID.ReplaceAllString(strings.ToLower(filepath.Base(abs)), "-"), "-")
	if len(id) > 40 {
		id = strings.TrimRight(id[:40], "-")
	}
	if len(id) < 2 {
		return fmt.Errorf("%s: name the folder with at least two Latin letters or digits, it becomes the id", dir)
	}
	entries, err := os.ReadDir(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("%s is not an empty folder: %w", dir, err)
	case len(entries) > 0:
		return fmt.Errorf("%s is not empty: nothing is written", dir)
	}
	for _, f := range template(id, "") {
		p := filepath.Join(dir, filepath.FromSlash(f.name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, []byte(f.text), 0o644); err != nil {
			return err
		}
	}
	arg := dir
	if strings.ContainsRune(arg, ' ') {
		arg = `"` + arg + `"`
	}
	fmt.Fprintf(out, "%s is ready. Next: doska ext test %s\n", dir, arg)
	return nil
}

type templateFile struct{ name, text string }

// Template is a new extension as the board opens it: the files of the package and its tests.
func Template(id, name string) []extension.File {
	var out []extension.File
	for _, f := range template(id, name) {
		if !strings.HasPrefix(f.name, ".") && !strings.HasPrefix(f.name, typesDir+"/") {
			out = append(out, extension.File{Name: f.name, Text: f.text})
		}
	}
	return out
}

func template(id, name string) []templateFile {
	if name == "" {
		name = strings.ToUpper(id[:1]) + strings.ReplaceAll(id[1:], "-", " ")
	}
	quoted, _ := json.Marshal(name)
	return []templateFile{
		{"manifest.json", fmt.Sprintf(`{
  "id": %q,
  "name": %s,
  "version": "0.1.0",
  "author": "",
  "description": "",
  "api": %d,
  "points": [%q],
  "settings": [
    {"key": "require_assignee", "title": {"en": "Ask for an assignee", "ru": "Требовать исполнителя"}, "type": "boolean", "default": true}
  ]
}
`, id, quoted, luaapi.Version, luaapi.Validate)},
		{"main.lua", `-- when it is asked, what it asks for, and what it says when that is not there
doska.validate "assignee" {
  event = "status",
  to = { category = "done" },
  settings = { require_assignee = true },
  need = { assignee = true },
  answer = "warn",
  say = "Nobody is assigned to {issue}",
}
`},
		{testsDir + "/rule.lua", `test("closing without an assignee is warned about", {
  from = "in_progress",
  to = "done",
  want = "warn",
  text = "Nobody is assigned",
})

test("closing with an assignee passes", {
  issue = { assignee = "alex" },
  from = "in_progress",
  to = "done",
  want = "pass",
})

test("the project may not ask for one", {
  settings = { require_assignee = false },
  from = "in_progress",
  to = "done",
  want = "pass",
})
`},
		{typesDir + "/doska.lua", luaapi.Stub()},
		{".luarc.json", luarc},
	}
}

// LuaLS reads the types from types/; the libraries a rule does not have are not offered.
const luarc = `{
  "runtime.version": "Lua 5.4",
  "runtime.builtin": { "io": "disable", "os": "disable", "debug": "disable", "package": "disable", "coroutine": "disable" },
  "workspace.library": ["types"]
}
`
