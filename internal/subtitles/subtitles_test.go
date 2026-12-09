package subtitles

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestHash(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v.mkv")
	data := make([]byte, 200000)
	data[0] = 1           // first chunk: +1
	data[len(data)-8] = 2 // last chunk: +2
	data[100000] = 0xff   // between the chunks: not counted
	os.WriteFile(path, data, 0o644)
	got, err := Hash(path)
	// 200000 = 0x30d40, plus 3.
	if err != nil || got != "0000000000030d43" {
		t.Errorf("Hash = %q, %v", got, err)
	}
	os.WriteFile(path, data[:1000], 0o644)
	if _, err := Hash(path); err == nil {
		t.Error("a tiny file was hashed")
	}
}

// el encodes a Matroska element with a one- to four-byte id.
func el(id uint32, body ...[]byte) []byte {
	var out []byte
	for shift := 24; shift >= 0; shift -= 8 {
		if b := byte(id >> shift); b != 0 || len(out) > 0 {
			out = append(out, b)
		}
	}
	payload := bytes.Join(body, nil)
	// An eight-byte size, which every reader must accept.
	size := []byte{0x01, 0, 0, 0, 0, 0, 0, 0}
	for i, n := 7, len(payload); i > 0; i, n = i-1, n>>8 {
		size[i] = byte(n)
	}
	return append(append(out, size...), payload...)
}

