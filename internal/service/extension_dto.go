package service

// ExtensionDTO is one installed extension as the lists show it.
type ExtensionDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Author      string `json:"author"`
	Description string `json:"description"`
	// "on", "off" (by an administrator) or "errors" (turned itself off)
	State    string             `json:"state"`
	Projects []ExtensionUseDTO  `json:"projects"`
	Last     *ExtensionErrorDTO `json:"last_error,omitempty"`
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
}

type ExtensionFileDTO struct {
	Name string `json:"name"`
	Text string `json:"text"`
}

type ExtensionDetailDTO struct {
	ExtensionDTO
	Versions   []ExtensionVersionDTO `json:"versions"`
	Errors     []ExtensionErrorDTO   `json:"errors"`
	Files      []ExtensionFileDTO    `json:"files"`
	Unreadable string                `json:"unreadable,omitempty"`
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
}

// ProjectExtensionDTO is a switch in the settings of a project.
type ProjectExtensionDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	State       string `json:"state"`
	On          bool   `json:"on"`
	Strict      bool   `json:"strict"`
}
