package service

type SecondStepDTO struct {
	HasKey      bool
	HasPassword bool
	On          bool
	CodesLeft   int
	// required of this person
	Required bool
	// the board offers it, or this person has it on
	Shown bool
}

type SecondStepsDTO struct {
	Shown bool
	// who has it on
	On       map[int64]bool
	Required bool
	// some of those cannot be checked with the server key
	KeyMissing, KeyChanged bool
}

type EnrollmentDTO struct {
	Secret string
	URI    string
}
