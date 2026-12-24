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

package service

import (
	"context"
	"errors"
	"testing"

	"ragflow/internal/common"
	"ragflow/internal/entity"
)

// The built-in DeepDoc engine is selectable as the default OCR model and must
// be treated on par with a tenant-configured model. Its reference has no saved
// model row, so ResolveInfo must resolve it without a database lookup. The
// returned metadata must preserve the exact stored reference: an empty
// provider/instance makes SetModelSettings write the bare "deepdoc" back,
// keeping the save -> read-back round trip intact.
func TestResolveInfoBuiltinOCRModelRefs(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	factory := NewModelFactory()

	for _, test := range []struct {
		name     string
		ref      string
		provider string
		instance string
	}{
		{name: "built in instance (bare engine ref)", ref: "deepdoc"},
		{name: "local in-process (composite ref)", ref: "deepdoc@default@infiniflow", provider: "infiniflow", instance: "default"},
	} {
		t.Run(test.name, func(t *testing.T) {
			info, err := factory.ResolveInfo(ctx, entity.ModelTypeOCR, test.ref)
			if err != nil {
				t.Fatalf("ResolveInfo(OCR, %q): %v", test.ref, err)
			}
			if info == nil {
				t.Fatalf("ResolveInfo(OCR, %q) returned nil info", test.ref)
			}
			if info.Name != "deepdoc" {
				t.Errorf("Name = %q, want deepdoc", info.Name)
			}
			if info.ProviderName != test.provider {
				t.Errorf("ProviderName = %q, want %q", info.ProviderName, test.provider)
			}
			if info.InstanceName != test.instance {
				t.Errorf("InstanceName = %q, want %q", info.InstanceName, test.instance)
			}
			if info.ID != "" {
				t.Errorf("ID = %q, want empty so the bare/composite ref round-trips", info.ID)
			}
			if len(info.ModelTypes) != 1 || info.ModelTypes[0] != entity.ModelTypeOCR.String() {
				t.Errorf("ModelTypes = %v, want [ocr]", info.ModelTypes)
			}
		})
	}
}

// The built-in fast path is gated on the OCR model type and on exact built-in
// references. Anything else must keep failing through the normal resolution
// path: a non-OCR type, a forged composite, a model name that only embeds the
// engine token, and an unknown tenant-model ID.
func TestResolveInfoBuiltinOCRRejectsNonBuiltin(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")
	factory := NewModelFactory()

	for _, test := range []struct {
		name      string
		modelType entity.ModelType
		ref       string
	}{
		{name: "chat type with engine ref", modelType: entity.ModelTypeChat, ref: "deepdoc"},
		{name: "vlm type with engine ref", modelType: entity.ModelTypeImage2Text, ref: "deepdoc"},
		{name: "forged provider", modelType: entity.ModelTypeOCR, ref: "deepdoc@default@Other"},
		{name: "forged instance", modelType: entity.ModelTypeOCR, ref: "deepdoc@custom@infiniflow"},
		{name: "engine token embedded in name", modelType: entity.ModelTypeOCR, ref: "my-deepdoc@default@infiniflow"},
		{name: "unknown tenant model id", modelType: entity.ModelTypeOCR, ref: "3d2e1a9f8b7c4d5e6f1a2b3c4d5e6f7a"},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := factory.ResolveInfo(ctx, test.modelType, test.ref)
			if !errors.Is(err, errModelConfigUnavailable) {
				t.Fatalf("ResolveInfo(%s, %q) error = %v, want errModelConfigUnavailable", test.modelType, test.ref, err)
			}
		})
	}
}

// The bare reference is trimmed before matching, so a pasted value with
// surrounding whitespace still selects the built-in engine rather than
// falling through to the failing database lookup.
func TestResolveInfoBuiltinOCRTrimsBareRef(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")

	info, err := NewModelFactory().ResolveInfo(ctx, entity.ModelTypeOCR, "  deepdoc  ")
	if err != nil {
		t.Fatalf("ResolveInfo(OCR, padded deepdoc): %v", err)
	}
	if info == nil || info.Name != "deepdoc" {
		t.Fatalf("info = %+v, want built-in deepdoc", info)
	}
}