func TestEmbedded(t *testing.T) {
	track := func(kind byte, extra ...[]byte) []byte {
		return el(idTrackEntry, append([][]byte{el(idTrackType, []byte{kind})}, extra...)...)
	}
	file := bytes.Join([][]byte{
		el(idEBML, el(0x4282, []byte("matroska"))),
		// A segment of unknown size, as some muxers write.
		{0x18, 0x53, 0x80, 0x67, 0x01, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		el(0x114D9B74, make([]byte, 100)), // seek head
		el(0x1549A966, make([]byte, 100)), // segment info
		el(idTracks,
			track(1, el(idVideo, el(idPixelWidth, []byte{0x07, 0x80}), el(idPixelHeight, []byte{0x03, 0x20}))), // 1920×800
			track(trackSubtitle, el(idLanguage, []byte("swe"))),
			track(trackSubtitle), // no language: English
			track(trackSubtitle, el(idLanguage, []byte("und")), el(idLanguageIET, []byte("da-DK")), el(idHI, []byte{1})),
			track(trackSubtitle, el(idLanguage, []byte("nor")), el(idForced, []byte{1})),
			track(2, el(idLanguage, []byte("fin"))), // audio
		),
		el(idCluster, make([]byte, 300000)),
	}, nil)
	path := filepath.Join(t.TempDir(), "Movie.mkv")
	os.WriteFile(path, file, 0o644)
	got, err := Embedded(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []Track{{Language: "sv"}, {Language: "en"}, {Language: "da", HI: true}, {Language: "no", Forced: true}}
	if !slices.Equal(got, want) {
		t.Errorf("Embedded = %+v, want %+v", got, want)
	}
	info, _ := Probe(path)
	if info.Width != 1920 || info.Height != 800 || Resolution(info.Width) != "1080p" {
		t.Errorf("video %dx%d", info.Width, info.Height)
	}
	for w, want := range map[int]string{3840: "2160p", 1920: "1080p", 1280: "720p", 1024: "576p", 720: "480p", 0: ""} {
		if got := Resolution(w); got != want {
			t.Errorf("Resolution(%d) = %q, want %q", w, got, want)
		}
	}
	if tracks, err := Embedded(filepath.Join(t.TempDir(), "x.mp4")); tracks != nil || err != nil {
		t.Errorf("mp4: %v %v", tracks, err)
	}
	os.WriteFile(path, []byte("not a video at all"), 0o644)
	if _, err := Embedded(path); err == nil {
		t.Error("garbage parsed as Matroska")
	}
}

func TestSidecarsAndSave(t *testing.T) {
	dir := t.TempDir()
	video := filepath.Join(dir, "Show - S01E02.mkv")
	for _, n := range []string{"Show - S01E02.en.srt", "Show - S01E02.sv.forced.srt", "Show - S01E02.2.en.sdh.srt", "Show - S01E03.sv.srt", "Show - S01E02.nfo"} {
		os.WriteFile(filepath.Join(dir, n), nil, 0o644)
	}
	have := Sidecars(video)
	if len(have) != 3 || have[0] != (Track{Language: "en", HI: true, File: "Show - S01E02.2.en.sdh.srt"}) {
		t.Errorf("Sidecars = %+v", have)
	}
	// A forced subtitle covers only some lines, so Swedish is still missing.
	if got := Missing([]string{"sv", "en"}, have); !slices.Equal(got, []string{"sv"}) {
		t.Errorf("Missing = %v", got)
	}

	// Windows-1252, as many Swedish subtitles are, becomes UTF-8.
	name, err := Save(video, "sv", false, "x.SRT", []byte("1\r\n00:00:01,000 --> 00:00:02,000\r\nH\xe4r \xe4r v\xe5r b\xe5t\r\n"))
	if err != nil || name != "Show - S01E02.sv.srt" {
		t.Fatalf("Save = %q, %v", name, err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, name))
	if !strings.Contains(string(b), "Här är vår båt") {
		t.Errorf("saved %q", b)
	}
	if got := Missing([]string{"sv", "en"}, Sidecars(video)); len(got) != 0 {
		t.Errorf("after saving: missing %v", got)
	}
	if _, err := Save(video, "sv", false, "x.sub", nil); err == nil {
		t.Error("saved an image subtitle")
	}
}

func zipOf(files map[string]string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func TestFromZip(t *testing.T) {
	pack := zipOf(map[string]string{
		"Show.S01E01.srt": "one", "Show.S01E02.srt": "two", "Show.1x03.WEB.srt": "three", "readme.txt": "x",
	})
	for ep, want := range map[int]string{2: "two", 3: "three"} {
		if _, got, err := fromZip(pack, 1, ep); err != nil || string(got) != want {
			t.Errorf("episode %d: %q %v", ep, got, err)
		}
	}
	if _, _, err := fromZip(pack, 1, 9); err == nil {
		t.Error("found an episode the pack lacks")
	}
	if name, got, _ := fromZip(zipOf(map[string]string{"Movie.srt": "m"}), 0, 0); name != "Movie.srt" || string(got) != "m" {
		t.Errorf("movie: %q %q", name, got)
	}
}

func TestRank(t *testing.T) {
	q := Query{Episode: true, Season: 1, Number: 2, Release: "Show.S01E02.1080p.WEB-DL.H264-NTb"}
	got := Rank(q, []Result{
		{ID: "popular", Release: "Show.S01E02.720p.HDTV.x264-KILLERS", Downloads: 9000},
		{ID: "group", Release: "Show.S01E02.1080p.WEB-DL.H264-NTb", Downloads: 10},
		{ID: "hash", HashMatch: true},
		{ID: "hi", Release: "Show.S01E02.1080p.WEB-DL.H264-NTb", HI: true, Downloads: 5000},
		{ID: "other episode", Season: 1, Episode: 3, HashMatch: true},
		{ID: "forced", Forced: true},
	})
	var ids []string
	for _, r := range got {
		ids = append(ids, r.ID)
	}
	if want := []string{"hash", "group", "hi", "popular", "other episode", "forced"}; !slices.Equal(ids, want) {
		t.Errorf("order %v, want %v", ids, want)
	}
}

func TestOpenSubtitles(t *testing.T) {
	var logins, downloads int
	quota := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/file.srt" {
			w.Write([]byte("1\n00:00:01,000 --> 00:00:02,000\nHej\n"))
			return
		}
		if r.Header.Get("Api-Key") != "key" || !strings.HasPrefix(r.Header.Get("User-Agent"), "unified") {
			w.WriteHeader(403)
			return
		}
		switch r.URL.Path {
		case "/api/v1/login":
			logins++
			var b map[string]string
			json.NewDecoder(r.Body).Decode(&b)
			if b["username"] != "me" || b["password"] != "pw" {
				w.WriteHeader(401)
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"token": "tok" + string(rune('0'+logins)), "base_url": "api.opensubtitles.com"})
		case "/api/v1/subtitles":
			// Parameters must come sorted, or the API redirects.
			want := "ai_translated=exclude&episode_number=2&languages=en%2Csv&machine_translated=exclude&moviehash=00ff&parent_imdb_id=133093&season_number=1"
			if r.URL.RawQuery != want {
				t.Errorf("query %s\nwant  %s", r.URL.RawQuery, want)
			}
			w.Write([]byte(`{"total_pages":1,"data":[
				{"id":"1","attributes":{"language":"sv","download_count":7,"hearing_impaired":false,"foreign_parts_only":false,
				 "release":"Show.S01E02.WEB","moviehash_match":true,"files":[{"file_id":111,"file_name":"a.srt"}],
				 "feature_details":{"season_number":1,"episode_number":2}}},
				{"id":"2","attributes":{"language":"en","machine_translated":true,"files":[{"file_id":222}]}},
				{"id":"3","attributes":{"language":"pt-BR","foreign_parts_only":true,"files":[{"file_id":333}]}}]}`))
		case "/api/v1/download":
			downloads++
			if r.Header.Get("Authorization") == "Bearer tok1" && downloads == 1 {
				w.WriteHeader(401) // the first token has expired
				return
			}
			if quota {
				w.WriteHeader(406)
				w.Write([]byte(`{"requests":20,"remaining":0,"message":"You have downloaded your allowed 20 subtitles for 24h","reset_time_utc":"2099-01-01T00:00:00.000Z"}`))
				return
			}
			json.NewEncoder(w).Encode(map[string]string{"link": "https://" + r.Host + "/file.srt", "file_name": "a.srt"})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	o := NewOpenSubtitles("key", "me", "pw")
	o.Base, o.HTTP = srv.URL, srv.Client()

	res, err := o.Search(context.Background(), Query{Episode: true, IMDBID: "tt0133093", Season: 1, Number: 2, Languages: []string{"sv", "en"}, Hash: "00ff"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0] != (Result{Provider: "OpenSubtitles", ID: "111", Language: "sv", Release: "Show.S01E02.WEB", HashMatch: true, Downloads: 7, Season: 1, Episode: 2}) ||
		res[1].Language != "pt" || !res[1].Forced {
		t.Errorf("results %+v", res)
	}

	// The first token has expired: it logs in again and downloads.
	name, data, err := o.Download(context.Background(), res[0])
	if logins != 2 || downloads != 2 || err != nil || name != "a.srt" || !strings.Contains(string(data), "Hej") {
		t.Errorf("after an expired token: %d logins, %d downloads, %q %q %v", logins, downloads, name, data, err)
	}
	quota = true
	_, _, err = o.Download(context.Background(), res[0])
	var qe *QuotaError
	if !errors.As(err, &qe) || qe.Until.Year() != 2099 {
		t.Errorf("quota: %v", err)
	}

	if _, err := NewOpenSubtitles("", "", "").Search(context.Background(), Query{}); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("without a key: %v", err)
	}
}

func TestSubdl(t *testing.T) {
	pack := zipOf(map[string]string{"Show.S01E01.srt": "one", "Show.S01E02.srt": "two"})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/subtitles":
			q := r.URL.Query()
			if q.Get("api_key") != "key" || q.Get("imdb_id") != "tt0133093" || q.Get("type") != "tv" ||
				q.Get("season_number") != "1" || q.Get("episode_number") != "2" || q.Get("languages") != "SV,EN" {
				t.Errorf("query %v", q)
			}
			w.Write([]byte(`{"status":true,"subtitles":[
				{"release_name":"Show.S01.WEB","name":"pack","lang":"swedish","language":"SV","url":"/subtitle/1-2.zip","season":1,"episode":null,"full_season":true,"hi":false},
				{"release_name":"Show.S01E02.HDTV","lang":"english","language":"EN","url":"/subtitle/3-4.zip","season":1,"episode":2,"hi":true},
				{"release_name":"evil","language":"EN","url":"https://evil.example/x.zip"}]}`))
		case "/subtitle/1-2.zip":
			w.Write(pack)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	s := NewSubdl("key")
	s.Base, s.Downloads = srv.URL, srv.URL

	res, err := s.Search(context.Background(), Query{Episode: true, IMDBID: "tt0133093", Season: 1, Number: 2, Languages: []string{"sv", "en"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Language != "sv" || res[0].Episode != 0 || res[1].Episode != 2 || !res[1].HI {
		t.Fatalf("results %+v", res)
	}
	name, data, err := s.Download(context.Background(), res[0])
	if err != nil || name != "Show.S01E02.srt" || string(data) != "two" {
		t.Errorf("download: %q %q %v", name, data, err)
	}
	if _, _, err := s.Download(context.Background(), Result{ID: "//evil.example/x.zip"}); err == nil {
		t.Error("downloaded from another host")
	}

	// Finding nothing is not an error.
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":false,"error":"can't find movie or tv"}`))
	})
	if res, err := s.Search(context.Background(), Query{Title: "Nothing"}); err != nil || len(res) != 0 {
		t.Errorf("nothing found: %v %v", res, err)
	}
}
