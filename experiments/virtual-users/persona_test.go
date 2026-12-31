package virtualusers

import (
	"strings"
	"testing"
)

func TestPersonas(t *testing.T) {
	personas, err := Personas()
	if err != nil || len(personas) == 0 {
		t.Fatalf("%v, %v", personas, err)
	}
}

func TestParsePersonasRejects(t *testing.T) {
	const good = "version: 1\npersonas:\n  - {id: a1, who: w, goal: g, max_steps: 3}\n"
	if p, err := parsePersonas([]byte(good)); err != nil || len(p) != 1 || p[0] != (Persona{"a1", "w", "g", 3}) {
		t.Fatalf("%v, %v", p, err)
	}
	for name, change := range map[string][2]string{
		"version":   {"version: 1", "version: 2"},
		"unknown":   {"who: w", "who: w, email: a"},
		"id":        {"id: a1", "id: ../a"},
		"duplicate": {"max_steps: 3}\n", "max_steps: 3}\n  - {id: a1, who: w, goal: g, max_steps: 3}\n"},
		"who":       {"who: w", "who: ' '"},
		"goal":      {"goal: g, ", ""},
		"no_steps":  {", max_steps: 3", ""},
		"steps":     {"max_steps: 3", "max_steps: 51"},
		"empty":     {"  - {id: a1, who: w, goal: g, max_steps: 3}\n", ""},
	} {
		if p, err := parsePersonas([]byte(strings.Replace(good, change[0], change[1], 1))); err == nil {
			t.Errorf("%s: 통과함 %v", name, p)
		}
	}
}
