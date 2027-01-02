package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/menkar-dev/doska/internal/view"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/menkar-dev/doska/internal/store"
	"github.com/menkar-dev/doska/internal/workflow"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Descriptions hold placeholders such as {types} and {categories}, filled from the lists in code and i18n.

// standardTypes is what the texts are registered with; describeTypes brings them up to the dictionary.
var standardTypes = strings.Join(issue.StandardTypes.Keys(), ", ")

func mcpEnums() *strings.Replacer {
	var cats, links, points, prios, prioNames []string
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
		"{types}", standardTypes,
		"{categories}", strings.Join(cats, ", "),
		"{links}", strings.Join(links, ", "),
		"{points}", strings.Join(points, ", "),
		"{priorities}", orList(prios),
		"{priorityrange}", prios[0]+"–"+prios[len(prios)-1],
		"{prioritynames}", strings.Join(prioNames, ", "),
	)
}

// "P0, P1, P2 or P3"
func orList(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " or " + xs[len(xs)-1]
}

// fills the placeholders in the schema's property descriptions, recursively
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

// Like mcp.AddTool, with placeholders filled; the input schema comes from struct tags as in the SDK.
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
		var langs []any
		for _, l := range i18n.Langs {
			langs = append(langs, l)
		}
		sch.Properties["lang"] = &jsonschema.Schema{Type: "string", Enum: langs,
			Description: "language of errors and history texts, en by default"}
	}
	var zero In
	f, ok := reflect.TypeOf(zero).FieldByName("Author")
	signed := ok && f.Type.Kind() == reflect.String && !authorFilters[t.Name]
	if signed {
		if sch, ok := t.InputSchema.(*jsonschema.Schema); ok {
			optionalAuthor(sch)
		}
		signedTools.Store(t.Name, true)
		if t.Annotations == nil || !t.Annotations.ReadOnlyHint {
			writeTools.Store(t.Name, true)
		}
	}
	mcp.AddTool(s, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var res *mcp.CallToolResult
		var out Out
		var err error
		// author is optional in the schema, so an unsigned write is rejected here.
		if signed {
			err = needAuthor(reflect.ValueOf(in).FieldByIndex(f.Index).String())
		}
		// Under the shared token an unknown name is rejected before the tool, and an alias becomes the main name.
		var written, signer string
		if err == nil && signed {
			written = strings.TrimSpace(reflect.ValueOf(in).FieldByIndex(f.Index).String())
			signer, err = signerOf(ctx, s, t.Name, req, written)
			if err == nil {
				reflect.ValueOf(&in).Elem().FieldByIndex(f.Index).SetString(signer)
			}
		}
		if err == nil {
			res, out, err = h(i18n.WithLang(ctx, mcpLang(req)), req, in)
		}
		if err == nil && signed && (res == nil || !res.IsError) {
			afterWrite(ctx, s, t.Name, req, written, signer)
		}
		if err != nil {
			logInternal(ctx, t.Name, err)
			cause := err
			if lang := mcpLang(req); lang != i18n.DefaultLng || i18n.ErrCode(err) == http.StatusInternalServerError {
				err = errors.New(i18n.ErrText(lang, err))
			}
			if refusal := ruledResult(mcpLang(req), cause, err); refusal != nil {
				return refusal, out, nil
			}
		}
		return res, out, err
	})
}

// ruledResult adds the names of the standard rules to the text of a refusal; nil when no such rule refused.
func ruledResult(lang string, err, shown error) *mcp.CallToolResult {
	body := map[string]any{"error": shown.Error(), "code": i18n.ErrKey(err)}
	found := false
	if rules := issue.RulesOf(err); len(rules) > 0 {
		body["rules"], found = rules, true
	}
	var be *issue.BulkError
	if errors.As(err, &be) {
		body["failures"] = be.LocalFailures(lang)
		found = found || slices.ContainsFunc(be.Failures, func(f issue.BulkFailure) bool { return len(f.Rules) > 0 })
	}
	if !found {
		return nil
	}
	res := &mcp.CallToolResult{StructuredContent: body}
	res.SetError(shown)
	return res
}

