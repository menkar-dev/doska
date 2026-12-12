package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Перечисления в описаниях MCP живут в одном месте — в списках кода и каталоге i18n; в
// описаниях стоят заготовки {types}, {categories}, …, подставляет их этот хелпер.

func mcpEnums() *strings.Replacer {
	var types, cats, links, points, prios, prioNames []string
	for _, t := range store.TaskTypes {
		types = append(types, t.Key)
	}
	for _, c := range workflow.Categories {
		cats = append(cats, c.Key)
	}
	for _, l := range store.LinkTypes {
		links = append(links, l.Type)
	}
	for _, p := range store.PointScale {
		points = append(points, strconv.Itoa(p))
	}
	for p := 0; p <= 3; p++ {
		prios = append(prios, store.PriorityLabel(p))
		prioNames = append(prioNames, fmt.Sprintf("%s %s", store.PriorityLabel(p), strings.ToLower(view.PriorityName(i18n.DefaultLng, p))))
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
	if sch, ok := t.InputSchema.(*jsonschema.Schema); ok && sch.Properties != nil {
		sch.Properties["lang"] = &jsonschema.Schema{Type: "string", Enum: []any{i18n.LangEN, i18n.LangRU},
			Description: "language of error messages and history texts: en (default) or ru"}
	}
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		res, out, err := h(i18n.WithLang(ctx, mcpLang(req)), req, in)
		if err != nil {
			if lang := mcpLang(req); lang != i18n.DefaultLng {
				err = errors.New(i18n.ErrText(lang, err))
			}
		}
		return res, out, err
	})
}

// mcpLang — язык ответа агенту: аргумент lang вызова, иначе английский.
func mcpLang(req *mcp.CallToolRequest) string {
	if req == nil || req.Params == nil {
		return i18n.DefaultLng
	}
	var a struct {
		Lang string `json:"lang"`
	}
	if json.Unmarshal(req.Params.Arguments, &a) == nil && i18n.ValidLang(a.Lang) {
		return a.Lang
	}
	return i18n.DefaultLng
}

// defaultRoles — роли статусов процесса по умолчанию; нет процесса или базы — пусто,
// и оговорки со статусами в инструкции просто опускаются.
func DefaultRoles(st *store.Store) (string, workflow.StatusRoles) {
	id, err := store.DefaultWorkflowID(st.DB)
	if err != nil {
		log.Printf("MCP: процесс по умолчанию не найден, инструкция без ключей статусов: %v", err)
		return "", workflow.StatusRoles{}
	}
	w, err := store.LoadWorkflow(st.DB, id)
	if err != nil {
		log.Printf("MCP: процесс по умолчанию не прочитан, инструкция без ключей статусов: %v", err)
		return "", workflow.StatusRoles{}
	}
	return w.Name, w.Roles()
}

// mcpInstructions — инструкция сервера: перечисления из mcpEnums и ключи статусов
// из ролей процесса по умолчанию.
func McpInstructions(wfName string, roles workflow.StatusRoles) string {
	var waiting []string
	for _, role := range []string{workflow.RoleWaitsOwner, workflow.RoleWaitsDevice} {
		if k := roles.First(role); k != "" {
			waiting = append(waiting, k)
		}
	}
	clause := func(keys ...string) string {
		if len(keys) == 0 {
			return ""
		}
		return ` (in the "` + wfName + `" workflow — ` + strings.Join(keys, ", ") + `)`
	}
	var started []string
	if k := roles.First(workflow.RoleProgress); k != "" {
		started = append(started, k)
	}
	return strings.NewReplacer("{started}", clause(started...), "{waiting}", clause(waiting...)).
		Replace(mcpEnums().Replace(mcpInstructionsTpl))
}
