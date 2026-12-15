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

package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"path"
	"reflect"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"

	"ragflow/internal/common"
	"ragflow/internal/openapi"
)

// TypedRouteConfig configures OpenAPI metadata, body limits, and optional pre-checks
// for a contract-driven route registered with RegisterTypedRoute.
type TypedRouteConfig[Req, Resp any] struct {
	Summary        string
	Description    string
	Tags           []string
	Auth           openapi.AuthType
	MaxBodyBytes   int64
	SuccessMessage string
	// PreCheck runs after path/query binding and before body/multipart parsing,
	// allowing authorization checks to reject unauthorized requests before reading bodies.
	PreCheck func(c *gin.Context, req *Req) error
}

// RegisterTypedRoute registers a Gin route with typed request binding, strict path
// parameter precedence, OpenAPI 3.0.3 documentation, and route-guard tracking.
func RegisterTypedRoute[Req, Resp any](
	r *Router,
	group gin.IRoutes,
	method, relativePath string,
	cfg TypedRouteConfig[Req, Resp],
	fn func(c *gin.Context, req *Req) (Resp, error),
) {
	fullPath := joinRoutePath(groupBasePath(group), relativePath)
	reqType := reflect.TypeOf((*Req)(nil)).Elem()
	respType := reflect.TypeOf((*Resp)(nil)).Elem()
	reqSpec := openapi.ExtractRequestSpec(reqType)

	if r != nil {
		r.ensureOpenAPI()
		op := buildOperation(cfg.Summary, cfg.Description, cfg.Tags, cfg.Auth, reqSpec, respType)
		r.openapi.RegisterOperation(method, fullPath, op)
		r.contractedRoutes[routeKey(method, fullPath)] = true
	}

	group.Handle(method, relativePath, func(c *gin.Context) {
		var req Req
		reqVal := reflect.ValueOf(&req).Elem()

		if reqVal.Kind() == reflect.Struct {
			if err := bindTaggedValues(reqVal, "uri", func(name string) (string, bool) {
				v := c.Param(name)
				return v, v != ""
			}); err != nil {
				common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
				return
			}

			if err := bindTaggedValues(reqVal, "query", func(name string) (string, bool) {
				return c.GetQuery(name)
			}); err != nil {
				common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
				return
			}
		}

		if cfg.PreCheck != nil {
			if err := cfg.PreCheck(c, &req); err != nil {
				if !c.Writer.Written() {
					writeTypedError(c, err)
				}
				return
			}
			if c.Writer.Written() {
				return
			}
		}

		if reqVal.Kind() == reflect.Struct {
			if reqSpec.IsMultipart {
				if !bindMultipartBody(c, reqVal, cfg.MaxBodyBytes) {
					return
				}
				defer func() {
					if c.Request.MultipartForm != nil {
						_ = c.Request.MultipartForm.RemoveAll()
					}
				}()
			} else if reqSpec.HasJSONBody {
				if !bindJSONBody(c, &req, cfg.MaxBodyBytes) {
					return
				}
			}

			// Re-apply URL path params after body binding so a request payload
			// can never overwrite path-scoped identifiers.
			if err := bindTaggedValues(reqVal, "uri", func(name string) (string, bool) {
				v := c.Param(name)
				return v, v != ""
			}); err != nil {
				common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
				return
			}
		}

		resp, err := fn(c, &req)
		if c.Writer.Written() {
			return
		}
		if err != nil {
			writeTypedError(c, err)
			return
		}
		common.RespondSuccess(c, resp, cfg.SuccessMessage)
	})
}

func buildOperation(
	summary, description string,
	tags []string,
	auth openapi.AuthType,
	reqSpec openapi.RequestSpec,
	respType reflect.Type,
) *openapi.Operation {
	responses := map[string]*openapi.Response{
		"200": {
			Description: "Success",
			Content: map[string]*openapi.MediaType{
				"application/json": {
					Schema: openapi.EnvelopeSchema(openapi.SchemaFor(respType)),
				},
			},
		},
		"400": {
			Description: "Invalid request parameters or body",
		},
	}

	var security []map[string][]string
	if auth != openapi.AuthNone {
		security = []map[string][]string{{string(auth): {}}}
		responses["401"] = &openapi.Response{Description: "Unauthorized"}
	}

	return &openapi.Operation{
		Summary:     summary,
		Description: description,
		Tags:        tags,
		Parameters:  reqSpec.Parameters,
		RequestBody: reqSpec.RequestBody,
		Responses:   responses,
		Security:    security,
	}
}

