package schema

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"

	"cuelang.org/go/cue/ast"
	"cuelang.org/go/cue/literal"
	"cuelang.org/go/cue/parser"
	"cuelang.org/go/cue/token"
)

// FromCRD returns the schema a decoded CustomResourceDefinition gives the
// objects of one of its versions, or nil.
func (r Release) FromCRD(crd any, version string) (*Schema, error) {
	b, err := json.Marshal(crd)
	if err != nil {
		return nil, err
	}
	var d struct {
		Spec struct {
			Versions []struct {
				Name   string
				Schema struct {
					OpenAPIV3Schema *Schema `json:"openAPIV3Schema"`
				}
			}
		}
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, err
	}
	for _, v := range d.Spec.Versions {
		if v.Name == version && v.Schema.OpenAPIV3Schema != nil {
			return r.custom(v.Schema.OpenAPIV3Schema), nil
		}
	}
	return nil, nil
}

// FromCUE returns the schema the definition of kind in a file vendored by
// rasm or timoni describes, or nil if the file has none. Whatever the
// generator writes that a check has no use for is read as "anything".
//
// It reads the syntax and not the value: a CRD's oneOf and anyOf become
// matchN calls, beside which CUE leaves the struct open, but the struct
// itself still names every field the CRD has.
func (r Release) FromCUE(file, kind string) (*Schema, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	f, err := parser.ParseFile(file, src)
	if err != nil {
		return nil, err
	}
	defs := map[string]*Schema{}
	for _, d := range f.Decls {
		if fd, ok := d.(*ast.Field); ok {
			if id, ok := fd.Label.(*ast.Ident); ok && strings.HasPrefix(id.Name, "#") {
				defs[id.Name] = fromExpr(fd.Value)
			}
		}
	}
	s := defs["#"+kind]
	if s == nil {
		return nil, nil
	}
	s.defs = func(name string) *Schema { return defs[name] }
	return r.custom(s), nil
}

func (s *Schema) any() bool {
	return s.Ref == "" && s.Type == "" && !s.IntOrString && len(s.Enum) == 0
}

func fromExpr(e ast.Expr) *Schema {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return fromExpr(e.X)
	case *ast.StructLit:
		return fromStruct(e)
	case *ast.ListLit:
		s := &Schema{Type: "array"}
		if len(e.Elts) == 1 {
			if el, ok := e.Elts[0].(*ast.Ellipsis); ok && el.Type != nil {
				s.Items = fromExpr(el.Type)
			}
		}
		return s
	case *ast.BasicLit:
		return fromLiteral(e)
	case *ast.Ident:
		switch {
		case strings.HasPrefix(e.Name, "#"):
			return &Schema{Ref: e.Name}
		case e.Name == "string", e.Name == "bytes":
			return &Schema{Type: "string"}
		case e.Name == "bool":
			return &Schema{Type: "boolean"}
		case e.Name == "number", strings.HasPrefix(e.Name, "float"):
			return &Schema{Type: "number"}
		case e.Name == "int", e.Name == "uint", strings.HasPrefix(e.Name, "int"), strings.HasPrefix(e.Name, "uint"):
			return &Schema{Type: "integer"}
		}
	case *ast.UnaryExpr:
		switch e.Op {
		case token.MUL:
			return fromExpr(e.X)
		case token.MAT, token.NMAT:
			return &Schema{Type: "string"}
		}
	case *ast.CallExpr:
		if sel, ok := e.Fun.(*ast.SelectorExpr); ok {
			if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "strings" {
				return &Schema{Type: "string"}
			}
		}
	case *ast.BinaryExpr:
		switch e.Op {
		case token.AND:
			return both(fromExpr(e.X), fromExpr(e.Y))
		case token.OR:
			return either(e)
		}
	}
	return &Schema{}
}

