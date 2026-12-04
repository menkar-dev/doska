package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Перечисления в описаниях MCP (DOSKA-84). Типы, категории, приоритеты, шкала SP и
// виды связей живут в одном месте — в списках кода и каталоге i18n; в текстах
// описаний стоят только заготовки {types}, {categories}, {priorities},
// {prioritynames}, {points}, {links}, а подставляет их этот хелпер (DOSKA-105 перейдёт
// на справочники в базе, поменяется только он).

func mcpEnums() *strings.Replacer {
	var types, cats, links, points, prios, prioNames []string
	for _, t := range taskTypes {
		types = append(types, t.Key)
	}
	for _, c := range categories {
		cats = append(cats, c.Key)
	}
	for _, l := range LinkTypes {
		links = append(links, l.Type)
	}
	for _, p := range pointScale {
		points = append(points, strconv.Itoa(p))
	}
	for p := 0; p <= 3; p++ {
		prios = append(prios, priorityLabel(p))
		prioNames = append(prioNames, fmt.Sprintf("%s %s", priorityLabel(p), strings.ToLower(priorityName(defaultLng, p))))
	}
	return strings.NewReplacer(
		"{types}", strings.Join(types, ", "),
		"{categories}", strings.Join(cats, ", "),
		"{links}", strings.Join(links, ", "),
		"{points}", strings.Join(points, ", "),
		"{priorities}", orList(prios),
		"{prioritynames}", strings.Join(prioNames, ", "),
	)
}

// orList — «P0, P1, P2 or P3».
func orList(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " or " + xs[len(xs)-1]
}

// expandSchema подставляет заготовки в описания свойств схемы (рекурсивно).
func expandSchema(s *jsonschema.Schema, r *strings.Replacer) {
	if s == nil {
		return
	}
	s.Description = r.Replace(s.Description)
	for _, p := range s.Properties {
		expandSchema(p, r)
	}
	expandSchema(s.Items, r)
	if s.AdditionalProperties != nil {
		expandSchema(s.AdditionalProperties, r)
	}
	for _, list := range [][]*jsonschema.Schema{s.AnyOf, s.OneOf, s.AllOf} {
		for _, x := range list {
			expandSchema(x, r)
		}
	}
}

// addTool — mcp.AddTool с подстановкой перечислений: схему входа строит так же, как
// SDK (по тегам структуры), и раскрывает заготовки в её описаниях и в описании инструмента.
func addTool[In, Out any](s *mcp.Server, t *mcp.Tool, h mcp.ToolHandlerFor[In, Out]) {
	r := mcpEnums()
	t.Description = r.Replace(t.Description)
	if t.InputSchema == nil {
		sch, err := jsonschema.For[In](&jsonschema.ForOptions{})
		if err != nil {
			panic(fmt.Errorf("схема входа %q: %w", t.Name, err))
		}
		expandSchema(sch, r)
		t.InputSchema = sch
	}
	mcp.AddTool(s, t, h)
}
