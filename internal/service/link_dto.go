package service

// LinkInputDTO — вход связи «from <Type> to»: номер второй задачи уже разобран из ссылки адаптером.
type LinkInputDTO struct {
	Type   string
	To     int64
	Author string
}
