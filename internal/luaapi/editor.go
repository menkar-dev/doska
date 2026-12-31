package luaapi

import "strings"

// Param of a function; Type is a class, or a function written fun(e: doska.Event).
type Param struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Item is a name the editor offers. Params is nil for what is not a function.
type Item struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Optional bool    `json:"optional,omitempty"`
	Doc      string  `json:"doc,omitempty"`
	Values   string  `json:"values,omitempty"`
	Params   []Param `json:"params,omitempty"`
	Tests    bool    `json:"tests,omitempty"` // only in files under tests/
	Old      bool    `json:"old,omitempty"`   // known and not offered
	Rules    bool    `json:"rules,omitempty"` // only in the other files
}

// Editor is this description as the editor on the board takes it: what is under each class, and the globals under "".
type Editor struct {
	Classes  map[string][]Item   `json:"classes"`
	Values   map[string][]string `json:"values"`
	Keywords []string            `json:"keywords"`
	Settings string              `json:"settings"` // the class whose fields are the settings of the manifest
	// SettingsType is how the type of a table of settings is written.
	SettingsType string `json:"settings_type"`
}

const (
	classDoska    = "doska"
	classSettings = "doska.settings"
)

// ForEditor puts the functions under the table they are called from.
func ForEditor() Editor {
	d := Editor{Classes: map[string][]Item{}, Values: ValueSets, Keywords: Keywords, Settings: classSettings, SettingsType: Settings.Type}
	for _, c := range All() {
		for _, f := range c.Fields {
			d.Classes[c.Name] = append(d.Classes[c.Name], Item{Name: f.Name, Type: f.Type, Optional: f.Optional, Doc: f.Doc, Values: f.Values})
		}
	}
	fn := func(class, name, doc, returns string, tests bool, params ...Param) {
		var args []string
		for _, p := range params {
			args = append(args, p.Name+": "+p.Type)
		}
		typ := "fun(" + strings.Join(args, ", ") + ")"
		if returns != "" {
			typ += ": " + returns
		}
		d.Classes[class] = append(d.Classes[class], Item{Name: name, Type: typ, Doc: doc, Params: params, Tests: tests})
	}
	table := func(class, name, typ, doc string) {
		for _, x := range d.Classes[class] {
			if x.Name == name {
				return
			}
		}
		d.Classes[class] = append(d.Classes[class], Item{Name: name, Type: typ, Doc: doc})
	}
	old := func(class, name string) {
		for i := range d.Classes[class] {
			if d.Classes[class][i].Name == name {
				d.Classes[class][i].Old = true
			}
		}
	}
	table("", classDoska, classDoska, "")
	table(classDoska, Settings.Name, classSettings, Settings.Doc)
	for _, p := range Points {
		if p.Table != "" {
			fn(classDoska, p.Register, p.Doc, "", false, Param{"name", "string"}, Param{"check", p.Table})
			continue
		}
		group, name, _ := strings.Cut(p.Register, ".")
		table(classDoska, group, classDoska+"."+group, "")
		fn(classDoska+"."+group, name, p.Doc, "", false, Param{"rule", "fun(e: " + p.Event + ")"})
		if p.Old != "" {
			old(classDoska, group)
			old(classDoska+"."+group, name)
		}
	}
	for _, a := range Answers {
		fn(classDoska, a.Name, a.Doc, "doska.Answer", false, Param{"text", "string"})
	}
	for _, h := range Helpers {
		fn(classDoska, h.Name, h.Doc, h.Returns, false, h.Params...)
	}
	for _, f := range Reads {
		fn(classDoska, f.Name, f.Doc, f.Returns, false, f.Params...)
	}
	for _, g := range Globals {
		fn("", g.Name, g.Doc, g.Returns, false, g.Params...)
		list := d.Classes[""]
		list[len(list)-1].Rules = true
	}
	for _, t := range TestFunctions {
		fn("", t.Name, t.Doc, "", true, t.Params...)
	}
	for _, full := range Library {
		at, name, ok := strings.Cut(full, ".")
		if !ok {
			at, name = "", full
		} else {
			table("", at, at, "")
		}
		d.Classes[at] = append(d.Classes[at], Item{Name: name})
	}
	return d
}

// TestFunctions are what a file under tests/ calls.
var TestFunctions = []struct {
	Name, Doc string
	Params    []Param
}{
	{"test", "One case of a test; only in files under tests/.", []Param{{"name", "string"}, {"case", "doska.Case"}}},
	{"board", "The made-up board of a test file; only in files under tests/, before the cases.", []Param{{"b", "doska.Board"}}},
}

var Keywords = strings.Fields("and break do else elseif end false for function goto if in local nil not or repeat return then true until while")

// Library is what of Lua a rule may use; a test holds it to the engine.
var Library = strings.Fields(`_VERSION assert error getmetatable ipairs next pairs pcall rawequal rawget rawlen rawset select
setmetatable tonumber tostring type xpcall
math.abs math.acos math.asin math.atan math.ceil math.cos math.deg math.exp math.floor math.fmod math.frexp math.huge
math.ldexp math.log math.max math.maxinteger math.min math.mininteger math.modf math.pi math.rad math.random
math.randomseed math.sin math.sqrt math.tan math.tointeger math.type math.ult
string.byte string.char string.find string.format string.gmatch string.gsub string.len string.lower string.match
string.pack string.packsize string.rep string.reverse string.sub string.unpack string.upper
table.concat table.create table.insert table.move table.pack table.remove table.sort table.unpack
utf8.char utf8.charpattern utf8.codepoint utf8.codes utf8.len utf8.offset`)
