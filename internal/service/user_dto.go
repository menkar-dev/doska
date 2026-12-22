package service

import "github.com/menkar-dev/doska/internal/issue"

// JSON-форма DTO — контракт API, её стерегут эталоны. Хэша пароля и вообще секретов в DTO нет.

// UserDTO — пользователь наружу.
type UserDTO struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	Author      string `json:"author"`
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Role        string `json:"role"`
	Disabled    bool   `json:"disabled"`
	HasPassword bool   `json:"has_password"`
	CreatedAt   string `json:"created_at"`
}

func userDTO(u *issue.User) *UserDTO {
	if u == nil {
		return nil
	}
	return &UserDTO{ID: u.ID, Username: u.Username, Author: u.Author, Kind: u.Kind, Name: u.Name, Role: u.Role, Disabled: u.Disabled,
		HasPassword: u.HasPassword, CreatedAt: u.CreatedAt}
}

// Login — имя, по которому запись узнают люди: у агента логин служебный, вместо него — подпись.
func (u *UserDTO) Login() string {
	if u.Kind == KindAgent {
		return u.Author
	}
	return u.Username
}

func userDTOs(us []*issue.User) []*UserDTO {
	var out []*UserDTO
	for _, u := range us {
		out = append(out, userDTO(u))
	}
	return out
}

// MemberDTO — участник проекта наружу.
type MemberDTO struct {
	Project  string `json:"project"`
	UserID   int64  `json:"user_id"`
	Username string `json:"username"`
	Name     string `json:"name"`
	Role     string `json:"role"`
}

func memberDTOs(ms []*issue.Member) []*MemberDTO {
	var out []*MemberDTO
	for _, m := range ms {
		out = append(out, &MemberDTO{Project: m.Project, UserID: m.UserID, Username: m.Username, Name: m.Name, Role: m.Role})
	}
	return out
}

// UserInputDTO — вход создания пользователя; пароль только на вход (JSON-тегов нет: адаптер заполняет сам).
type UserInputDTO struct {
	Username string
	Name     string
	Password string
	Role     string
}

func (in UserInputDTO) model() issue.UserInput {
	return issue.UserInput{Username: in.Username, Name: in.Name, Password: in.Password, Role: in.Role}
}

// UserPatchDTO — вход правки пользователя; nil-поля не трогаются.
type UserPatchDTO struct {
	Name     *string
	Role     *string
	Disabled *bool
}

func (p UserPatchDTO) model() issue.UserPatch {
	return issue.UserPatch{Name: p.Name, Role: p.Role, Disabled: p.Disabled}
}
