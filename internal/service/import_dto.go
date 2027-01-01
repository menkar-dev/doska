package service

type ImportTargetDTO struct {
	New        bool   `json:"new"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	WorkflowID int64  `json:"workflow_id"`
}

// An empty option is detected from the file.
type ImportOptionsDTO struct {
	Delimiter    string            `json:"delimiter"`
	Encoding     string            `json:"encoding"`
	Columns      []string          `json:"columns"` // null: suggest
	DateFormat   string            `json:"date_format"`
	TimeZone     string            `json:"time_zone"`
	Target       ImportTargetDTO   `json:"target"`
	KeepNumbers  bool              `json:"keep_numbers"`
	CreateLabels bool              `json:"create_labels"`
	Statuses     map[string]string `json:"statuses"`
	Types        map[string]string `json:"types"`
	Priorities   map[string]string `json:"priorities"`
	Estimates    map[string]string `json:"estimates"`
	People       map[string]string `json:"people"`
	TextFormat   string            `json:"text_format"` // "jira" or "plain"; empty: by the source
	LinkTypes    map[string]string `json:"link_types"`  // to "skip" or "relates_to"
	SprintLabel  bool              `json:"sprint_label"`
	Fingerprint  string            `json:"fingerprint"` // from the preview; required to import
}

type ImportColumnDTO struct {
	Name    string   `json:"name"`
	Field   string   `json:"field"`
	Samples []string `json:"samples"`
}

type ImportValueDTO struct {
	Value   string `json:"value"`
	Count   int    `json:"count"`
	Suggest string `json:"suggest"`
}

type ImportOptionDTO struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// An empty format with a non-zero total means a person has to choose.
type ImportDatesDTO struct {
	Format     string   `json:"format"`
	Candidates []string `json:"candidates"`
	Formats    []string `json:"formats"`
	Total      int      `json:"total"`
	Example    string   `json:"example"`
	ExampleAs  string   `json:"example_as"` // YYYY-MM-DD; empty when it cannot be read
}

type ImportAnalysisDTO struct {
	Source       string            `json:"source"`
	Issues       int               `json:"issues"`
	Delimiter    string            `json:"delimiter"`
	Encoding     string            `json:"encoding"`
	Columns      []ImportColumnDTO `json:"columns"`
	Fields       []string          `json:"fields"`
	Dates        ImportDatesDTO    `json:"dates"`
	Statuses     []ImportValueDTO  `json:"statuses"`
	Types        []ImportValueDTO  `json:"types"`
	Priorities   []ImportValueDTO  `json:"priorities"`
	Estimates    []ImportValueDTO  `json:"estimates"`
	People       []ImportValueDTO  `json:"people"`
	NewLabels    int               `json:"new_labels"`
	TextFormat   string            `json:"text_format"`
	LinkTypes    []ImportValueDTO  `json:"link_types"` // those that need a decision
	HasSprints   bool              `json:"has_sprints"`
	StatusList   []ImportOptionDTO `json:"status_options"`
	TypeList     []ImportOptionDTO `json:"type_options"`
	PointList    []ImportOptionDTO `json:"point_options"`
	PersonList   []ImportOptionDTO `json:"person_options"`
	FilePrefix   string            `json:"file_prefix"`
	PrefixTaken  bool              `json:"prefix_taken"`
	KeepPossible bool              `json:"keep_possible"`
	KeepWhy      string            `json:"keep_why"` // text of the reason
}

type ImportNoteRowDTO struct {
	Row    int    `json:"row"`
	Key    string `json:"key"`
	Detail string `json:"detail"`
}

type ImportNoteDTO struct {
	Kind  string             `json:"kind"`
	Title string             `json:"title"`
	Count int                `json:"count"`
	Rows  []ImportNoteRowDTO `json:"rows"`
}

type ImportSampleDTO struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
	Estimate *int   `json:"estimate"`
	Assignee string `json:"assignee"`
}

// Attachments stay in the source.
type ImportCountsDTO struct {
	Comments    int `json:"comments"`
	Links       int `json:"links"`
	Versions    int `json:"versions"`
	NewVersions int `json:"new_versions"`
	Attachments int `json:"attachments"`
}

type ImportPreviewDTO struct {
	ImportCountsDTO
	Create      int               `json:"create"`
	Skip        int               `json:"skip"`
	Fail        int               `json:"fail"`
	Warnings    int               `json:"warnings"`
	Notes       []ImportNoteDTO   `json:"notes"`
	Hints       []string          `json:"hints"` // about the whole import, not about a row
	First       []ImportSampleDTO `json:"first"`
	NewLabels   int               `json:"new_labels"`
	Fingerprint string            `json:"fingerprint"`
	List        string            `json:"list_csv"`
}

type ImportResultDTO struct {
	ImportCountsDTO
	Imported int             `json:"imported"`
	Skipped  int             `json:"skipped"`
	Failed   int             `json:"failed"`
	Project  string          `json:"project"`
	Notes    []ImportNoteDTO `json:"notes"`
	List     string          `json:"list_csv"`
}
