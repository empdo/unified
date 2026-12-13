package server

import (
	"strconv"
	"testing"
)

// Seerr's apps read people's request quotas; unified limits space instead,
// so there is never a limit to show. Only admins may ask about others.
func TestSeerrQuotaUnlimited(t *testing.T) {
	s, h := newSeerrServer(t)
	bob, alice := signIn(t, h, false), signIn(t, h, true)
	id := strconv.FormatInt(sessionUser(t, s, bob).ID, 10)
	var q map[string]quota
	bob.json("GET", "/api/v1/user/"+id+"/quota", "", 200, &q)
	if q["movie"] != (quota{}) || q["tv"] != (quota{}) {
		t.Errorf("quota: %+v", q)
	}
	bob.json("GET", "/api/v1/user/"+strconv.FormatInt(sessionUser(t, s, alice).ID, 10)+"/quota", "", 403, nil)
	alice.json("GET", "/api/v1/user/"+id+"/quota", "", 200, nil)
	alice.json("GET", "/api/v1/user/999/quota", "", 404, nil)

	// However many they ask for.
	for _, body := range []string{`{"mediaType":"movie","mediaId":603}`, `{"mediaType":"tv","mediaId":100,"seasons":"all"}`} {
		bob.json("POST", "/api/v1/request", body, 201, nil)
	}
}