// logs what the agent is not shown (i18n.Internal)
func logInternal(ctx context.Context, tool string, err error) {
	if i18n.Internal(err) && !i18n.Abandoned(ctx, err) {
		log.Printf("ошибка: MCP %s: %v", tool, err)
	}
}

// author is optional and deprecated: the personal token gives the name, and only the shared one needs it.
func optionalAuthor(sch *jsonschema.Schema) {
	p := sch.Properties["author"]
	if p == nil {
		return
	}
	p.Deprecated = true
	p.Description += " (deprecated, optional: a personal token already names you; pass it only with the shared token)"
	sch.Required = slices.DeleteFunc(sch.Required, func(k string) bool { return k == "author" })
}

// the lang argument of the call, English otherwise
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

// Empty without a workflow or database; the instructions then drop the notes about statuses.
func DefaultRoles(svc *service.Service) (string, workflow.StatusRoles) {
	ctx := context.Background()
	name, roles, err := svc.Workflows().DefaultRoles(ctx)
	if err != nil {
		log.Printf("MCP: процесс по умолчанию не прочитан, инструкция без ключей статусов: %v", err)
		return "", workflow.StatusRoles{}
	}
	return name, roles
}

func McpInstructions(wfName string, roles workflow.StatusRoles) string {
	return fillInstructions(mcpInstructionsTpl, wfName, roles)
}

// fillInstructions fills the enum and status placeholders of an instructions template.
func fillInstructions(tpl, wfName string, roles workflow.StatusRoles) string {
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
		Replace(mcpEnums().Replace(tpl))
}

// in these tools author filters what is read, and a personal token leaves it alone
var authorFilters = map[string]bool{"project_activity": true}

// filled by addTool; writeTools are the signed tools that write
var signedTools, writeTools sync.Map

func SignedTool(name string) bool {
	_, ok := signedTools.Load(name)
	return ok
}

func WriteTool(name string) bool {
	_, ok := writeTools.Load(name)
	return ok
}

// Set by web.mcpGuard after it checks the token, which also strips the client's header. The HTTP request
// context does not reach SDK tools, headers do.
const SignedAsHeader = "X-Doska-Signed-As"

// marks the shared token; set by mcpGuard, which strips the client's header
const SharedHeader = "X-Doska-Shared"

// the board service of each MCP server, for the tool wrapper
var services sync.Map

func serviceOf(s *mcp.Server) (*service.Service, bool) {
	v, ok := services.Load(s)
	if !ok {
		return nil, false
	}
	return v.(*service.Service), true
}

func shared(req *mcp.CallToolRequest) bool {
	return req != nil && req.Extra != nil && req.Extra.Header.Get(SharedHeader) != ""
}

// A call over HTTP whose writer no token names. Calls from package tests are not checked.
func unnamed(req *mcp.CallToolRequest) bool {
	return req != nil && req.Extra != nil && req.Extra.Header != nil && req.Extra.Header.Get(SignedAsHeader) == ""
}

// Only writers without a personal token are checked.
func signerOf(ctx context.Context, s *mcp.Server, tool string, req *mcp.CallToolRequest, author string) (string, error) {
	svc, ok := serviceOf(s)
	if !ok || !WriteTool(tool) || !unnamed(req) {
		return author, nil
	}
	return svc.Agents().Signer(ctx, author)
}

// A successful write under the shared token is counted and extends the name lease.
func afterWrite(ctx context.Context, s *mcp.Server, tool string, req *mcp.CallToolRequest, written, signer string) {
	svc, ok := serviceOf(s)
	if !ok || !WriteTool(tool) || req == nil || req.Extra == nil {
		return
	}
	if shared(req) {
		svc.Tokens().CountLegacy(written)
	}
	svc.Agents().Touch(ctx, signer)
}

// User id of a personal token, set by mcpGuard, which strips the client's header. writeScope checks its rights.
const WriterHeader = "X-Doska-Writer"

