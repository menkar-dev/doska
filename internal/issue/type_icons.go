package issue

import (
	"strings"

	"github.com/menkar-dev/doska/internal/i18n"
)

// Pictogram is a ready icon of a type: plain shapes in white on a 14×14 square. The body goes into the pages as markup,
// so a type takes no other.
type Pictogram struct{ Key, Body string }

const (
	line = `fill="none" stroke="#fff" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"`
	fill = `fill="#fff"`
)

var Pictograms = func() []Pictogram {
	std := func(key string, t string) Pictogram {
		b, _ := StandardTypes.Find(t)
		return Pictogram{key, b.Icon}
	}
	stroke := func(key, d string) Pictogram { return Pictogram{key, `<path d="` + d + `" ` + line + `/>`} }
	solid := func(key, d string) Pictogram { return Pictogram{key, `<path d="` + d + `" ` + fill + `/>`} }
	return []Pictogram{
		std("list", "task"), std("dot", "bug"), std("bookmark", "story"), std("bolt", "epic"), std("subtasks", "subtask"),
		stroke("check", "M3.5 7.5 6 10l4.5-6"),
		stroke("plus", "M7 3.5v7M3.5 7h7"),
		solid("star", "M7 2.8 8.3 5.5l3 .4-2.2 2.1.6 3L7 9.5 4.3 11l.6-3-2.2-2.1 3-.4z"),
		stroke("flag", "M4 11.5V3h6L8.6 5 10 7H4"),
		solid("heart", "M7 11 3.4 7.6C2 6.2 2.6 3.6 4.7 3.6c1 0 1.8.6 2.3 1.4.5-.8 1.3-1.4 2.3-1.4 2.1 0 2.7 2.6 1.3 4z"),
		stroke("bell", "M4 9.5V7a3 3 0 0 1 6 0v2.500zM3 9.500h8M6.200 11.500h1.600"),
		stroke("question", "M5 5.200a2 2 0 1 1 2.800 1.800c-.6.3-.8.700-.8 1.500M7 11v.100"),
		stroke("exclaim", "M7 3v5M7 10.800v.100"),
		stroke("search", "M9 9l2.500 2.500M6 9.200a3.200 3.200 0 1 0 0-6.400 3.200 3.200 0 0 0 0 6.400z"),
		{"target", `<circle cx="7" cy="7" r="4" ` + line + `/><circle cx="7" cy="7" r="1.3" ` + fill + `/>`},
		stroke("wrench", "M10.800 4.200a2.600 2.600 0 0 1-3.400 3.100L4.300 10.800a1.1 1.1 0 0 1-1.600-1.600l3.500-3.100a2.600 2.600 0 0 1 3.100-3.400L7.8 4.200l.3 1.7 1.7.3z"),
		stroke("doc", "M4 2.800h4l2 2v6.400H4zM5.800 7h2.400M5.800 9h2.400"),
		stroke("chat", "M3 3.500h8v5.500H7L4.500 11.200V9H3z"),
		stroke("bulb", "M5.500 9C4.4 8.2 3.800 7.300 3.800 6a3.200 3.200 0 0 1 6.400 0c0 1.300-.6 2.200-1.700 3zM5.800 11.200h2.400"),
		stroke("shield", "M7 2.800 11 4v3c0 2.400-1.800 3.700-4 4.400-2.200-.7-4-2-4-4.4V4z"),
		stroke("person", "M7 7a2 2 0 1 0 0-4 2 2 0 0 0 0 4zM3.500 11.300c.4-1.9 1.8-2.800 3.500-2.800s3.100.9 3.500 2.800"),
		stroke("calendar", "M3 3.800h8v7.200H3zM3 6.200h8M5.200 2.800v2M8.800 2.800v2"),
		stroke("code", "M5 4.500 2.800 7 5 9.500M9 4.500 11.200 7 9 9.500"),
		stroke("flask", "M5.500 2.800h3M6.200 2.800v3L3.500 10.200a.7.7 0 0 0 .6 1h5.800a.7.7 0 0 0 .6-1L7.800 5.800v-3"),
		stroke("box", "M7 2.800 11 5v4l-4 2.200L3 9V5zM3 5l4 2 4-2M7 7v4"),
	}
}()

// iconOf takes the key of a ready pictogram, or the body a type already has or a pictogram draws; empty draws the initial.
func iconOf(v, have string) (string, error) {
	if v == "" || v == have {
		return v, nil
	}
	keys := make([]string, len(Pictograms))
	for i, p := range Pictograms {
		if v == p.Key || v == p.Body {
			return p.Body, nil
		}
		keys[i] = p.Key
	}
	return "", i18n.Invalid("err.type.icon", strings.Join(keys, ", "))
}
