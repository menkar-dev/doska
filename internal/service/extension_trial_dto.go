package service

// ExtensionTrialIn is a change to try: the issue goes from From, where it is now when empty, to To.
type ExtensionTrialIn struct {
	Files []ExtensionFileDTO `json:"files"`
	Issue string             `json:"issue"`
	From  string             `json:"from"`
	To    string             `json:"to"`
	New   bool               `json:"new"` // as if the issue were created in To
	Who   string             `json:"who"` // whose name the rule gets; the person who asks when empty
}

// ExtensionTrialDTO has either an answer or the problem that kept the rule from running.
type ExtensionTrialDTO struct {
	Answer  string  `json:"answer,omitempty"` // pass, warn, refuse or broken
	Text    string  `json:"text,omitempty"`
	Printed string  `json:"printed,omitempty"`
	MS      float64 `json:"ms"`
	// Read is all the rule was given, as it got it.
	Read map[string]any `json:"read,omitempty"`
	// Test is a file for tests/ with the names and texts replaced.
	Test        string               `json:"test,omitempty"`
	TestDiffers bool                 `json:"test_differs,omitempty"` // with them replaced the answer is another one
	Problem     *ExtensionProblemDTO `json:"problem,omitempty"`
}

// ExtensionAnswerDTO is one of the latest answers of a rule; without the issue where the reader does not see it.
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
