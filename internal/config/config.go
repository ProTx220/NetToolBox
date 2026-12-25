// Package config is the vendor-neutral description of a device's settings: a menu of pages, each
// page made of sections (a list of entries, a single settings object, a status table or an action),
// each section with typed fields. Drivers build it from what the device publishes (RutOS: its OpenAPI
// specification); the UI renders it without knowing the vendor.
package config

import (
	"errors"
	"fmt"
	"strings"
)

type Kind string

const (
	Collection Kind = "collection" // list of entries: add, edit, remove
	Single     Kind = "single"     // one settings object
	Status     Kind = "status"     // read-only data
	Action     Kind = "action"     // a command with optional parameters
)

type Option struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type Field struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Help  string `json:"help,omitempty"`
	// Type is the JSON type: string | integer | number | boolean | array | object.
	Type string `json:"type"`
	// Input is how to edit it: input | select | multiselect | switch | file.
	Input   string   `json:"input"`
	Format  string   `json:"format,omitempty"`
	Options []Option `json:"options,omitempty"`
	// Depends: shown when ANY condition holds; a condition holds when ALL its keys match
	// (a value, a list of values, "!x" for "not x", "" for empty).
	Depends        []map[string]any `json:"depends,omitempty"`
	RequireDepends []map[string]any `json:"requireDepends,omitempty"`
	Group          string           `json:"group,omitempty"`
	Default        any              `json:"default,omitempty"`
	Array          bool             `json:"array,omitempty"`
	ReadOnly       bool             `json:"readOnly,omitempty"`
	Required       bool             `json:"required,omitempty"`
	Secret         bool             `json:"secret,omitempty"`
	// BoolAsString: a switch whose values are "1" / "0" (RutOS is_bool) instead of true / false.
	BoolAsString bool `json:"boolAsString,omitempty"`
	// Upload: a file field whose file can be sent from here (see Section.FileUpload and BodyType).
	Upload bool `json:"upload,omitempty"`
}

// Param is a path parameter of a nested section ({id} of /modbus/client/tcp/{id}/requests/config):
// its values are the entries of another section.
type Param struct {
	Name   string `json:"name"`
	Label  string `json:"label"`
	Source string `json:"source"` // path of the section listing the values
	Field  string `json:"field"`  // field of those entries holding the value
}

type Section struct {
	Path        string   `json:"path"` // template, may contain {params}
	Title       string   `json:"title"`
	Kind        Kind     `json:"kind"`
	Methods     []string `json:"methods"`
	ItemPath    string   `json:"itemPath,omitempty"` // Collection: path of one entry ("…/config/{id}")
	ItemMethods []string `json:"itemMethods,omitempty"`
	Params      []Param  `json:"params,omitempty"`
	AllOptions  bool     `json:"allOptions,omitempty"` // GET supports ?all_options=1
	BodyType    string   `json:"bodyType,omitempty"`   // json | multipart
	// FileUpload: how the files of file fields are stored, each with its own multipart POST
	// (option = field, file = the file): to the entry ("item") or to the section itself ("self").
	FileUpload string  `json:"fileUpload,omitempty"`
	Fields     []Field `json:"fields"`
	// Fields of the action's parameters (Kind == Action).
	Download bool `json:"download,omitempty"` // the answer is a file
}

type Page struct {
	Path     []string  `json:"path"` // menu path
	Title    string    `json:"title"`
	Sections []Section `json:"sections"`
}

type Node struct {
	Title    string   `json:"title"`
	Path     []string `json:"path"`
	Children []*Node  `json:"children,omitempty"`
	Page     bool     `json:"page,omitempty"` // has sections of its own
}

// SearchEntry lets the UI find pages by title and by field name ("MTU", "APN").
type SearchEntry struct {
	Path   []string `json:"path"`
	Fields []string `json:"fields"`
}

type Tree struct {
	Source string        `json:"source"` // "RutOS API 1.12 (firmware 7.20)"
	Root   Node          `json:"root"`
	Search []SearchEntry `json:"search"`
}

// FieldError ties a device's validation message to a field.
type FieldError struct {
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// WriteError is a rejected change, with per-field messages when the device gives them.
type WriteError struct {
	Message string       `json:"message"`
	Fields  []FieldError `json:"fields,omitempty"`
}

func (e *WriteError) Error() string {
	if len(e.Fields) == 0 {
		return e.Message
	}
	parts := make([]string, 0, len(e.Fields))
	for _, f := range e.Fields {
		if f.Field != "" {
			parts = append(parts, fmt.Sprintf("%s: %s", f.Field, f.Message))
		} else {
			parts = append(parts, f.Message)
		}
	}
	return strings.Join(parts, "; ")
}

// ErrNotInstalled: the device has this page in its menu but not the package behind it.
var ErrNotInstalled = errors.New("not installed on this device")

func PathKey(p []string) string { return strings.Join(p, "/") }
