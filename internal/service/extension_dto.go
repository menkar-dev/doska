package service

import (
	"slices"

	"github.com/menkar-dev/doska/internal/extension"
	"github.com/menkar-dev/doska/internal/luaapi"
)

// ExtensionDTO is one installed extension as the lists show it.
type ExtensionDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
	// "on", "off" (by an administrator), "errors" (turned itself off) or "draft" (saved, never installed)
	State    string             `json:"state"`
	Projects []ExtensionUseDTO  `json:"projects"`
	Last     *ExtensionErrorDTO `json:"last_error,omitempty"`
	NeedsSettingsDTO
}

// NeedsSettingsDTO names where the rule stops until a required setting is filled in. Hidden counts the projects the
// person does not see.
type NeedsSettingsDTO struct {
	Needs  []ExtensionUseDTO `json:"needs_settings,omitempty"`
	Hidden int               `json:"needs_settings_hidden,omitempty"`
}

func (d NeedsSettingsDTO) Stops() bool { return len(d.Needs) > 0 || d.Hidden > 0 }

func (d NeedsSettingsDTO) NeedsIn(project string) bool {
	return slices.ContainsFunc(d.Needs, func(u ExtensionUseDTO) bool { return u.Project == project })
}

type ExtensionUseDTO struct {
	Project string `json:"project"`
	Name    string `json:"name"`
	Color   string `json:"color,omitempty"`
	Strict  bool   `json:"strict"`
}

type ExtensionErrorDTO struct {
	At    string `json:"at"`
	Issue string `json:"issue,omitempty"`
	Text  string `json:"text"`
}

type ExtensionVersionDTO struct {
	Seq         int64  `json:"seq"`
	Version     string `json:"version"`
	InstalledAt string `json:"installed_at"`
	InstalledBy string `json:"installed_by"`
	Current     bool   `json:"current"`
	// Newer: saved after the version in use.
	Newer bool `json:"newer,omitempty"`
}

type ExtensionFileDTO struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type ExtensionDetailDTO struct {
	ExtensionDTO
	Versions   []ExtensionVersionDTO `json:"versions"`
	Errors     []ExtensionErrorDTO   `json:"errors"`
	Answers    []ExtensionAnswerDTO  `json:"answers,omitempty"` // the latest, newest first
	Files      []ExtensionFileDTO    `json:"files"`
	Unreadable string                `json:"unreadable,omitempty"`
	// All: with the projects, the errors and the answers, which only a board administrator gets.
	All bool `json:"-"`
}

// ExtensionSourceDTO is one version as the editor opens it.
type ExtensionSourceDTO struct {
	Seq        int64              `json:"seq"`
	Version    string             `json:"version"`
	Files      []ExtensionFileDTO `json:"files"`
	Unreadable string             `json:"unreadable,omitempty"`
}

// ExtensionProblemDTO is why the files are not a package, and where; Line 0 when the place is not known.
type ExtensionProblemDTO struct {
	File   string `json:"file,omitempty"`
	Line   int    `json:"line,omitempty"`
	Column int    `json:"column,omitempty"` // counts bytes, from 1
	Text   string `json:"text"`
}

type ExtensionCaseDTO struct {
	File   string `json:"file"`
	Line   int    `json:"line"`
	Name   string `json:"name"`
	Passed bool   `json:"passed"`
	Want   string `json:"want"`
	Got    string `json:"got"`
	Text   string `json:"text,omitempty"` // of the answer, or why there was none
	// WantText is the part of the text the case asks for.
	WantText string `json:"want_text,omitempty"`
	Printed  string `json:"printed,omitempty"` // by print of the rule
}

// ExtensionTestsDTO has either cases or the problem that kept them from running.
type ExtensionTestsDTO struct {
	Cases   []ExtensionCaseDTO   `json:"cases"`
	Total   int                  `json:"total"` // more than len(Cases) when the run was stopped
	Passed  int                  `json:"passed"`
	Problem *ExtensionProblemDTO `json:"problem,omitempty"`
}

// ExtensionPreviewDTO is what a chosen file would install.
type ExtensionPreviewDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
	// Installed is the version in use now; "" for a new extension.
	Installed string `json:"installed,omitempty"`
	NeedsSettingsDTO
}

// ProjectExtensionDTO is a switch in the settings of a project.
type ProjectExtensionDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	State       string `json:"state"`
	On          bool   `json:"on"`
	Strict      bool   `json:"strict"`
	// Settings of the version in use.
	Settings []ProjectSettingDTO `json:"settings,omitempty"`
	// Rules of the version in use, in the language of the request.
	Rules []ProjectRuleDTO `json:"rules,omitempty"`
}

// ProjectRuleDTO is one rule in words. Name and Rule are empty for doska.rule.status.
type ProjectRuleDTO struct {
	Name string `json:"name,omitempty"`
	Rule string `json:"rule,omitempty"` // as refusals and warnings name it
	When string `json:"when"`
	Then string `json:"then"`
}

// ProjectSettingDTO is one setting as the project has it. Value is nil while the default holds.
type ProjectSettingDTO struct {
	Key      string   `json:"key"`
	Title    string   `json:"title"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Default  any      `json:"default,omitempty"`
	Value    any      `json:"value,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Missing: a required setting has no value, so the rule is not asked and counts as broken.
func (d ProjectExtensionDTO) Missing() bool {
	return slices.ContainsFunc(d.Settings, func(s ProjectSettingDTO) bool { return s.Required && s.Value == nil && s.Default == nil })
}

func (d ProjectSettingDTO) Checked() bool {
	b, ok := d.Value.(bool)
	if !ok {
		b, _ = d.Default.(bool)
	}
	return b
}

func (d ProjectSettingDTO) Shown() string        { return extension.Display(d.Value) }
func (d ProjectSettingDTO) DefaultShown() string { return extension.Display(d.Default) }

// ExtensionAPIDTO is what the editor completes.
type ExtensionAPIDTO struct {
	Version int `json:"version"`
	luaapi.Editor
	Statuses     []ExtensionStatusDTO `json:"statuses"`
	TestStatuses []ExtensionStatusDTO `json:"test_statuses"` // of the made-up board of a test
	Labels       []ExtensionLabelDTO  `json:"labels"`
}

type ExtensionStatusDTO struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Category string `json:"category"`
}

type ExtensionLabelDTO struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}
