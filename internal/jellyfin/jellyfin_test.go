package jellyfin

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// call is a request the fake server got.
type call struct {
	Method, Path, Auth, Type string
	Body                     string
}

type fakeServer struct {
	mu    sync.Mutex
	calls []call
}

func (f *fakeServer) got() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

// newFake records every request, and answers with handler.
func newFake(t *testing.T, handler http.HandlerFunc) (*fakeServer, *Client) {
	f := &fakeServer{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.calls = append(f.calls, call{r.Method, r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("Content-Type"), string(body)})
		f.mu.Unlock()
		handler(w, r)
	}))
	t.Cleanup(srv.Close)
	return f, New(srv.URL + "/")
}

const aliceJSON = `{"User":{"Id":"aaaa","Name":"alice","Policy":{"IsAdministrator":true}},"AccessToken":"tok"}`

func TestNewTrimsSlash(t *testing.T) {
	c := New("http://jf:8096//")
	if c.Base != "http://jf:8096" || c.HTTP.Timeout != 15*time.Second {
		t.Errorf("client %+v, timeout %v", c, c.HTTP.Timeout)
	}
}

func TestSignIn(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/Users/AuthenticateByName" {
			w.Write([]byte(aliceJSON))
		}
	})
	u, err := c.SignIn("alice", "p\"w")
	if err != nil || u != (User{ID: "aaaa", Name: "alice", Admin: true, Token: "tok"}) {
		t.Fatalf("SignIn = %+v, %v", u, err)
	}
	// The session it opened is left open: the caller keeps or ends it.
	calls := f.got()
	if len(calls) != 1 {
		t.Fatalf("calls %+v", calls)
	}
	in := calls[0]
	var body map[string]string
	json.Unmarshal([]byte(in.Body), &body)
	if in.Method != "POST" || in.Type != "application/json" || body["Username"] != "alice" || body["Pw"] != "p\"w" {
		t.Errorf("sign-in call %+v", in)
	}
	for _, want := range []string{`MediaBrowser `, `Client="unified"`, `Device="unified"`, `DeviceId="unified-requests"`} {
		if !strings.Contains(in.Auth, want) {
			t.Errorf("header %q lacks %s", in.Auth, want)
		}
	}
	if strings.Contains(in.Auth, "Token=") {
		t.Errorf("sign-in sent a token: %q", in.Auth)
	}
}

func TestSignInNotAdmin(t *testing.T) {
	_, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"User":{"Id":"b","Name":"bob","Policy":{"IsAdministrator":false}},"AccessToken":""}`))
	})
	u, err := c.SignIn("bob", "x")
	if err != nil || u != (User{ID: "b", Name: "bob"}) {
		t.Errorf("SignIn = %+v, %v", u, err)
	}
}

// SignOut ends a session with its own token.
func TestSignOut(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {})
	if err := c.SignOut("tok"); err != nil {
		t.Fatal(err)
	}
	out := f.got()[0]
	if out.Method != "POST" || out.Path != "/Sessions/Logout" || !strings.HasSuffix(out.Auth, `Token="tok"`) {
		t.Errorf("logout call %+v", out)
	}
}

func TestErrors(t *testing.T) {
	for _, c := range []struct {
		status int
		denied bool
	}{
		{http.StatusUnauthorized, true},
		{http.StatusForbidden, true},
		{http.StatusBadRequest, false},
		{http.StatusNotFound, false},
		{http.StatusInternalServerError, false},
	} {
		_, cl := newFake(t, func(w http.ResponseWriter, r *http.Request) { http.Error(w, "no", c.status) })
		_, err := cl.SignIn("a", "b")
		if errors.Is(err, ErrDenied) != c.denied || err == nil {
			t.Errorf("status %d: %v, want denied %v", c.status, err, c.denied)
		}
		if !c.denied && !strings.Contains(err.Error(), "/Users/AuthenticateByName") {
			t.Errorf("status %d: %q does not say where", c.status, err)
		}
		_, err = cl.QuickConnectUser("s")
		if errors.Is(err, ErrDenied) != c.denied || err == nil {
			t.Errorf("quick connect, status %d: %v, want denied %v", c.status, err, c.denied)
		}
	}
}

func TestBodyNotJSON(t *testing.T) {
	_, c := newFake(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>login</html>")) })
	if _, err := c.SignIn("a", "b"); err == nil {
		t.Error("SignIn took HTML")
	}
	if _, _, err := c.QuickConnect(); err == nil {
		t.Error("QuickConnect took HTML")
	}
	if _, _, err := c.ServerInfo("k"); err == nil {
		t.Error("ServerInfo took HTML")
	}
	if _, err := c.Libraries("k"); err == nil {
		t.Error("Libraries took HTML")
	}
}

func TestUnreachable(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	c := New(srv.URL)
	srv.Close()
	if _, err := c.SignIn("a", "b"); err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("closed server: %v", err)
	}
}

func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	defer close(release)
	c := New(srv.URL)
	c.HTTP.Timeout = 50 * time.Millisecond
	if _, err := c.SignIn("a", "b"); err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("a server that never answers: %v", err)
	}
}

func TestQuickConnect(t *testing.T) {
	approved := false
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/QuickConnect/Initiate":
			w.Write([]byte(`{"Code":"123456","Secret":"s3cret"}`))
		case "/QuickConnect/Connect":
			if r.URL.Query().Get("Secret") != "s3cret" {
				http.Error(w, "", http.StatusNotFound)
				return
			}
			fmt.Fprintf(w, `{"Authenticated":%v}`, approved)
		case "/Users/AuthenticateWithQuickConnect":
			// Newer Jellyfin: a code not approved yet is not found.
			if !approved {
				http.Error(w, "", http.StatusNotFound)
				return
			}
			w.Write([]byte(aliceJSON))
		}
	})
	code, secret, err := c.QuickConnect()
	if err != nil || code != "123456" || secret != "s3cret" {
		t.Fatalf("QuickConnect = %q, %q, %v", code, secret, err)
	}
	if first := f.got()[0]; first.Method != "POST" || first.Path != "/QuickConnect/Initiate" || strings.Contains(first.Auth, "Token=") {
		t.Errorf("initiate call %+v", first)
	}

	// Not approved yet; a code Jellyfin no longer knows is not found, and
	// the secret is in neither error.
	if _, err := c.QuickConnectUser(secret); !errors.Is(err, ErrDenied) {
		t.Errorf("before approval: %v", err)
	}
	if _, err := c.QuickConnectUser("gone"); !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "gone") {
		t.Errorf("unknown code: %v", err)
	}
	approved = true
	u, err := c.QuickConnectUser(secret)
	if err != nil || u != (User{ID: "aaaa", Name: "alice", Admin: true, Token: "tok"}) {
		t.Fatalf("QuickConnectUser = %+v, %v", u, err)
	}
	var body map[string]string
	var logouts int
	for _, cl := range f.got() {
		if cl.Path == "/Users/AuthenticateWithQuickConnect" {
			json.Unmarshal([]byte(cl.Body), &body)
		}
		if cl.Path == "/Sessions/Logout" {
			logouts++
		}
	}
	if body["Secret"] != "s3cret" || logouts != 0 {
		t.Errorf("secret %q, %d logouts", body["Secret"], logouts)
	}
}

func TestServerInfo(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.Header.Get("Authorization"), `Token="good"`) {
			http.Error(w, "", http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"ServerName":"home","Version":"10.10.3"}`))
	})
	name, version, err := c.ServerInfo("good")
	if err != nil || name != "home" || version != "10.10.3" {
		t.Errorf("ServerInfo = %q, %q, %v", name, version, err)
	}
	if got := f.got()[0]; got.Method != "GET" || got.Path != "/System/Info" || got.Body != "" {
		t.Errorf("call %+v", got)
	}
	if _, _, err := c.ServerInfo("bad"); !errors.Is(err, ErrDenied) {
		t.Errorf("bad key: %v", err)
	}
}

