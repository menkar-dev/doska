package mcp

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/menkar-dev/doska/internal/i18n"
	"github.com/menkar-dev/doska/internal/jql"
	"github.com/menkar-dev/doska/internal/service"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tools whose "fields" argument takes values of custom fields.
var customValueTools = map[string]bool{"create_task": true, "update_task": true, "bulk_update": true}

const (
	maxListedOptions  = 8
	maxListedProjects = 3
	// every agent pays for the text in every session
	maxFieldList = 600
)

// describeFields names the custom fields in the listed schemas. It is read per listing, so a new field needs no restart.
func describeFields(svc *service.Service) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			res, err := next(ctx, method, req)
			list, ok := res.(*mcp.ListToolsResult)
			if !ok || err != nil {
				return res, err
			}
			defs, derr := svc.Fields().Registry(ctx, false)
			if derr != nil {
				if !i18n.Abandoned(ctx, derr) {
					log.Printf("MCP: custom fields for tools/list: %v", derr)
				}
				return res, err
			}
			text := fieldList(defs)
			if text == "" {
				return res, err
			}
			out := *list
			out.Tools = make([]*mcp.Tool, len(list.Tools))
			for i, t := range list.Tools {
				out.Tools[i] = withFieldList(t, text)
			}
			return &out, nil
		}
	}
}

// withFieldList returns a copy: the registered schema is shared by every listing.
func withFieldList(t *mcp.Tool, text string) *mcp.Tool {
	sch, ok := t.InputSchema.(*jsonschema.Schema)
	if !customValueTools[t.Name] || !ok || sch.Properties["fields"] == nil {
		return t
	}
	c := *t
	sch = sch.CloneSchemas()
	sch.Properties["fields"].Description += ". Fields: " + text
	c.InputSchema = sch
	return &c
}

// fieldList is "cf_env (Environment, select: Prod | Stage); cf_team (Team, user)", empty without custom fields.
func fieldList(all []jql.ApiField) string {
	var parts []string
	size, left := 0, 0
	for _, f := range all {
		// a field of no project takes no value
		if f.Key == "" || f.Projects != nil && len(*f.Projects) == 0 {
			continue
		}
		var options []string
		for _, o := range f.Options {
			if !o.Archived {
				options = append(options, o.Name)
			}
		}
		if len(options) > maxListedOptions {
			options = append(options[:maxListedOptions], "…")
		}
		in := ""
		if f.Projects != nil {
			keys := *f.Projects
			in = ", only in " + strings.Join(keys[:min(len(keys), maxListedProjects)], ", ")
			if len(keys) > maxListedProjects {
				in += fmt.Sprintf(" +%d", len(keys)-maxListedProjects)
			}
		}
		s := fmt.Sprintf("%s (%s, %s%s", f.Key, f.Name, f.FieldType, in)
		if len(options) > 0 {
			s += ": " + strings.Join(options, " | ")
		}
		s += ")"
		if size+len(s) > maxFieldList {
			// without the options it may still fit
			s = fmt.Sprintf("%s (%s, %s%s)", f.Key, f.Name, f.FieldType, in)
		}
		if size+len(s) > maxFieldList {
			left++
			continue
		}
		size += len(s)
		parts = append(parts, s)
	}
	out := strings.Join(parts, "; ")
	if left > 0 {
		out = strings.TrimPrefix(fmt.Sprintf("%s; %d more — get_fields (?tools=all) lists them", out, left), "; ")
	}
	return out
}
