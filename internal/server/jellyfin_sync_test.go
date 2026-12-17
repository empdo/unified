package server

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"unified/internal/config"
	"unified/internal/jellysync"
	"unified/internal/jellysync/jellysynctest"
	"unified/internal/subtitles"
	"unified/internal/subtitles/subtitlestest"
)

// A saved subtitle reaches Jellyfin, which is what joining the finder and
// the Jellyfin updates in wireServices is for.
func TestJellyfinToldOfSubtitles(t *testing.T) {
	subtitlestest.NewSites(t)
	s, h, it := newSubtitleServer(t)
	jf, url := jellysynctest.New(t)
	s.conf.Update(func(c *config.Settings) error {
		c.JellyfinURL, c.JellyfinAPIKey = url, "jfkey"
		return nil
	})
	m, _ := s.st.Media(it.MediaID)

	// A saved subtitle: Jellyfin scans the movie's folder, as it sees it.
	if _, err := s.subs.Fetch(context.Background(), m, it, subtitles.Result{Provider: "OpenSubtitles", ID: "11", Language: "sv"}); err != nil {
		t.Fatal(err)
	}
	jf.Wait(t)
	jf.Mu.Lock()
	got := slices.Clone(jf.Updated)
	jf.Mu.Unlock()
	if !slices.Equal(got, []string{"/data/movies/The Matrix (1999)"}) {
		t.Errorf("updated %v", got)
	}

	// The settings page's check.
	var check jellysync.CheckResult
	json.Unmarshal(do(h, "POST", "/api/jellyfin/test", `{"url":"`+url+`","apiKey":"jfkey"}`, "").Body.Bytes(), &check)
	if !check.OK || check.Server != "home" || check.Movies != "/data/movies" || check.TV != "" {
		t.Errorf("check %+v", check)
	}
	json.Unmarshal(do(h, "POST", "/api/jellyfin/test", `{"url":"`+url+`","apiKey":"wrong"}`, "").Body.Bytes(), &check)
	if check.OK || !strings.Contains(check.Error, "API key") {
		t.Errorf("wrong key: %+v", check)
	}
}
