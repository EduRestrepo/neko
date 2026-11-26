package object

import (
	"crypto/subtle"

	"github.com/m1k1o/neko/server/pkg/types"
)

type memberEntry struct {
	password string
	profile  types.MemberProfile
}

func (m *memberEntry) CheckPassword(password string) bool {
	return subtle.ConstantTimeCompare([]byte(m.password), []byte(password)) == 1
}

type User struct {
	Username string
	Password string
	Profile  types.MemberProfile
}

type Config struct {
	Users []User
}
