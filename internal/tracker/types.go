package tracker

// User is a person using the tracker.
type User struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	Name         string `json:"name"`
	IsAdmin      bool   `json:"is_admin"`
	PasswordHash string `json:"-"`
}

// UserPatch carries optional user fields; nil leaves the field unchanged.
type UserPatch struct {
	Name    *string
	Email   *string
	IsAdmin *bool
}

// Project groups tasks.
type Project struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
}
