//
//  Copyright 2026 The InfiniFlow Authors. All Rights Reserved.
//
//  Licensed under the Apache License, Version 2.0 (the "License");
//  you may not use this file except in compliance with the License.
//  You may obtain a copy of the License at
//
//      http://www.apache.org/licenses/LICENSE-2.0
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the License is distributed on an "AS IS" BASIS,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the License for the specific language governing permissions and
//  limitations under the License.
//

package openapi

import (
	"encoding/json"
	"math"
	"mime/multipart"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// AuthType identifies the authentication scheme required by an endpoint.
type AuthType string

const (
	AuthNone   AuthType = ""
	AuthBearer AuthType = "BearerAuth"
	AuthBeta   AuthType = "BetaAuth"
)

// Document represents an OpenAPI 3.0.3 root document.
type Document struct {
	OpenAPI    string               `json:"openapi"`
	Info       Info                 `json:"info"`
	Paths      map[string]*PathItem `json:"paths"`
	Components *Components          `json:"components,omitempty"`
}

// Info holds API metadata.
type Info struct {
	Title       string `json:"title"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
}

// Components holds reusable schemas and security schemes.
type Components struct {
	Schemas         map[string]*Schema         `json:"schemas,omitempty"`
	SecuritySchemes map[string]*SecurityScheme `json:"securitySchemes,omitempty"`
}

// SecurityScheme describes an OpenAPI security scheme.
type SecurityScheme struct {
	Type         string `json:"type"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
	Description  string `json:"description,omitempty"`
}

// PathItem describes operations available on a single path.
type PathItem struct {
	Get     *Operation `json:"get,omitempty"`
	Post    *Operation `json:"post,omitempty"`
	Put     *Operation `json:"put,omitempty"`
	Patch   *Operation `json:"patch,omitempty"`
	Delete  *Operation `json:"delete,omitempty"`
	Options *Operation `json:"options,omitempty"`
	Head    *Operation `json:"head,omitempty"`
}

// Operation describes a single HTTP operation on a path.
type Operation struct {
	Summary     string                `json:"summary,omitempty"`
	Description string                `json:"description,omitempty"`
	Tags        []string              `json:"tags,omitempty"`
	Parameters  []*Parameter          `json:"parameters,omitempty"`
	RequestBody *RequestBody          `json:"requestBody,omitempty"`
	Responses   map[string]*Response  `json:"responses"`
	Security    []map[string][]string `json:"security,omitempty"`
}

// Parameter describes a path, query, or header parameter.
type Parameter struct {
	Name        string  `json:"name"`
	In          string  `json:"in"`
	Description string  `json:"description,omitempty"`
	Required    bool    `json:"required,omitempty"`
	Schema      *Schema `json:"schema"`
}

// RequestBody describes a request payload.
type RequestBody struct {
	Description string                `json:"description,omitempty"`
	Required    bool                  `json:"required,omitempty"`
	Content     map[string]*MediaType `json:"content"`
}

// MediaType holds a schema for a specific MIME type.
type MediaType struct {
	Schema *Schema `json:"schema"`
}

// Response describes an HTTP response.
type Response struct {
	Description string                `json:"description"`
	Content     map[string]*MediaType `json:"content,omitempty"`
}

// Schema is a subset of OpenAPI 3.0 / JSON Schema.
type Schema struct {
	Type                 string             `json:"type,omitempty"`
	Format               string             `json:"format,omitempty"`
	Description          string             `json:"description,omitempty"`
	Example              any                `json:"example,omitempty"`
	Properties           map[string]*Schema `json:"properties,omitempty"`
	Required             []string           `json:"required,omitempty"`
	Items                *Schema            `json:"items,omitempty"`
	AdditionalProperties *Schema            `json:"additionalProperties,omitempty"`
	Minimum              *float64           `json:"minimum,omitempty"`
	Maximum              *float64           `json:"maximum,omitempty"`
	Nullable             bool               `json:"nullable,omitempty"`
}

// Registry collects OpenAPI operations for a router instance.
type Registry struct {
	mu      sync.RWMutex
	title   string
	version string
	paths   map[string]*PathItem
}

// NewRegistry creates an empty OpenAPI registry.
func NewRegistry(title, version string) *Registry {
	return &Registry{
		title:   title,
		version: version,
		paths:   make(map[string]*PathItem),
	}
}

// ConvertGinPath converts Gin path parameters (:id, *filepath) to OpenAPI ({id}, {filepath}).
func ConvertGinPath(ginPath string) string {
	parts := strings.Split(ginPath, "/")
	for i, part := range parts {
		if strings.HasPrefix(part, ":") || strings.HasPrefix(part, "*") {
			parts[i] = "{" + part[1:] + "}"
		}
	}
	return strings.Join(parts, "/")
}

// RegisterOperation stores an operation under the OpenAPI-converted path and HTTP method.
func (r *Registry) RegisterOperation(method, ginPath string, op *Operation) {
	if r == nil || op == nil {
		return
	}
	path := ConvertGinPath(ginPath)
	r.mu.Lock()
	defer r.mu.Unlock()

	item, ok := r.paths[path]
	if !ok {
		item = &PathItem{}
		r.paths[path] = item
	}
	switch strings.ToUpper(method) {
	case http.MethodGet:
		item.Get = op
	case http.MethodPost:
		item.Post = op
	case http.MethodPut:
		item.Put = op
	case http.MethodPatch:
		item.Patch = op
	case http.MethodDelete:
		item.Delete = op
	case http.MethodOptions:
		item.Options = op
	case http.MethodHead:
		item.Head = op
	}
}

// BuildDocument constructs an OpenAPI 3.0.3 Document snapshot.
func (r *Registry) BuildDocument() *Document {
	r.mu.RLock()
	defer r.mu.RUnlock()

	pathsCopy := make(map[string]*PathItem, len(r.paths))
	for k, v := range r.paths {
		cp := *v
		pathsCopy[k] = &cp
	}

	return &Document{
		OpenAPI: "3.0.3",
		Info: Info{
			Title:   r.title,
			Version: r.version,
		},
		Paths: pathsCopy,
		Components: &Components{
			Schemas: map[string]*Schema{
				"APIResponse": {
					Type: "object",
					Properties: map[string]*Schema{
						"code":    {Type: "integer", Description: "Application status code (0 = success)"},
						"message": {Type: "string", Description: "Human-readable status message"},
						"data":    {Type: "object", Description: "Response payload", Nullable: true},
					},
					Required: []string{"code", "message"},
				},
			},
			SecuritySchemes: map[string]*SecurityScheme{
				string(AuthBearer): {
					Type:         "http",
					Scheme:       "bearer",
					BearerFormat: "JWT or API Key",
					Description:  "User session JWT or API key passed as Authorization: Bearer <token>.",
				},
				string(AuthBeta): {
					Type:         "http",
					Scheme:       "bearer",
					BearerFormat: "Beta Token",
					Description:  "Shared bot/SDK beta token passed as Authorization: Bearer <beta_token>.",
				},
			},
		},
	}
}

// JSON returns the deterministic JSON encoding of the OpenAPI document.
func (r *Registry) JSON() ([]byte, error) {
	return json.MarshalIndent(r.BuildDocument(), "", "  ")
}

// EnvelopeSchema wraps a response data schema in RAGFlow's standard {code, message, data} envelope.
func EnvelopeSchema(dataSchema *Schema) *Schema {
	props := map[string]*Schema{
		"code":    {Type: "integer", Description: "Application status code (0 = success)"},
		"message": {Type: "string", Description: "Human-readable status message"},
	}
	if dataSchema != nil {
		props["data"] = dataSchema
	}
	return &Schema{
		Type:       "object",
		Properties: props,
		Required:   []string{"code", "message"},
	}
}

// Mount registers GET /openapi.json and GET /docs on engine.
func (r *Registry) Mount(engine *gin.Engine) {
	engine.GET("/openapi.json", func(c *gin.Context) {
		data, err := r.JSON()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"code": 500, "message": "failed to build OpenAPI specification"})
			return
		}
		c.Data(http.StatusOK, "application/json; charset=utf-8", data)
	})

	engine.GET("/docs", func(c *gin.Context) {
		c.Header("Content-Security-Policy", "default-src 'self' https://unpkg.com; style-src 'self' 'unsafe-inline' https://unpkg.com; script-src 'self' 'unsafe-inline' https://unpkg.com; img-src 'self' data: https://unpkg.com")
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(swaggerUIHTML))
	})
}

const swaggerUIHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="UTF-8">
  <title>RAGFlow API Documentation</title>
  <link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://unpkg.com/swagger-ui-dist@5/swagger-ui-bundle.js"></script>
  <script>
    window.onload = function() {
      SwaggerUIBundle({
        url: "/openapi.json",
        dom_id: "#swagger-ui",
        deepLinking: true,
        presets: [SwaggerUIBundle.presets.apis]
      });
    };
  </script>
</body>
</html>
`

var (
	timeType       = reflect.TypeOf(time.Time{})
	fileHeaderType = reflect.TypeOf(multipart.FileHeader{})
)

// SchemaFor derives an OpenAPI Schema from a Go type.
func SchemaFor(t reflect.Type) *Schema {
	if t == nil {
		return &Schema{Type: "object", Nullable: true}
	}
	return schemaFor(t, make(map[reflect.Type]bool))
}

func schemaFor(t reflect.Type, visited map[reflect.Type]bool) *Schema {
	nullable := false
	for t.Kind() == reflect.Pointer {
		nullable = true
		t = t.Elem()
	}

	if t == timeType {
		return &Schema{Type: "string", Format: "date-time", Nullable: nullable}
	}
	if t == fileHeaderType {
		return &Schema{Type: "string", Format: "binary", Nullable: nullable}
	}

	switch t.Kind() {
	case reflect.Bool:
		return &Schema{Type: "boolean", Nullable: nullable}
	case reflect.String:
		return &Schema{Type: "string", Nullable: nullable}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		s := &Schema{Type: "integer", Format: "int32", Nullable: nullable}
		if minV, maxV, ok := intBounds(t.Kind()); ok {
			s.Minimum = &minV
			s.Maximum = &maxV
		}
		return s
	case reflect.Int64:
		return &Schema{Type: "integer", Format: "int64", Nullable: nullable}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		minV := float64(0)
		s := &Schema{Type: "integer", Format: "int32", Minimum: &minV, Nullable: nullable}
		if _, maxV, ok := intBounds(t.Kind()); ok {
			s.Maximum = &maxV
		}
		return s
	case reflect.Uint64:
		minV := float64(0)
		return &Schema{Type: "integer", Format: "int64", Minimum: &minV, Nullable: nullable}
	case reflect.Float32:
		return &Schema{Type: "number", Format: "float", Nullable: nullable}
	case reflect.Float64:
		return &Schema{Type: "number", Format: "double", Nullable: nullable}
	case reflect.Slice, reflect.Array:
		if t.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return &Schema{Type: "string", Format: "byte", Nullable: nullable}
		}
		return &Schema{Type: "array", Items: schemaFor(t.Elem(), visited), Nullable: nullable}
	case reflect.Map:
		return &Schema{
			Type:                 "object",
			AdditionalProperties: schemaFor(t.Elem(), visited),
			Nullable:             nullable,
		}
	case reflect.Struct:
		if visited[t] {
			return &Schema{Type: "object", Nullable: nullable}
		}
		visited[t] = true
		defer delete(visited, t)

		props := make(map[string]*Schema)
		var required []string
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			jsonName, skip := parseTagName(f.Tag.Get("json"), f.Name)
			if skip {
				continue
			}
			if f.Anonymous && f.Tag.Get("json") == "" {
				embedded := schemaFor(f.Type, visited)
				for k, v := range embedded.Properties {
					props[k] = v
				}
				required = append(required, embedded.Required...)
				continue
			}
			propSchema := schemaFor(f.Type, visited)
			applyOpenAPITag(propSchema, f.Tag.Get("openapi"))
			props[jsonName] = propSchema
			if hasRequiredTag(f.Tag.Get("binding")) {
				required = append(required, jsonName)
			}
		}
		return &Schema{
			Type:       "object",
			Properties: props,
			Required:   required,
			Nullable:   nullable,
		}
	default:
		return &Schema{Type: "object", Nullable: nullable}
	}
}

// RequestSpec holds the OpenAPI parameters and optional request body extracted from a request struct.
type RequestSpec struct {
	Parameters  []*Parameter
	RequestBody *RequestBody
	IsMultipart bool
	HasJSONBody bool
}

// ExtractRequestSpec inspects a typed request struct (using uri, query, form, json, binding, openapi tags)
// and produces its OpenAPI parameters and request body specification.
func ExtractRequestSpec(t reflect.Type) RequestSpec {
	var spec RequestSpec
	if t == nil {
		return spec
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return spec
	}

	jsonProps := make(map[string]*Schema)
	var jsonRequired []string
	formProps := make(map[string]*Schema)
	var formRequired []string

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}

		if uriTag := f.Tag.Get("uri"); uriTag != "" && uriTag != "-" {
			name, _ := parseTagName(uriTag, f.Name)
			s := SchemaFor(f.Type)
			applyOpenAPITag(s, f.Tag.Get("openapi"))
			spec.Parameters = append(spec.Parameters, &Parameter{
				Name:        name,
				In:          "path",
				Description: s.Description,
				Required:    true,
				Schema:      s,
			})
			continue
		}

		if queryTag := f.Tag.Get("query"); queryTag != "" && queryTag != "-" {
			name, _ := parseTagName(queryTag, f.Name)
			s := SchemaFor(f.Type)
			applyOpenAPITag(s, f.Tag.Get("openapi"))
			spec.Parameters = append(spec.Parameters, &Parameter{
				Name:        name,
				In:          "query",
				Description: s.Description,
				Required:    hasRequiredTag(f.Tag.Get("binding")),
				Schema:      s,
			})
			continue
		}

		if formTag := f.Tag.Get("form"); formTag != "" && formTag != "-" {
			name, _ := parseTagName(formTag, f.Name)
			if isFileHeaderType(f.Type) {
				spec.IsMultipart = true
			}
			s := SchemaFor(f.Type)
			applyOpenAPITag(s, f.Tag.Get("openapi"))
			formProps[name] = s
			if hasRequiredTag(f.Tag.Get("binding")) {
				formRequired = append(formRequired, name)
			}
			continue
		}

		if jsonTag := f.Tag.Get("json"); jsonTag != "" && jsonTag != "-" {
			name, _ := parseTagName(jsonTag, f.Name)
			spec.HasJSONBody = true
			s := SchemaFor(f.Type)
			applyOpenAPITag(s, f.Tag.Get("openapi"))
			jsonProps[name] = s
			if hasRequiredTag(f.Tag.Get("binding")) {
				jsonRequired = append(jsonRequired, name)
			}
		}
	}

	if spec.IsMultipart || len(formProps) > 0 {
		spec.IsMultipart = true
		spec.RequestBody = &RequestBody{
			Required: len(formRequired) > 0,
			Content: map[string]*MediaType{
				"multipart/form-data": {
					Schema: &Schema{
						Type:       "object",
						Properties: formProps,
						Required:   formRequired,
					},
				},
			},
		}
	} else if spec.HasJSONBody {
		spec.RequestBody = &RequestBody{
			Required: len(jsonRequired) > 0,
			Content: map[string]*MediaType{
				"application/json": {
					Schema: &Schema{
						Type:       "object",
						Properties: jsonProps,
						Required:   jsonRequired,
					},
				},
			},
		}
	}

	return spec
}

func isFileHeaderType(t reflect.Type) bool {
	if t == reflect.PointerTo(fileHeaderType) {
		return true
	}
	if t.Kind() == reflect.Slice && t.Elem() == reflect.PointerTo(fileHeaderType) {
		return true
	}
	return false
}

func parseTagName(tag, fallback string) (string, bool) {
	if tag == "-" {
		return "", true
	}
	if tag == "" {
		return fallback, false
	}
	name := strings.Split(tag, ",")[0]
	if name == "" {
		return fallback, false
	}
	return name, false
}

func hasRequiredTag(bindingTag string) bool {
	for _, part := range strings.Split(bindingTag, ",") {
		if strings.TrimSpace(part) == "required" {
			return true
		}
	}
	return false
}

func applyOpenAPITag(s *Schema, tag string) {
	if tag == "" || s == nil {
		return
	}
	for _, part := range strings.Split(tag, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 {
			continue
		}
		switch strings.TrimSpace(kv[0]) {
		case "description":
			s.Description = strings.TrimSpace(kv[1])
		case "example":
			s.Example = strings.TrimSpace(kv[1])
		}
	}
}

func intBounds(k reflect.Kind) (float64, float64, bool) {
	switch k {
	case reflect.Int8:
		return math.MinInt8, math.MaxInt8, true
	case reflect.Int16:
		return math.MinInt16, math.MaxInt16, true
	case reflect.Uint8:
		return 0, math.MaxUint8, true
	case reflect.Uint16:
		return 0, math.MaxUint16, true
	default:
		return 0, 0, false
	}
}
