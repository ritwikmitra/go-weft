package main

import (
	"fmt"
	"strings"

	"google.golang.org/genproto/googleapis/api/annotations"
	"google.golang.org/protobuf/compiler/protogen"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// route is one HTTP binding of one method.
type route struct {
	method   string
	path     string // net/http pattern path
	body     string
	pathVars []pathVar
}

type pathVar struct {
	field    string
	segments []string
}

// httpRules returns m's google.api.http rule and its additional bindings,
// or nil when m has none.
func httpRules(m *protogen.Method) []*annotations.HttpRule {
	opts := m.Desc.Options()
	if opts == nil || !proto.HasExtension(opts, annotations.E_Http) {
		return nil
	}
	rule, _ := proto.GetExtension(opts, annotations.E_Http).(*annotations.HttpRule)
	if rule == nil {
		return nil
	}
	return append([]*annotations.HttpRule{rule}, rule.GetAdditionalBindings()...)
}

// toRoutes converts each rule of m into a route.
func toRoutes(m *protogen.Method, rules []*annotations.HttpRule) ([]route, error) {
	var rs []route
	for _, rule := range rules {
		r, err := toRoute(m, rule)
		if err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, nil
}

// toRoute converts one google.api.http rule into a ServeMux route, checking
// that the body field and every path variable exist on m's input message.
// response_body is not supported.
func toRoute(m *protogen.Method, rule *annotations.HttpRule) (route, error) {
	var method, tmpl string
	switch p := rule.GetPattern().(type) {
	case *annotations.HttpRule_Get:
		method, tmpl = "GET", p.Get
	case *annotations.HttpRule_Post:
		method, tmpl = "POST", p.Post
	case *annotations.HttpRule_Put:
		method, tmpl = "PUT", p.Put
	case *annotations.HttpRule_Patch:
		method, tmpl = "PATCH", p.Patch
	case *annotations.HttpRule_Delete:
		method, tmpl = "DELETE", p.Delete
	case *annotations.HttpRule_Custom:
		method, tmpl = strings.ToUpper(p.Custom.GetKind()), p.Custom.GetPath()
	default:
		return route{}, fmt.Errorf("http rule has no pattern")
	}
	if rule.GetResponseBody() != "" {
		return route{}, fmt.Errorf("response_body is not supported yet")
	}
	in := m.Input.Desc
	body := rule.GetBody()
	if body != "" && body != "*" && in.Fields().ByName(protoreflect.Name(body)) == nil {
		return route{}, fmt.Errorf("body field %q not found in %s", body, in.FullName())
	}
	path, vars, err := parseTemplate(tmpl)
	if err != nil {
		return route{}, fmt.Errorf("path %q: %w", tmpl, err)
	}
	for _, v := range vars {
		if err := checkFieldPath(in, v.field); err != nil {
			return route{}, fmt.Errorf("path %q: %w", tmpl, err)
		}
	}
	return route{method: method, path: path, body: body, pathVars: vars}, nil
}

// parseTemplate converts a google.api.http path template into a net/http
// ServeMux path and the path-variable bindings. Variables must be whole
// path segments, and a {field=**} variable must end the template.
func parseTemplate(t string) (string, []pathVar, error) {
	if !strings.HasPrefix(t, "/") {
		return "", nil, fmt.Errorf("must start with /")
	}
	var out strings.Builder
	var vars []pathVar
	tp := templateParser{used: map[string]bool{}}
	rest := t
	for rest != "" {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			out.WriteString(rest)
			break
		}
		lit := rest[:i]
		out.WriteString(lit)
		j := strings.IndexByte(rest, '}')
		if j < i {
			return "", nil, fmt.Errorf("unbalanced braces")
		}
		if lit != "" && !strings.HasSuffix(lit, "/") {
			return "", nil, fmt.Errorf("variables must be whole path segments")
		}
		inner := rest[i+1 : j]
		rest = rest[j+1:]
		if rest != "" && rest[0] != '/' {
			return "", nil, fmt.Errorf("variables must be whole path segments (custom verbs after a variable are not supported)")
		}
		segs, pv, err := tp.variable(inner, rest == "")
		if err != nil {
			return "", nil, err
		}
		out.WriteString(segs)
		vars = append(vars, pv)
	}
	return out.String(), vars, nil
}

// templateParser tracks the ServeMux wildcard names already used in one
// template, so every wildcard is unique.
type templateParser struct{ used map[string]bool }

// wildcard returns a new ServeMux wildcard name for field.
func (tp templateParser) wildcard(field string) string {
	base := strings.ReplaceAll(field, ".", "_")
	name := base
	for i := 0; tp.used[name]; i++ {
		name = fmt.Sprintf("%s_%d", base, i)
	}
	tp.used[name] = true
	return name
}

// variable converts the inside of one {field=pattern} variable ("field"
// alone means "field=*") into its ServeMux path segments and its binding.
// atEnd reports whether the variable ends the template, which ** requires.
func (tp templateParser) variable(inner string, atEnd bool) (string, pathVar, error) {
	field, pattern, hasPattern := strings.Cut(inner, "=")
	if !hasPattern {
		pattern = "*"
	}
	pv := pathVar{field: field}
	parts := strings.Split(pattern, "/")
	segs := make([]string, 0, len(parts))
	for k, seg := range parts {
		switch seg {
		case "*":
			w := "{" + tp.wildcard(field) + "}"
			segs, pv.segments = append(segs, w), append(pv.segments, w)
		case "**":
			if !atEnd || k != len(parts)-1 {
				return "", pathVar{}, fmt.Errorf("** must be the last segment")
			}
			w := tp.wildcard(field)
			segs, pv.segments = append(segs, "{"+w+"...}"), append(pv.segments, "{"+w+"}")
		default:
			if seg == "" || strings.ContainsAny(seg, "{}*") {
				return "", pathVar{}, fmt.Errorf("invalid segment %q", seg)
			}
			segs, pv.segments = append(segs, seg), append(pv.segments, seg)
		}
	}
	return strings.Join(segs, "/"), pv, nil
}

// checkFieldPath checks that the dotted path names a singular field of md,
// through singular message fields.
func checkFieldPath(md protoreflect.MessageDescriptor, path string) error {
	parts := strings.Split(path, ".")
	for i, p := range parts {
		fd := md.Fields().ByName(protoreflect.Name(p))
		if fd == nil {
			return fmt.Errorf("field %q not found in %s", path, md.FullName())
		}
		if fd.IsList() || fd.IsMap() {
			return fmt.Errorf("field %q: repeated and map fields cannot be path variables", path)
		}
		if i < len(parts)-1 {
			if fd.Message() == nil {
				return fmt.Errorf("field %q: %s is not a message", path, p)
			}
			md = fd.Message()
		}
	}
	return nil
}