// The fast path still performs the factory's tenant authorization; a context
// without a tenant must not be able to resolve the built-in reference.
func TestResolveInfoBuiltinOCRRequiresTenant(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)

	_, err := NewModelFactory().ResolveInfo(context.Background(), entity.ModelTypeOCR, "deepdoc")
	if !errors.Is(err, errModelConfigUnavailable) {
		t.Fatalf("ResolveInfo without tenant error = %v, want errModelConfigUnavailable", err)
	}
}

// The front-end sends a bare engine reference as {model_id: "deepdoc"} (its
// parseModelValue returns null for a value with no '@'). A builtin engine has
// no row id, so ModelWriteRef keeps the original reference in the authoritative
// column while the legacy tenant-id column stays NULL (it is sized for a row
// id or gp- ref and cannot hold a long composite name). Listing the defaults
// resolves the same reference back.
func TestBuiltinOCRDefaultSaveAndListRoundTrip(t *testing.T) {
	db := setupModelProviderServiceTestDB(t)
	useModelProviderServiceTestDB(t, db)
	seedModelProviderServiceScope(t, db)
	ctx := serviceTestContext(t, "user-1", "user-1")

	svc := NewUserTenantService()
	code, err := svc.SetModelSettings(ctx, &SetModelSettingsRequest{
		DefaultModel: &DefaultModelSelection{ModelType: "ocr", ModelID: "deepdoc"},
	})
	if err != nil || code != common.CodeSuccess {
		t.Fatalf("SetModelSettings(ocr, deepdoc): code=%v err=%v", code, err)
	}

	var saved entity.UserTenant
	if err := db.Where("id = ?", "user-tenant-1").Take(&saved).Error; err != nil {
		t.Fatal(err)
	}
	if saved.OCRID == nil || *saved.OCRID != "deepdoc" {
		t.Errorf("stored ocr_id = %v, want deepdoc", saved.OCRID)
	}
	if saved.TenantOCRID != nil {
		t.Errorf("stored tenant_ocr_id = %v, want NULL for a builtin model", *saved.TenantOCRID)
	}

	items, err := svc.ListDefaultModels(ctx)
	if err != nil {
		t.Fatalf("ListDefaultModels: %v", err)
	}
	found := false
	for _, item := range items {
		if item.ModelType == "ocr" && item.ModelID == "deepdoc" && item.ModelName != nil && *item.ModelName == "deepdoc" {
			found = true
		}
	}
	if !found {
		t.Fatalf("built-in OCR default did not round-trip: %+v", items)
	}
}

// TestIsBuiltinOCRModelRef pins the extracted predicate shared by ResolveInfo
// and the system role setter. Both must agree on these refs; a type mismatch or
// an arbitrary string must not be treated as a built-in OCR backend.
func TestIsBuiltinOCRModelRef(t *testing.T) {
	cases := []struct {
		name      string
		modelType entity.ModelType
		ref       string
		want      bool
	}{
		{name: "bare engine ref", modelType: entity.ModelTypeOCR, ref: "deepdoc", want: true},
		{name: "composite in-process ref", modelType: entity.ModelTypeOCR, ref: "deepdoc@default@infiniflow", want: true},
		{name: "whitespace padded ref", modelType: entity.ModelTypeOCR, ref: "  deepdoc  ", want: true},
		{name: "non-OCR type with OCR ref", modelType: entity.ModelTypeChat, ref: "deepdoc", want: false},
		{name: "arbitrary ref", modelType: entity.ModelTypeOCR, ref: "not-a-builtin", want: false},
		{name: "wrong provider", modelType: entity.ModelTypeOCR, ref: "deepdoc@default@other", want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsBuiltinOCRModelRef(tc.modelType, tc.ref); got != tc.want {
				t.Errorf("IsBuiltinOCRModelRef(%v, %q) = %v, want %v", tc.modelType, tc.ref, got, tc.want)
			}
		})
	}
}
