package luaapi

import (
	"fmt"
	"strings"
)

// Stub is doska.lua: the interface for the Lua language server. It is never loaded by the board.
func Stub() string {
	var b strings.Builder
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\n", a...) }
	line("---@meta")
	line("-- The script interface of Doska extensions, API %d (a trial one until Doska 1.0).", Version)
	line("-- Written by `doska ext new` for the editor; it is not a part of the package.")
	for _, c := range All() {
		line("")
		line("---%s", c.Doc)
		line("---@class (exact) %s", c.Name)
		for _, f := range c.Fields {
			name := f.Name
			if f.Optional {
				name += "?"
			}
			line("%s", strings.TrimRight(fmt.Sprintf("---@field %s %s %s", name, f.Type, f.Doc), " "))
		}
	}
	line("")
	line("---The verdict made by doska.warn or doska.refuse.")
	line("---@class doska.Answer")
	line("")
	line("doska = {}")
	line("doska.rule = {}")
	line("")
	line("---%s", Settings.Doc)
	line("---@type %s", Settings.Type)
	line("doska.%s = {}", Settings.Name)
	for _, p := range Points {
		line("")
		line("---%s", p.Doc)
		if p.Table != "" {
			line("---@param name string")
			line("---@return fun(check: %s)", p.Table)
			line("function doska.%s(name) end", p.Register)
			continue
		}
		if p.Old != "" {
			line("---@deprecated Use doska.%s.", p.Old)
		}
		line("---@param rule fun(e: %s): doska.Answer?", p.Event)
		line("function doska.%s(rule) end", p.Register)
	}
	for _, a := range Answers {
		line("")
		line("---%s", a.Doc)
		line("---@param text string")
		line("---@return doska.Answer")
		line("function doska.%s(text) end", a.Name)
	}
	function := func(prefix string, f Function) {
		if f.Known {
			return
		}
		line("")
		line("---%s", f.Doc)
		if f.Generic != "" {
			line("---@generic %s", f.Generic)
		}
		var names []string
		for _, p := range f.Params {
			line("---@param %s %s", p.Name, p.Type)
			names = append(names, strings.TrimSuffix(p.Name, "?"))
		}
		if f.Returns != "" {
			line("---@return %s", f.Returns)
		}
		line("function %s%s(%s) end", prefix, f.Name, strings.Join(names, ", "))
	}
	for _, h := range Helpers {
		function("doska.", h)
	}
	stubReads(line)
	for _, g := range Globals {
		function("", g)
	}
	for _, t := range TestFunctions {
		line("")
		line("---%s", t.Doc)
		var names []string
		for _, p := range t.Params {
			line("---@param %s %s", p.Name, p.Type)
			names = append(names, p.Name)
		}
		line("function %s(%s) end", t.Name, strings.Join(names, ", "))
	}
	return b.String()
}
