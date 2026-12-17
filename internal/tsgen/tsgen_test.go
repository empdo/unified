package tsgen

import (
	"strings"
	"testing"
	"time"
)

type base struct {
	ID int64 `json:"id"`
}

type sample struct {
	base
	Name     string         `json:"name"`
	Maybe    *int           `json:"maybe"`
	Left     *int           `json:"left,omitempty"`
	At       time.Time      `json:"at,omitzero"`
	Tags     []string       `json:"tags"`
	Counts   map[string]int `json:"counts" ts:"Partial<Record<Kind, number>>"`
	ByID     map[int]bool   `json:"byId"`
	Kind     string         `json:"kind" ts:"Kind"`
	Skipped  string         `json:"-"`
	hidden   int
	Inline   struct{ A int }       `json:"inline"`
	Many     []*struct{ B string } `json:"many"`
	Anything any                   `json:"anything"`
}

type req struct {
	Set  *string `json:"set"`
	Must string  `json:"must"`
}

func TestGenerate(t *testing.T) {
	out, err := Generate([]Def{
		Union("Kind", "movie", "show"),
		Of[base]("Base"),
		Of[sample]("Sample"),
		RequestOf[req]("Req"),
	}, "unified", "")
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{
		"export type Kind = 'movie' | 'show'",
		"export interface Sample extends Base {",
		"  name: string\n",
		"  maybe: number | null\n",
		"  left?: number\n",
		"  at?: string\n",
		"  tags: string[]\n",
		"  counts: Partial<Record<Kind, number>>\n",
		"  byId: Record<number, boolean>\n",
		"  kind: Kind\n",
		"  inline: {\n    A: number\n  }\n",
		"  many: ({\n    B: string\n  } | null)[]\n",
		"  anything: unknown\n",
		"  set?: string | null\n",
		"  must: string\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	for _, not := range []string{"Skipped", "hidden", "id: number\n  name"} {
		if strings.Contains(got, not) {
			t.Errorf("has %q in\n%s", not, got)
		}
	}
}

func TestCheck(t *testing.T) {
	type v struct {
		List []string `json:"list"`
		Opt  string   `json:"opt,omitempty"`
		Ptr  *int     `json:"ptr"`
	}
	typ := Of[v]("V").Go
	for body, want := range map[string]string{
		`{"list":[],"ptr":null}`:           "",
		`{"list":["a"],"opt":"x","ptr":1}`: "",
		`{"list":null,"ptr":null}`:         "the body.list is null",
		`{"ptr":null}`:                     `has no "list"`,
		`{"list":[],"ptr":null,"x":1}`:     `has "x"`,
		`{"list":[1],"ptr":null}`:          "is not a string",
	} {
		err := Check(typ, []byte(body))
		switch {
		case want == "" && err != nil, want != "" && (err == nil || !strings.Contains(err.Error(), want)):
			t.Errorf("%s: %v, want %q", body, err, want)
		}
	}
}
