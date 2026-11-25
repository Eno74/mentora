package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Schema declares the shape of a tool input or of a job's final result. It is
// the small part of JSON Schema every supported provider accepts in a tool
// definition; objects never allow properties that are not declared.
//
// MaxLength and MaxItems are checked here but not sent to the model: providers
// differ in which length keywords they accept (DeepSeek's strict mode rejects
// both). State such limits in Description so the model knows them.
type Schema struct {
	Type        string            `json:"type"` // object, string, array, integer, number, boolean
	Description string            `json:"description,omitempty"`
	Properties  map[string]Schema `json:"properties,omitempty"`
	Required    []string          `json:"required,omitempty"`
	Items       *Schema           `json:"items,omitempty"`
	Enum        []string          `json:"enum,omitempty"`
	MaxLength   int               `json:"-"` // strings, in characters; 0 means no limit
	MaxItems    int               `json:"-"` // arrays; 0 means no limit
}

func (s Schema) MarshalJSON() ([]byte, error) {
	type plain Schema
	if s.Type != "object" {
		return json.Marshal(plain(s))
	}
	return json.Marshal(struct {
		plain
		AdditionalProperties bool `json:"additionalProperties"`
	}{plain: plain(s)})
}

// Validate reports why raw does not match the schema, in words a model can act
// on, or nil.
func (s Schema) Validate(raw json.RawMessage) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return fmt.Errorf("not valid JSON")
	}
	if dec.More() {
		return fmt.Errorf("more than one JSON value")
	}
	return s.check(v, "")
}

func (s Schema) check(v any, path string) error {
	at := func(format string, args ...any) error {
		where := path
		if where == "" {
			where = "value"
		}
		return fmt.Errorf(where+" "+format, args...)
	}
	switch s.Type {
	case "object":
		obj, ok := v.(map[string]any)
		if !ok {
			return at("must be an object")
		}
		for _, name := range s.Required {
			if _, ok := obj[name]; !ok {
				return fmt.Errorf("%s is required", join(path, name))
			}
		}
		// Sorted so the same input always gives the same message.
		names := make([]string, 0, len(obj))
		for name := range obj {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			prop, ok := s.Properties[name]
			if !ok {
				return fmt.Errorf("%s is not a known property", join(path, clip(name)))
			}
			if err := prop.check(obj[name], join(path, name)); err != nil {
				return err
			}
		}
	case "string":
		str, ok := v.(string)
		if !ok {
			return at("must be a string")
		}
		if s.MaxLength > 0 && utf8.RuneCountInString(str) > s.MaxLength {
			return at("must be at most %d characters", s.MaxLength)
		}
		if len(s.Enum) > 0 {
			for _, allowed := range s.Enum {
				if str == allowed {
					return nil
				}
			}
			return at("must be one of: %s", strings.Join(s.Enum, ", "))
		}
	case "array":
		arr, ok := v.([]any)
		if !ok {
			return at("must be an array")
		}
		if s.MaxItems > 0 && len(arr) > s.MaxItems {
			return at("must have at most %d items", s.MaxItems)
		}
		if s.Items != nil {
			for i, item := range arr {
				if err := s.Items.check(item, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return at("must be an integer")
		}
		if _, err := n.Int64(); err != nil {
			return at("must be an integer")
		}
	case "number":
		if _, ok := v.(json.Number); !ok {
			return at("must be a number")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return at("must be true or false")
		}
	default:
		return fmt.Errorf("schema type %q is not supported", s.Type)
	}
	return nil
}

func join(path, name string) string {
	if path == "" {
		return name
	}
	return path + "." + name
}

// clip bounds a model-chosen name before it is echoed back in an error.
func clip(s string) string {
	const limit = 40
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	return string([]rune(s)[:limit]) + "…"
}
