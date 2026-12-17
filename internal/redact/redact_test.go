package redact

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestURL(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// Prowlarr's download link: the key goes, the link to the release stays.
		{"http://prowlarr:9696/4/download?apikey=70efc2e8&link=bmNFT2xV&file=Seven+Pounds",
			"http://prowlarr:9696/4/download?apikey=REDACTED&link=bmNFT2xV&file=Seven+Pounds"},
		{"https://tracker.example/download.php?id=12&passkey=abc123", "https://tracker.example/download.php?id=12&passkey=REDACTED"},
		{"https://api.example/x?API_KEY=k&q=dune", "https://api.example/x?API_KEY=REDACTED&q=dune"},
		{"https://user:hunter2@example.com/feed?x=1", "https://REDACTED@example.com/feed?x=1"},
		{"http://prowlarr:9696/api?t=search&q=dune", "http://prowlarr:9696/api?t=search&q=dune"},
		{"magnet:?xt=urn:btih:abc&dn=Dune", "magnet:?xt=urn:btih:abc&dn=Dune"},
		{"not a url %zz", "not a url %zz"},
	} {
		if got := URL(c.in); got != c.want {
			t.Errorf("URL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// The errors Go's HTTP client really gives, wrapped as callers wrap them.
func TestErrFromTheHTTPClient(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:1/4/download?apikey=70efc2e8&link=bmNF", nil)
	_, err := http.DefaultClient.Do(req)
	if err == nil {
		t.Fatal("expected the request to fail")
	}
	msg := fmt.Errorf("fetching torrent: %w", Err(err)).Error()
	if strings.Contains(msg, "70efc2e8") || !strings.Contains(msg, "apikey=REDACTED&link=bmNF") {
		t.Errorf("message = %q", msg)
	}

	req, _ = http.NewRequestWithContext(ctx, "POST", "http://127.0.0.1:1/api/webhook/s3cret-id", nil)
	_, err = http.DefaultClient.Do(req)
	msg = Whole(err).Error()
	if strings.Contains(msg, "s3cret-id") || !strings.Contains(msg, "http://127.0.0.1:1/…") {
		t.Errorf("message = %q", msg)
	}
}

func TestErrLeavesOtherErrorsAlone(t *testing.T) {
	err := errors.New("apikey=abc")
	if Err(err) != err || Whole(err) != err {
		t.Error("an error that is not the HTTP client's must come back as it was")
	}
	if Err(nil) != nil {
		t.Error("nil must stay nil")
	}
}
