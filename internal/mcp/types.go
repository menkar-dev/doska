package mcp

import (
	"context"
	"log"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/issue"
	"github.com/menkar-dev/doska/internal/store"
)

// typeList is nil while the types are the standard ones.
func typeList(ctx context.Context, st *store.Store) *strings.Replacer {
	types, err := st.Types(ctx)
	if err != nil {
		if !i18n.Abandoned(ctx, err) {
			log.Printf("MCP: issue types: %v", err)
		}
		return nil
	}
	list := strings.Join(issue.ProjectTypes{}.Filter(types).Keys(), ", ")
	if list == standardTypes {
		return nil
	}
	return strings.NewReplacer(standardTypes, list)
}

func withTypes(st *store.Store, text string) string {
	if r := typeList(context.Background(), st); r != nil {
		return r.Replace(text)
	}
	return text
}

func describeTypes(st *store.Store) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if !ok || err != nil {
				return res, err
			}
			r := typeList(ctx, st)
			if r == nil {
				return res, err
			}
			out := *list
			out.Tools = make([]*mcp.Tool, len(list.Tools))
			for i, t := range list.Tools {
				c := *t
				c.Description = r.Replace(c.Description)
				if sch, ok := c.InputSchema.(*jsonschema.Schema); ok {
					sch = sch.CloneSchemas()
					expandSchema(sch, r)
					c.InputSchema = sch
				}
				out.Tools[i] = &c
			}
			return &out, nil
		}
	}
}
