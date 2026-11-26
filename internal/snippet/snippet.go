// Package snippet stores reusable, parameterized command templates as a plain
// JSON document next to settings.json. Snippets never contain credentials:
// v1 persists plaintext only, so a body flagged Sensitive is rejected rather
// than silently written unencrypted.
package snippet

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	// MaxSnippets bounds the total number of stored snippets.
	MaxSnippets = 500
	// MaxBody bounds a single snippet body in bytes.
	MaxBody = 8 << 10
	// MaxName bounds the snippet name in bytes.
	MaxName = 128
	// MaxDescription bounds the description in bytes.
	MaxDescription = 512
	// MaxVariables bounds the declared variables per snippet.
	MaxVariables = 16
	// MaxVarName bounds a variable name in bytes.
	MaxVarName = 32
	// MaxVarOptions bounds the options on one variable.
	MaxVarOptions = 32
	// MaxVarOption bounds one option value in bytes.
	MaxVarOption = 256
	// MaxTags bounds the tags per snippet.
	MaxTags = 16
	// MaxTag bounds one tag in bytes.
	MaxTag = 64
	// MaxGroup bounds the group name in bytes.
	MaxGroup = 64
	// MaxDocumentSize bounds the whole snippets document in bytes, both on disk
	// and when importing an external file.
	MaxDocumentSize = 4 << 20
)

var (
	// ErrNotFound means no snippet has the requested ID.
	ErrNotFound = errors.New("snippet: not found")
	// ErrTooManySnippets means the total limit was reached.
	ErrTooManySnippets = errors.New("snippet: too many snippets")
	// ErrInvalidSnippet means a field failed validation.
	ErrInvalidSnippet = errors.New("snippet: invalid snippet")
	// ErrUnsupportedSchema means the document version is not understood.
	ErrUnsupportedSchema = errors.New("snippet: unsupported schema version")
	// ErrDuplicateID means create was called with an ID that already exists.
	ErrDuplicateID = errors.New("snippet: duplicate id")
)

// Scope controls which hosts a snippet is offered for.
type Scope string

const (
	// ScopeGlobal makes a snippet available on every host.
	ScopeGlobal Scope = "global"
	// ScopeTag limits a snippet to hosts carrying ScopeRef as a tag.
	ScopeTag Scope = "tag"
	// ScopeHost limits a snippet to the host whose ID is ScopeRef.
	ScopeHost Scope = "host"
)

// Var declares one template variable and how it is presented.
type Var struct {
	Name     string   `json:"name"`
	Default  string   `json:"default,omitempty"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Snippet is a reusable command template. Body may reference variables as
// ${name} or ${name:-default}; substitution happens locally in the frontend.
type Snippet struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Body        string   `json:"body"`
	Variables   []Var    `json:"variables,omitempty"`
	Group       string   `json:"group,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Scope       Scope    `json:"scope"`
	ScopeRef    string   `json:"scope_ref,omitempty"`
	Risk        string   `json:"risk,omitempty"`
	Sensitive   bool     `json:"sensitive,omitempty"`
	Order       int      `json:"order"`
	CreatedAt   int64    `json:"created_at"`
	UpdatedAt   int64    `json:"updated_at"`
	UseCount    int      `json:"use_count"`
}

var varNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// normalize validates and canonicalizes a snippet. It returns a copy; the
// caller owns timestamps and IDs.
func normalize(s Snippet) (Snippet, error) {
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	s.Group = strings.TrimSpace(s.Group)
	s.ScopeRef = strings.TrimSpace(s.ScopeRef)
	s.Risk = strings.TrimSpace(s.Risk)

	if s.Name == "" {
		return Snippet{}, fmt.Errorf("%w: name is required", ErrInvalidSnippet)
	}
	if len(s.Name) > MaxName {
		return Snippet{}, fmt.Errorf("%w: name exceeds %d bytes", ErrInvalidSnippet, MaxName)
	}
	if strings.TrimSpace(s.Body) == "" {
		return Snippet{}, fmt.Errorf("%w: body is required", ErrInvalidSnippet)
	}
	if len(s.Body) > MaxBody {
		return Snippet{}, fmt.Errorf("%w: body exceeds %d bytes", ErrInvalidSnippet, MaxBody)
	}
	if len(s.Description) > MaxDescription {
		return Snippet{}, fmt.Errorf("%w: description exceeds %d bytes", ErrInvalidSnippet, MaxDescription)
	}
	if len(s.Group) > MaxGroup {
		return Snippet{}, fmt.Errorf("%w: group exceeds %d bytes", ErrInvalidSnippet, MaxGroup)
	}
	if s.Sensitive {
		return Snippet{}, fmt.Errorf("%w: sensitive snippets require vault storage, which is not available yet", ErrInvalidSnippet)
	}

	switch s.Scope {
	case "":
		s.Scope = ScopeGlobal
	case ScopeGlobal:
		// ScopeRef is ignored for global snippets.
		s.ScopeRef = ""
	case ScopeTag, ScopeHost:
		if s.ScopeRef == "" {
			return Snippet{}, fmt.Errorf("%w: %s scope requires a reference", ErrInvalidSnippet, s.Scope)
		}
	default:
		return Snippet{}, fmt.Errorf("%w: unknown scope %q", ErrInvalidSnippet, s.Scope)
	}

	vars, err := normalizeVars(s.Variables)
	if err != nil {
		return Snippet{}, err
	}
	s.Variables = vars

	tags, err := normalizeTags(s.Tags)
	if err != nil {
		return Snippet{}, err
	}
	s.Tags = tags

	if s.Order < 0 {
		s.Order = 0
	}
	if s.UseCount < 0 {
		s.UseCount = 0
	}
	return s, nil
}

func normalizeVars(vars []Var) ([]Var, error) {
	if len(vars) > MaxVariables {
		return nil, fmt.Errorf("%w: at most %d variables", ErrInvalidSnippet, MaxVariables)
	}
	if len(vars) == 0 {
		return nil, nil
	}

	seen := make(map[string]bool, len(vars))
	out := make([]Var, 0, len(vars))
	for _, v := range vars {
		name := strings.TrimSpace(v.Name)
		if !varNamePattern.MatchString(name) || len(name) > MaxVarName {
			return nil, fmt.Errorf("%w: invalid variable name %q", ErrInvalidSnippet, name)
		}
		if seen[name] {
			return nil, fmt.Errorf("%w: duplicate variable %q", ErrInvalidSnippet, name)
		}
		seen[name] = true

		if len(v.Options) > MaxVarOptions {
			return nil, fmt.Errorf("%w: variable %q has too many options", ErrInvalidSnippet, name)
		}
		options := make([]string, 0, len(v.Options))
		for _, opt := range v.Options {
			if len(opt) > MaxVarOption {
				return nil, fmt.Errorf("%w: variable %q option too long", ErrInvalidSnippet, name)
			}
			options = append(options, opt)
		}

		out = append(out, Var{
			Name:     name,
			Default:  v.Default,
			Options:  options,
			Required: v.Required,
		})
	}
	return out, nil
}

func normalizeTags(tags []string) ([]string, error) {
	if len(tags) == 0 {
		return nil, nil
	}
	if len(tags) > MaxTags {
		return nil, fmt.Errorf("%w: at most %d tags", ErrInvalidSnippet, MaxTags)
	}
	seen := make(map[string]bool, len(tags))
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag == "" {
			continue
		}
		if len(tag) > MaxTag {
			return nil, fmt.Errorf("%w: tag %q exceeds %d bytes", ErrInvalidSnippet, tag, MaxTag)
		}
		key := strings.ToLower(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tag)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// sortSnippets orders snippets by explicit order, then name, then ID.
func sortSnippets(items []Snippet) {
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Order != items[j].Order {
			return items[i].Order < items[j].Order
		}
		if byName := strings.Compare(strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)); byName != 0 {
			return byName < 0
		}
		return items[i].ID < items[j].ID
	})
}