// A writer that cannot be built is refused, never written unchecked.
func writeScope(svc *service.Service) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			call, ok := req.(*mcp.CallToolRequest)
			if !ok || call.Extra == nil || call.Extra.Header == nil {
				return next(ctx, method, req)
			}
			if call.Extra.Header.Get(WriterHeader) == "" {
				// A personal token without a writer would skip the right checks, so it is refused.
				if call.Extra.Header.Get(PersonalHeader) != "" {
					return nil, errors.New("personal token without a user")
				}
				return next(ctx, method, req)
			}
			id, err := strconv.ParseInt(call.Extra.Header.Get(WriterHeader), 10, 64)
			if err != nil {
				return nil, errors.New("personal token without a user")
			}
			if named, ok := ctx.Value(sessionWriterKey{}).(int64); ok {
				id = named
			}
			p, err := svc.Auth().WriterByID(ctx, id)
			if err != nil {
				if !i18n.Abandoned(ctx, err) {
					log.Printf("MCP: права пользователя #%d: %v", id, err)
				}
				return nil, errors.New("personal token without a user")
			}
			if v := call.Extra.Header.Values(LaunchHeader); len(v) > 0 {
				project, err := url.QueryUnescape(v[0])
				if err != nil {
					return nil, errors.New("launch token without a project")
				}
				p = p.OnlyProject(project)
			}
			return next(service.WithWriter(ctx, p), method, req)
		}
	}
}

// Set by mcpGuard with SignedAsHeader: such a call without a signing name is refused, never sent unsigned.
const PersonalHeader = "X-Doska-Personal"

// A session token's number and the names it holds (name=user id, url-encoded), set by mcpGuard.
const (
	SessionHeader = "X-Doska-Session"
	NamesHeader   = "X-Doska-Session-Names"
	// the one project of a launch token, url-encoded
	LaunchHeader = "X-Doska-Launch"
)

// the user id of the name a call of a session token signs with
type sessionWriterKey struct{}

// A header that does not parse gives no names.
func sessionNames(ctx context.Context, h http.Header) (context.Context, url.Values) {
	id, err := strconv.ParseInt(h.Get(SessionHeader), 10, 64)
	if err != nil {
		return ctx, nil
	}
	names, err := url.ParseQuery(h.Get(NamesHeader))
	if err != nil {
		return ctx, nil
	}
	return service.WithAgentSession(ctx, id), names
}

// An empty author is filled with the token's name; another name is refused (service.Actor.TokenAuthor).
func signByToken(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if !ok || call.Params == nil || call.Extra == nil || call.Extra.Header == nil {
			return next(ctx, method, req)
		}
		personal := call.Extra.Header.Get(PersonalHeader) != ""
		name, err := url.QueryUnescape(call.Extra.Header.Get(SignedAsHeader))
		if personal && (err != nil || name == "") {
			return nil, errors.New("personal token without a signer name")
		}
		actor := service.Actor{Via: service.ViaMCP, Name: name, Personal: personal}
		ctx, names := sessionNames(ctx, call.Extra.Header)
		for n := range names {
			actor.Names = append(actor.Names, n)
		}
		if personal {
			ctx = service.WithActor(ctx, actor) // the actor of the HTTP request does not reach SDK tools
		}
		if _, signed := signedTools.Load(call.Params.Name); !personal || !signed {
			return next(ctx, method, req)
		}
		args := map[string]json.RawMessage{}
		if len(call.Params.Arguments) > 0 && json.Unmarshal(call.Params.Arguments, &args) != nil {
			return next(ctx, method, req) // the SDK parses the arguments and refuses
		}
		var cur string
		if raw, ok := args["author"]; ok && json.Unmarshal(raw, &cur) != nil {
			return next(ctx, method, req)
		}
		author, err := actor.TokenAuthor(cur)
		if err != nil {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: i18n.ErrText(mcpLang(call), err)}}}, nil
		}
		if id, err := strconv.ParseInt(names.Get(author), 10, 64); err == nil {
			ctx = context.WithValue(ctx, sessionWriterKey{}, id)
		}
		if args["author"], err = json.Marshal(author); err != nil {
			return nil, err
		}
		if call.Params.Arguments, err = json.Marshal(args); err != nil {
			return nil, err
		}
		return next(ctx, method, req)
	}
}
