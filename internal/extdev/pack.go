// Package extdev is `doska ext`: an author makes, tests and packs an extension without a board. It reads and runs a
// package with the board's own reader, engine and limits.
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

// Built is a folder that the board would install.
type Built struct {
	Zip     []byte
	Package *extension.Package
	Program *luarule.Program
}

// Build packs the folder and puts the result through everything the board does at installation, a version number taken
// by other content aside. The same files give the same bytes.
func Build(dir string) (*Built, error) {
	files, err := collect(dir)
	if err != nil {
		return nil, err
	}
	return BuildFiles(files)
}

// BuildFiles is Build for files held in memory; tests among them are left out. types are the issue types of the board
// a check may name besides the standard ones.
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

// collect takes every file but what is the author's own: hidden ones, tests/, types/ and packed zips.
func collect(dir string) ([]extension.File, error) {
	if st, err := os.Stat(dir); err != nil {
		return nil, err
	} else if !st.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: dir, Err: fs.ErrInvalid}
	}
	var out []extension.File
	size := 0
	// os.DirFS follows a link given as the folder itself, and gives names with forward slashes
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
		// so that a wrong folder is not read whole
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
