package tmdb

import (
	"fmt"
	"net/url"
	"strconv"
)

// Title is a movie or show with the details TMDB gives on its own page.
// Movies use Title and ReleaseDate, shows Name, FirstAirDate and the rest.
type Title struct {
	ID            int             `json:"id"`
	MediaType     string          `json:"media_type"` // "movie", "tv" or "person"; only in mixed results
	Title         string          `json:"title"`
	Name          string          `json:"name"`
	OriginalTitle string          `json:"original_title"`
	OriginalName  string          `json:"original_name"`
	Overview      string          `json:"overview"`
	PosterPath    string          `json:"poster_path"`
	BackdropPath  string          `json:"backdrop_path"`
	ProfilePath   string          `json:"profile_path"` // people only
	ReleaseDate   string          `json:"release_date"`
	FirstAirDate  string          `json:"first_air_date"`
	VoteAverage   float64         `json:"vote_average"`
	VoteCount     int             `json:"vote_count"`
	Popularity    float64         `json:"popularity"`
	Language      string          `json:"original_language"`
	GenreIDs      []int           `json:"genre_ids"`
	Genres        []Genre         `json:"genres"`
	Runtime       int             `json:"runtime"`
	Status        string          `json:"status"`
	Tagline       string          `json:"tagline"`
	Seasons       []SeasonSummary `json:"seasons"`
	NextEpisode   *EpisodeDetails `json:"next_episode_to_air"`
	LastEpisode   *EpisodeDetails `json:"last_episode_to_air"`
	NumSeasons    int             `json:"number_of_seasons"`
	NumEpisodes   int             `json:"number_of_episodes"`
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
	path := "/movie/"
	if kind == "show" {
		path = "/tv/"
	}
	var ids struct {
		IMDB string `json:"imdb_id"`
	}
	err := c.get(path+strconv.Itoa(id)+"/external_ids", nil, &ids)
	return ids.IMDB, err
}
