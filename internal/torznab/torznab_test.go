package torznab

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"unified/internal/config"
)

func TestTimeoutPerIndexer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(1500 * time.Millisecond) // as FlareSolverr solving a challenge
		w.Write([]byte(`<rss><channel><item><title>Film.2020.1080p.WEB-DL-GRP</title><link>magnet:?xt=urn:btih:` + strings.Repeat("a", 40) + `</link></item></channel></rss>`))
	}))
	defer srv.Close()

	slow := config.Indexer{Name: "slow", URL: srv.URL, TimeoutSeconds: 1}
	if _, err := Search(context.Background(), slow, "film", Movies); err == nil || !strings.Contains(err.Error(), "no answer within 1s") {
		t.Errorf("past its timeout: %v", err)
	}
	patient := config.Indexer{Name: "patient", URL: srv.URL, TimeoutSeconds: 5}
	if rels, err := Search(context.Background(), patient, "film", Movies); err != nil || len(rels) != 1 {
		t.Errorf("within its timeout: %v %v", rels, err)
	}
	if (config.Indexer{}).Timeout() != config.DefaultIndexerTimeout {
		t.Error("no timeout set is not the default")
	}
}
