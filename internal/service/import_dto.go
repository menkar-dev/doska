package service

// Формы импорта наружу.

// ImportTargetDTO — куда импортировать: новый проект или существующий (тогда важен только key).
type ImportTargetDTO struct {
	New        bool   `json:"new"`
	Key        string `json:"key"`
	Name       string `json:"name"`
	Prefix     string `json:"prefix"`
	WorkflowID int64  `json:"workflow_id"`
}

// ImportOptionsDTO — решения человека; пустое определяется по файлу.
type ImportOptionsDTO struct {
	Delimiter    string            `json:"delimiter"`
	Encoding     string            `json:"encoding"`
	Columns      []string          `json:"columns"` // поле каждой колонки; null — предложить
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
	TextFormat   string            `json:"text_format"` // "jira" или "plain"; пусто — по источнику
	LinkTypes    map[string]string `json:"link_types"`  // прочий тип связи → "skip" или "relates_to"
	SprintLabel  bool              `json:"sprint_label"`
	Fingerprint  string            `json:"fingerprint"` // из предпросмотра; нужен импорту
}

// ImportColumnDTO — колонка файла и что в неё отображено.
type ImportColumnDTO struct {
	Name    string   `json:"name"`
	Field   string   `json:"field"`
	Samples []string `json:"samples"`
}

// ImportValueDTO — значение файла, сколько раз встретилось и что предложено.
type ImportValueDTO struct {
	Value   string `json:"value"`
	Count   int    `json:"count"`
	Suggest string `json:"suggest"`
}

// ImportOptionDTO — вариант списка выбора.
type ImportOptionDTO struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

// ImportDatesDTO — разбор дат: пустой format при непустом total значит, что выбрать должен человек.
type ImportDatesDTO struct {
	Format     string   `json:"format"`
	Candidates []string `json:"candidates"`
	Formats    []string `json:"formats"`
	Total      int      `json:"total"`
	Example    string   `json:"example"`
	ExampleAs  string   `json:"example_as"` // ГГГГ-ММ-ДД; пусто — не читается
}

// ImportAnalysisDTO — что узнано в файле: шаги «Файл» и «Соответствие».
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
	LinkTypes    []ImportValueDTO  `json:"link_types"` // типы связей, для которых нужно решение
	HasSprints   bool              `json:"has_sprints"`
	StatusList   []ImportOptionDTO `json:"status_options"`
	TypeList     []ImportOptionDTO `json:"type_options"`
	PointList    []ImportOptionDTO `json:"point_options"`
	PersonList   []ImportOptionDTO `json:"person_options"`
	FilePrefix   string            `json:"file_prefix"`
	PrefixTaken  bool              `json:"prefix_taken"`
	KeepPossible bool              `json:"keep_possible"`
	KeepWhy      string            `json:"keep_why"` // текст причины
}

// ImportNoteRowDTO — запись файла в группе предупреждений.
type ImportNoteRowDTO struct {
	Row    int    `json:"row"`
	Key    string `json:"key"`
	Detail string `json:"detail"`
}

// ImportNoteDTO — предупреждения одного вида.
type ImportNoteDTO struct {
	Kind  string             `json:"kind"`
	Title string             `json:"title"`
	Count int                `json:"count"`
	Rows  []ImportNoteRowDTO `json:"rows"`
}

// ImportSampleDTO — одна из первых задач предпросмотра.
type ImportSampleDTO struct {
	Key      string `json:"key"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Priority string `json:"priority"`
	Estimate *int   `json:"estimate"`
	Assignee string `json:"assignee"`
}

// ImportCountsDTO — что переносится вместе с задачами; вложения остаются в источнике.
type ImportCountsDTO struct {
	Comments    int `json:"comments"`
	Links       int `json:"links"`
	Versions    int `json:"versions"`
	NewVersions int `json:"new_versions"`
	Attachments int `json:"attachments"`
}

// ImportPreviewDTO — что сделает импорт; ничего ещё не записано.
type ImportPreviewDTO struct {
	ImportCountsDTO
	Create      int               `json:"create"`
	Skip        int               `json:"skip"`
	Fail        int               `json:"fail"`
	Warnings    int               `json:"warnings"`
	Notes       []ImportNoteDTO   `json:"notes"`
	Hints       []string          `json:"hints"` // про весь импорт, а не про строку
	First       []ImportSampleDTO `json:"first"`
	NewLabels   int               `json:"new_labels"`
	Fingerprint string            `json:"fingerprint"`
	List        string            `json:"list_csv"`
}

// ImportResultDTO — что импорт сделал.
type ImportResultDTO struct {
	ImportCountsDTO
	Imported int             `json:"imported"`
	Skipped  int             `json:"skipped"`
	Failed   int             `json:"failed"`
	Project  string          `json:"project"`
	Notes    []ImportNoteDTO `json:"notes"`
	List     string          `json:"list_csv"`
}
