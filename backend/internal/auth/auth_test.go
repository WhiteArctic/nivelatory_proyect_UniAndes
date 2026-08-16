package auth

import (
	"github.com/google/uuid"
	"testing"
)

func TestPasswordHashAndVerify(t *testing.T) {
	encoded, err := HashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !VerifyPassword(encoded, "correct horse battery staple") {
		t.Fatal("correct password should verify")
	}
	if VerifyPassword(encoded, "wrong password") {
		t.Fatal("wrong password should not verify")
	}
}
func TestJWTRejectsWrongSecret(t *testing.T) {
	id := uuid.New()
	token, err := NewToken(id, "01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := ParseToken(token, "abcdefghijklmnopqrstuvwxyz123456")
	if err == nil || parsed != uuid.Nil {
		t.Fatal("a token signed with another secret must be rejected")
	}
}
