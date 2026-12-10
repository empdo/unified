package password

import (
	"strings"
	"testing"
)

func TestHashAndCheck(t *testing.T) {
	h, err := Hash("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(h, "$argon2id$v=19$m=65536,t=3,p=4$") || strings.Contains(h, "horse") {
		t.Errorf("hash %q", h)
	}
	if !Check(h, "correct horse battery staple") {
		t.Error("the right password does not match")
	}
	for _, wrong := range []string{"", "correct horse battery stapl", "Correct horse battery staple"} {
		if Check(h, wrong) {
			t.Errorf("%q matches", wrong)
		}
	}
	// The same password hashes differently each time, by its salt.
	if h2, _ := Hash("correct horse battery staple"); h2 == h {
		t.Error("two hashes of a password are the same")
	}
	for _, bad := range []string{"", "plain", "$argon2i$v=19$m=65536,t=3,p=4$c2FsdA$a2V5", "$argon2id$v=19$m=65536,t=0,p=4$c2FsdA$a2V5", "$argon2id$v=19$m=65536,t=3,p=4$!!$a2V5"} {
		if Check(bad, "") {
			t.Errorf("unreadable hash %q matches", bad)
		}
	}
}