func fromLiteral(e *ast.BasicLit) *Schema {
	switch e.Kind {
	case token.STRING:
		if s, err := literal.Unquote(e.Value); err == nil {
			return &Schema{Type: "string", Enum: []any{s}}
		}
	case token.INT:
		if n, err := strconv.ParseInt(e.Value, 10, 64); err == nil {
			return &Schema{Type: "integer", Enum: []any{n}}
		}
	case token.TRUE, token.FALSE:
		return &Schema{Type: "boolean"}
	}
	return &Schema{}
}

func fromStruct(st *ast.StructLit) *Schema {
	s := &Schema{Type: "object"}
	var embedded *Schema
	for _, el := range st.Elts {
		switch el := el.(type) {
		case *ast.Ellipsis:
			s.Preserve = true
		case *ast.EmbedDecl:
			x := fromExpr(el.Expr)
			if embedded != nil {
				x = both(embedded, x)
			}
			embedded = x
		case *ast.Field:
			if _, pattern := el.Label.(*ast.ListLit); pattern {
				s.Additional = &Additional{*fromExpr(el.Value)}
				continue
			}
			name, _, err := ast.LabelName(el.Label)
			if err != nil {
				s.Preserve = true
				continue
			}
			if s.Properties == nil {
				s.Properties = map[string]*Schema{}
			}
			s.Properties[name] = fromExpr(el.Value)
			if el.Constraint == token.NOT {
				s.Required = append(s.Required, name)
			}
		}
	}
	if embedded == nil {
		return s
	}
	if len(s.Properties) == 0 && s.Additional == nil {
		return embedded // `{string}`, as the generator writes a constrained scalar
	}
	return both(s, embedded)
}

// both is a & b: whichever says more.
func both(a, b *Schema) *Schema {
	switch {
	case a.any():
		return b
	case b.any():
		return a
	case a.Type == "object" && b.Type == "object" && a.Ref == "" && b.Ref == "":
		m := *a
		m.Properties = map[string]*Schema{}
		for k, p := range a.Properties {
			m.Properties[k] = p
		}
		for k, p := range b.Properties {
			if have, dup := m.Properties[k]; dup {
				p = both(have, p)
			}
			m.Properties[k] = p
		}
		m.Required = append(append([]string(nil), a.Required...), b.Required...)
		m.Preserve = a.Preserve || b.Preserve
		if m.Additional == nil {
			m.Additional = b.Additional
		}
		return &m
	case a.Type == "array" && b.Type == "array":
		if a.Items == nil {
			return b
		}
		return a
	case a.Ref != "" || b.Ref != "", a.Type != b.Type:
		return &Schema{} // not something the generator writes
	case len(a.Enum) == 0:
		return b
	}
	return a
}

// either is a disjunction: an enum, an int or string, a nullable type, or
// else anything.
func either(e *ast.BinaryExpr) *Schema {
	if isNull(e.X) {
		return fromExpr(e.Y)
	}
	if isNull(e.Y) {
		return fromExpr(e.X)
	}
	a, b := fromExpr(e.X), fromExpr(e.Y)
	scalar := func(s *Schema) bool {
		return s.IntOrString || s.Type == "string" || s.Type == "integer" || s.Type == "number"
	}
	switch {
	case a.Ref != "" || b.Ref != "":
	case a.Type != "" && a.Type == b.Type && len(a.Enum) > 0 && len(b.Enum) > 0:
		return &Schema{Type: a.Type, Enum: append(append([]any(nil), a.Enum...), b.Enum...)}
	case a.Type == b.Type && scalar(a), a.Type == b.Type && a.Type == "boolean":
		return &Schema{Type: a.Type}
	case scalar(a) && scalar(b):
		return &Schema{IntOrString: true}
	}
	// `T | *default`: the default is one of T's values.
	if d, ok := e.Y.(*ast.UnaryExpr); ok && d.Op == token.MUL {
		return a
	}
	if d, ok := e.X.(*ast.UnaryExpr); ok && d.Op == token.MUL {
		return b
	}
	return &Schema{}
}

func isNull(e ast.Expr) bool {
	l, ok := e.(*ast.BasicLit)
	return ok && l.Kind == token.NULL
}
