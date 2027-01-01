package service

// From is where the issue is now when empty.
type ExtensionTrialIn struct {
	Files []ExtensionFileDTO `json:"files"`
	Issue string             `json:"issue"`
	From  string             `json:"from"`
	To    string             `json:"to"`
	New   bool               `json:"new"` // as if the issue were created in To
	Who   string             `json:"who"` // the name the rule sees; empty means the caller
}

// Holds either an answer or the problem that kept the rule from running.
type ExtensionTrialDTO struct {
	Answer  string  `json:"answer,omitempty"` // pass, warn, refuse or broken
	Text    string  `json:"text,omitempty"`
	Printed string  `json:"printed,omitempty"`
	MS      float64 `json:"ms"`
	// everything the rule was given, as it got it
	Read map[string]any `json:"read,omitempty"`
	// a file for tests/ with names and texts replaced
	Test        string               `json:"test,omitempty"`
	TestDiffers bool                 `json:"test_differs,omitempty"` // the answer differs with them replaced
	Problem     *ExtensionProblemDTO `json:"problem,omitempty"`
}

// An answer carries no issue when the reader does not see it.
type ExtensionAnswerDTO struct {
	At        string  `json:"at"`
	Who       string  `json:"who,omitempty"`
	Issue     string  `json:"issue,omitempty"`
	From      string  `json:"from,omitempty"`
	To        string  `json:"to,omitempty"`
	FromLabel string  `json:"-"`
	ToLabel   string  `json:"-"`
	Answer    string  `json:"answer"`
	MS        float64 `json:"ms"`
}