func bindMultipartBody(c *gin.Context, reqVal reflect.Value, maxBytes int64) bool {
	if maxBytes <= 0 {
		maxBytes = common.GetMaxMultipartRequestBodyBytes()
	}
	if c.Request.ContentLength > maxBytes {
		common.Respond(c, http.StatusRequestEntityTooLarge, common.CodeBadRequest, nil, "request body too large")
		return false
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	if err := c.Request.ParseMultipartForm(maxBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			common.Respond(c, http.StatusRequestEntityTooLarge, common.CodeBadRequest, nil, "request body too large")
			return false
		}
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "invalid multipart form: "+err.Error())
		return false
	}

	form := c.Request.MultipartForm
	if form == nil {
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "missing multipart form")
		return false
	}

	t := reqVal.Type()
	singleFileType := reflect.TypeOf((*multipart.FileHeader)(nil))
	multiFileType := reflect.TypeOf(([]*multipart.FileHeader)(nil))

	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		formTag := f.Tag.Get("form")
		if formTag == "" || formTag == "-" {
			continue
		}
		name := strings.Split(formTag, ",")[0]
		if name == "" {
			name = f.Name
		}
		required := isRequiredBinding(f.Tag.Get("binding"))
		fv := reqVal.Field(i)

		switch f.Type {
		case multiFileType:
			files := form.File[name]
			if required && len(files) == 0 {
				common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, fmt.Sprintf("missing required form file %q", name))
				return false
			}
			fv.Set(reflect.ValueOf(files))
		case singleFileType:
			files := form.File[name]
			if len(files) == 0 {
				if required {
					common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, fmt.Sprintf("missing required form file %q", name))
					return false
				}
				continue
			}
			fv.Set(reflect.ValueOf(files[0]))
		default:
			vals := form.Value[name]
			if len(vals) == 0 || vals[0] == "" {
				if required {
					common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, fmt.Sprintf("missing required form field %q", name))
					return false
				}
				continue
			}
			if err := setScalarField(fv, vals[0], name); err != nil {
				common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, err.Error())
				return false
			}
		}
	}
	return true
}

func bindJSONBody(c *gin.Context, dst any, maxBytes int64) bool {
	if c.Request.Body == nil || c.Request.Body == http.NoBody {
		return true
	}
	if maxBytes > 0 {
		if c.Request.ContentLength > maxBytes {
			common.Respond(c, http.StatusRequestEntityTooLarge, common.CodeBadRequest, nil, "request body too large")
			return false
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	}
	dec := json.NewDecoder(c.Request.Body)
	if err := dec.Decode(dst); err != nil && !errors.Is(err, io.EOF) {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			common.Respond(c, http.StatusRequestEntityTooLarge, common.CodeBadRequest, nil, "request body too large")
			return false
		}
		common.Respond(c, http.StatusBadRequest, common.CodeBadRequest, nil, "invalid JSON body: "+err.Error())
		return false
	}
	return true
}

func bindTaggedValues(structVal reflect.Value, tagKey string, lookup func(name string) (string, bool)) error {
	t := structVal.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		tag := f.Tag.Get(tagKey)
		if tag == "" || tag == "-" {
			continue
		}
		name := strings.Split(tag, ",")[0]
		if name == "" {
			name = f.Name
		}
		raw, present := lookup(name)
		if !present || raw == "" {
			if isRequiredBinding(f.Tag.Get("binding")) {
				return fmt.Errorf("missing required %s parameter %q", tagKey, name)
			}
			continue
		}
		if err := setScalarField(structVal.Field(i), raw, name); err != nil {
			return err
		}
	}
	return nil
}

func setScalarField(fv reflect.Value, raw, name string) error {
	if fv.Kind() == reflect.Pointer {
		ptr := reflect.New(fv.Type().Elem())
		if err := setScalarField(ptr.Elem(), raw, name); err != nil {
			return err
		}
		fv.Set(ptr)
		return nil
	}

	switch fv.Kind() {
	case reflect.String:
		fv.SetString(raw)
	case reflect.Bool:
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return fmt.Errorf("invalid boolean parameter %q", name)
		}
		fv.SetBool(v)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v, err := strconv.ParseInt(raw, 10, fv.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid integer parameter %q", name)
		}
		fv.SetInt(v)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v, err := strconv.ParseUint(raw, 10, fv.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid unsigned integer parameter %q", name)
		}
		fv.SetUint(v)
	case reflect.Float32, reflect.Float64:
		v, err := strconv.ParseFloat(raw, fv.Type().Bits())
		if err != nil {
			return fmt.Errorf("invalid number parameter %q", name)
		}
		fv.SetFloat(v)
	default:
		return fmt.Errorf("unsupported parameter type for %q", name)
	}
	return nil
}

func writeTypedError(c *gin.Context, err error) {
	var coded *common.CodedError
	if errors.As(err, &coded) {
		common.RespondError(c, coded.Code, coded.Message)
		return
	}
	common.RespondError(c, common.CodeServerError, err.Error())
}

func isRequiredBinding(tag string) bool {
	for _, part := range strings.Split(tag, ",") {
		if strings.TrimSpace(part) == "required" {
			return true
		}
	}
	return false
}

func groupBasePath(group gin.IRoutes) string {
	if rg, ok := group.(*gin.RouterGroup); ok {
		return rg.BasePath()
	}
	return ""
}

func joinRoutePath(base, rel string) string {
	if base == "" {
		return rel
	}
	if rel == "" {
		return base
	}
	joined := path.Join(base, rel)
	if strings.HasSuffix(rel, "/") && !strings.HasSuffix(joined, "/") {
		joined += "/"
	}
	return joined
}
