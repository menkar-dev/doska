// Package extdev is `doska ext`: an author makes, tests and packs an extension without a board,
// with the board's own reader, engine and limits.
package extdev

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/luarule"
)

const (
	testsDir = "tests"
	typesDir = "types"
)

type Built struct {
	Zip     []byte
	Package *extension.Package
	Program *luarule.Program
}

// Build packs the folder and runs every installation check except the taken version number.
// The same files give the same bytes.
func Build(dir string) (*Built, error) {
	files, err := collect(dir)
	if err != nil {
		return nil, err
	}
	return BuildFiles(files)
}

// Tests are left out. types are the board's issue types a check may name besides the standard ones.
func BuildFiles(files []extension.File, types ...string) (*Built, error) {
	files = slices.DeleteFunc(slices.Clone(files), func(f extension.File) bool { return extension.IsTest(f.Name) })
	data, err := extension.Zip(files)
	if err != nil {
		return nil, err
	}
	p, err := extension.Read(data)
	if err != nil {
		return nil, err
	}
	p.Types = types
	prog, err := p.Verify()
	if err != nil {
		return nil, err
	}
	return &Built{data, p, prog}, nil
}

// leaves out hidden files, tests/, types/ and packed zips
func collect(dir string) ([]extension.File, error) {
	if st, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: dir, Err: fs.ErrInvalid}
	}
	var out []extension.File
	size := 0
	// os.DirFS follows a folder that is itself a link, and gives names with forward slashes.
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || (d.IsDir() && (strings.EqualFold(name, testsDir) || strings.EqualFold(name, typesDir))) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() || (!strings.Contains(name, "/") && strings.EqualFold(filepath.Ext(name), ".zip")) {
			return nil
		}
		if !d.Type().IsRegular() {
			return i18n.Invalid("err.ext.file_name", name)
		}
		// so a wrong folder is not read whole
		if len(out) == extension.MaxFiles {
			return i18n.Invalid("err.ext.files", extension.MaxFiles)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > int64(extension.MaxPackage-size) {
			return i18n.Invalid("err.ext.too_big", extension.MaxPackage>>20)
		}
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return err
		}
		size += len(b)
		out = append(out, extension.File{Name: name, Text: string(b)})
		return nil
	})
	slices.SortFunc(out, func(a, b extension.File) int { return strings.Compare(a.Name, b.Name) })
	return out, err
}
