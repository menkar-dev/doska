package service

type SecondStepDTO struct {
	HasKey      bool
	HasPassword bool
	On          bool
	CodesLeft   int
	// required of this person
	Required bool
}

type EnrollmentDTO struct {
	Secret string
	URI    string
}
