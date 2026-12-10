package tmdb

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Title is a movie or show with the details TMDB gives on its own page.
// Movies use Title and ReleaseDate, shows Name, FirstAirDate and the rest.
type Title struct {
	ID            int     `json:"id"`
	MediaType     string  `json:"media_type"` // "movie", "tv" or "person"; only in mixed results
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	Overview      string  `json:"overview"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
	ProfilePath   string  `json:"profile_path"` // people only
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	VoteAverage   float64 `json:"vote_average"`
	VoteCount     int     `json:"vote_count"`
	Popularity    float64 `json:"popularity"`
	Language      string  `json:"original_language"`
	GenreIDs      []int   `json:"genre_ids"`
	Genres        []Genre `json:"genres"`
	Runtime       int     `json:"runtime"`
	// Shows only: the lengths of their episodes in general, which TMDB
	// fills in for some.
	EpisodeRunTime []int           `json:"episode_run_time"`
	Status         string          `json:"status"`
	Tagline        string          `json:"tagline"`
	Seasons        []SeasonSummary `json:"seasons"`
	NextEpisode    *EpisodeDetails `json:"next_episode_to_air"`
	LastEpisode    *EpisodeDetails `json:"last_episode_to_air"`
	NumSeasons     int             `json:"number_of_seasons"`
	NumEpisodes    int             `json:"number_of_episodes"`
}

type Genre struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// SeasonSummary is a season as a show's details list it.
type SeasonSummary struct {
	ID           int    `json:"id"`
	Number       int    `json:"season_number"`
	Name         string `json:"name"`
	Overview     string `json:"overview"`
	PosterPath   string `json:"poster_path"`
	AirDate      string `json:"air_date"`
	EpisodeCount int    `json:"episode_count"`
}

type EpisodeDetails struct {
	ID          int     `json:"id"`
	Season      int     `json:"season_number"`
	Number      int     `json:"episode_number"`
	Name        string  `json:"name"`
	Overview    string  `json:"overview"`
	AirDate     string  `json:"air_date"`
	StillPath   string  `json:"still_path"`
	VoteAverage float64 `json:"vote_average"`
}

// SeasonDetails is one season with all its episodes.
type SeasonDetails struct {
	SeasonSummary
	Episodes []EpisodeDetails `json:"episodes"`
}

// SearchAll finds movies, shows and people by name, a page (from 1) at a
// time, and says how many pages and results there are.
func (c *Client) SearchAll(query string, page int) (results []Title, pages, total int, err error) {
	var body struct {
		Results      []Title `json:"results"`
		TotalPages   int     `json:"total_pages"`
		TotalResults int     `json:"total_results"`
	}
	q := url.Values{"query": {query}, "page": {strconv.Itoa(max(page, 1))}}
	if err := c.get("/search/multi", q, &body); err != nil {
		return nil, 0, 0, err
	}
	return body.Results, body.TotalPages, body.TotalResults, nil
}

// Title looks up the details of a movie (kind "movie") or show (kind "show").
func (c *Client) Title(kind string, id int) (Title, error) {
	path := "/movie/"
	if kind == "show" {
		path = "/tv/"
	}
	var t Title
	err := c.get(path+strconv.Itoa(id), nil, &t)
	return t, err
}

// Season looks up one season of a show with its episodes.
func (c *Client) Season(showID, season int) (SeasonDetails, error) {
	var s SeasonDetails
	err := c.get(fmt.Sprintf("/tv/%d/season/%d", showID, season), nil, &s)
	return s, err
}

// IMDBID returns the IMDb id ("tt0133093") of a movie (kind "movie") or
// show (kind "show"), or "" when TMDB does not know it.
func (c *Client) IMDBID(kind string, id int) (string, error) {
	ids, err := c.ExternalIDs(kind, id)
	return ids.IMDB, err
}

// GroupSeason is one group of an episode group: a season, as the group
// divides the show, with its episodes in TMDB's own numbering.
type GroupSeason struct {
	Name     string           `json:"name"`
	Order    int              `json:"order"`
	Episodes []EpisodeDetails `json:"episodes"`
}

// SeasonsGroup returns the groups of a show's episode group that divides it
// into seasons as they aired, where TMDB has one: a "Production" group, or
// one named "Seasons". TMDB keeps some shows, often anime, in one long
// season and such a group splits it. Nil when the show has none.
func (c *Client) SeasonsGroup(showID int) ([]GroupSeason, error) {
	var list struct {
		Results []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
			Type int    `json:"type"`
		} `json:"results"`
	}
	if err := c.get(fmt.Sprintf("/tv/%d/episode_groups", showID), nil, &list); err != nil {
		return nil, err
	}
	const production = 6
	pick := ""
	for _, g := range list.Results {
		named := strings.EqualFold(strings.TrimSpace(g.Name), "seasons")
		switch {
		case g.Type == production && named:
			pick = g.ID
		case pick == "" && (g.Type == production || named):
			pick = g.ID
		}
		if g.Type == production && named {
			break
		}
	}
	if pick == "" {
		return nil, nil
	}
	var group struct {
		Groups []GroupSeason `json:"groups"`
	}
	if err := c.get("/tv/episode_group/"+url.PathEscape(pick), nil, &group); err != nil {
		return nil, err
	}
	return group.Groups, nil
}

// RuntimeMinutes is the runtime of a movie, or of an episode of a show in
// general, in minutes; 0 when TMDB gives none. A show's is the average of the
// lengths TMDB lists.
func (t Title) RuntimeMinutes() int {
	if t.Runtime > 0 {
		return t.Runtime
	}
	sum, n := 0, 0
	for _, m := range t.EpisodeRunTime {
		if m > 0 {
			sum += m
			n++
		}
	}
	if n == 0 {
		return 0
	}
	return (sum + n/2) / n
}