func TestLibraries(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[
			{"Name":"Movies","CollectionType":"movies","Locations":["/data/movies"]},
			{"Name":"Mixed","Locations":["/data/a","/data/b"]}
		]`))
	})
	libs, err := c.Libraries("key")
	if err != nil || len(libs) != 2 || libs[0].CollectionType != "movies" || libs[1].CollectionType != "" || len(libs[1].Locations) != 2 {
		t.Errorf("Libraries = %+v, %v", libs, err)
	}
	got := f.got()[0]
	if got.Method != "GET" || got.Path != "/Library/VirtualFolders" || !strings.HasSuffix(got.Auth, `Token="key"`) {
		t.Errorf("call %+v", got)
	}
}

func TestMediaUpdated(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if err := c.MediaUpdated("key", []string{"/data/movies/A (1999)", `D:\tv\Show\Season 1`}); err != nil {
		t.Fatal(err)
	}
	got := f.got()[0]
	if got.Method != "POST" || got.Path != "/Library/Media/Updated" || got.Type != "application/json" || !strings.HasSuffix(got.Auth, `Token="key"`) {
		t.Errorf("call %+v", got)
	}
	var body struct {
		Updates []struct{ Path, UpdateType string }
	}
	if err := json.Unmarshal([]byte(got.Body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Updates) != 2 || body.Updates[0].Path != "/data/movies/A (1999)" || body.Updates[1].Path != `D:\tv\Show\Season 1` ||
		body.Updates[0].UpdateType != "Modified" || body.Updates[1].UpdateType != "Modified" {
		t.Errorf("body %s", got.Body)
	}
}

func TestRefreshLibrary(t *testing.T) {
	f, c := newFake(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	if err := c.RefreshLibrary("key"); err != nil {
		t.Fatal(err)
	}
	got := f.got()[0]
	if got.Method != "POST" || got.Path != "/Library/Refresh" || !strings.HasSuffix(got.Auth, `Token="key"`) {
		t.Errorf("call %+v", got)
	}
}

// Updates and refreshes read no answer, so a body that is not JSON is fine,
// but a refused key is not.
func TestUpdatesErrors(t *testing.T) {
	status := http.StatusOK
	_, c := newFake(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		w.Write([]byte("not json"))
	})
	if err := c.RefreshLibrary("k"); err != nil {
		t.Errorf("a plain answer: %v", err)
	}
	status = http.StatusForbidden
	if err := c.MediaUpdated("k", []string{"/x"}); !errors.Is(err, ErrDenied) {
		t.Errorf("403: %v", err)
	}
	if err := c.RefreshLibrary("k"); !errors.Is(err, ErrDenied) {
		t.Errorf("403: %v", err)
	}
	status = http.StatusInternalServerError
	if err := c.RefreshLibrary("k"); err == nil || errors.Is(err, ErrDenied) {
		t.Errorf("500: %v", err)
	}
}
