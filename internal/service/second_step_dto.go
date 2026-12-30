package service

type SecondStepDTO struct {
	HasKey      bool
	HasPassword bool
	On          bool
	CodesLeft   int
	// required of this person
	Required bool
}

type SecondStepsDTO struct {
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
