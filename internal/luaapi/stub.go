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
	line("")
	line("---One case of a test; only in files under tests/.")
	line("---@param name string")
	line("---@param case doska.Case")
	line("function test(name, case) end")
	line("")
	line("---The made-up board of a test file; only in files under tests/, before the cases.")
	line("---@param b doska.Board")
	line("function board(b) end")
	return b.String()
}
