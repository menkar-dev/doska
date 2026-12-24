package service

// ClaimInputDTO — взять свободное имя: роль обязательна, карточка и прежнее имя — по желанию.
type ClaimInputDTO struct {
	Role string `json:"role"`
	Card string `json:"card,omitempty"`
	Name string `json:"name,omitempty"`
}

// LeaseDTO — выданное имя и срок.
type LeaseDTO struct {
	Name  string `json:"name"`
	Role  string `json:"role"`
	Card  string `json:"card,omitempty"`
	Until string `json:"until"`
}

// AgentDTO — строка списка агентов для администратора. IdleDays — дней без активности, -1 — не было.
type AgentDTO struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Role      string   `json:"agent_role"`
	Admin     bool     `json:"admin"`
	Disabled  bool     `json:"disabled"`
	AliasOf   string   `json:"alias_of,omitempty"`
	Busy      bool     `json:"busy"`
	Card      string   `json:"card,omitempty"`
	Until     string   `json:"until,omitempty"`
	Seen      string   `json:"last_seen,omitempty"`
	IdleDays  int      `json:"idle_days"`
	Entries   int      `json:"entries"`
	OpenTasks int      `json:"open_tasks"`
	Tokens    int      `json:"tokens"`
	Projects  []string `json:"projects,omitempty"`
}

// CleanupInputDTO — merge (в Into) или delete выбранных; DryRun — предпросмотр.
type CleanupInputDTO struct {
	Action string  `json:"action"`
	IDs    []int64 `json:"ids"`
	Into   int64   `json:"into,omitempty"`
	DryRun bool    `json:"dry_run,omitempty"`
}

type CleanupDTO struct {
	Action string           `json:"action"`
	Into   string           `json:"into,omitempty"`
	DryRun bool             `json:"dry_run"`
	Items  []CleanupItemDTO `json:"items"`
}

type CleanupItemDTO struct {
	ID        int64    `json:"id"`
	Name      string   `json:"name"`
	Entries   int      `json:"entries"`
	OpenTasks int      `json:"open_tasks"`
	Tokens    int      `json:"tokens"`
	Groups    int      `json:"groups"`
	Projects  []string `json:"projects"`
	Aliases   []string `json:"aliases"`
	Blocked   []string `json:"blocked"`
}
